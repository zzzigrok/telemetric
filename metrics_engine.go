package telemetric

import (
	"context"
	"log"
	"runtime/metrics"
	"time"

	"github.com/telemetric/telemetric/internal/rps"
)

// Ключи runtime/metrics, которые библиотека сэмплирует каждую секунду.
//
// Вместо устаревшего runtime.ReadMemStats(), который вызывает Stop-The-World
// для сбора некоторых счётчиков, используется пакет runtime/metrics на базе
// виртуальных файлов рантайма со сложностью O(1).
var (
	metricGoroutines  = "/sched/goroutines:goroutines"
	metricHeapObjects = "/memory/classes/heap/objects:bytes"
	metricTotalMemory = "/memory/classes/total:bytes"
	metricGCPauses    = "/gc/pauses:seconds"
)

// metricsEngine — фоновый сборщик метрик рантайма.
//
// Запускается в отдельной горутине, раз в SampleInterval читает указанные
// метрики из runtime/metrics, обновляет MetricsStorage и сдвигает RPS-буфер.
type metricsEngine struct {
	storage  *MetricsStorage
	rpsBuf   *rps.Buffer
	interval time.Duration
	samples  []metrics.Sample

	// Состояние для расчёта дельты кумулятивной гистограммы /gc/pauses:seconds.
	// Гистограмма накапливает все паузы с момента старта программы, поэтому
	// чтобы получить паузы за последний интервал, нужно вычесть предыдущую сумму.
	prevGCPauseSum float64 // предыдущая накопленная сумма пауз (в секундах)
	hasPrevGCPause bool     // false на первом тике — дельту считать нельзя

	// Кумулятивные агрегаты для среднего за всё время работы.
	gcPauseSum time.Duration // суммарная длительность пауз GC
	gcPauseCnt uint64        // число интервалов, в которые были паузы GC
	lastGCPause time.Duration // длительность паузы в последнем интервале
}

// newMetricsEngine создаёт движок с предсозданным слайсом samples
// для минимизации аллокаций в hot loop.
func newMetricsEngine(storage *MetricsStorage, rpsBuf *rps.Buffer, interval time.Duration) *metricsEngine {
	// samples — переиспользуемый слайс, аллоцируется один раз.
	samples := []metrics.Sample{
		{Name: metricGoroutines},
		{Name: metricHeapObjects},
		{Name: metricTotalMemory},
		{Name: metricGCPauses},
	}
	return &metricsEngine{
		storage:  storage,
		rpsBuf:   rpsBuf,
		interval: interval,
		samples:  samples,
	}
}

// Run запускает цикл сбора метрик. Блокирует вызывающую горутину до тех пор,
// пока ctx не будет отменён. Используется как фоновая горутина в [TeleMetric].
//
// Каждый тик выполняется следующая последовательность:
//  1. metrics.Read(samples) — O(1) чтение из виртуальных файлов рантайма.
//  2. Извлечение скалярных значений (goroutines, heap, total).
//  3. Расчёт дельты кумулятивной гистограммы /gc/pauses:seconds.
//  4. Сдвиг RPS-буфера (advance).
//  5. Запись снимка в MetricsStorage (через UpdateRuntimeSnapshot).
func (e *metricsEngine) Run(ctx context.Context) {
	ticker := time.NewTicker(e.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("telemetric: metrics engine остановлен")
			return
		case <-ticker.C:
			e.tick()
		}
	}
}

// tick выполняет один цикл сбора метрик. Вынесен в отдельный метод для тестируемости.
func (e *metricsEngine) tick() {
	// Чтение метрик — O(1), без Stop-The-World.
	metrics.Read(e.samples)

	// Сдвиг окна RPS (новый слот времени — новая ячейка буфера).
	e.rpsBuf.Advance()

	// Извлечение скалярных значений.
	goroutines := e.samples[0].Value.Uint64()
	heapBytes := e.samples[1].Value.Uint64()
	totalBytes := e.samples[2].Value.Uint64()

	// /gc/pauses:seconds — КУМУЛЯТИВНАЯ гистограмма. Накапливает все паузы
	// с момента старта программы. Чтобы получить паузы за последний интервал,
	// вычитаем предыдущее накопленное значение.
	hist := e.samples[3].Value.Float64Histogram()
	currentSum := histogramSum(hist)

	if e.hasPrevGCPause {
		deltaSec := currentSum - e.prevGCPauseSum
		if deltaSec > 0 {
			// За этот интервал были паузы GC.
			pause := time.Duration(deltaSec * float64(time.Second))
			e.gcPauseSum += pause
			e.gcPauseCnt++
			e.lastGCPause = pause
		}
		// Если deltaSec == 0 — пауз не было, не инкрементируем счётчик
		// и не обновляем lastGCPause (оставляем последнее ненулевое значение).
	}
	e.prevGCPauseSum = currentSum
	e.hasPrevGCPause = true

	// Снапшот RPS-буфера для рендера.
	bufSnap, _ := e.rpsBuf.Snapshot()

	e.storage.UpdateRuntimeSnapshot(
		goroutines, heapBytes, totalBytes,
		uint64(e.gcPauseSum), e.gcPauseCnt,
		uint64(e.lastGCPause),
		bufSnap,
	)
}

// histogramSum аппроксимирует сумму значений кумулятивной гистограммы пауз GC в секундах.
//
// runtime/metrics возвращает *Float64Histogram, где значения хранятся как
// count бакетов с логарифмическими границами. Для упрощения мы берём
// сумму count * midpoint бакета, что даёт приемлемую оценку для дашборда.
//
// Подробности: https://pkg.go.dev/runtime/metrics#Float64Histogram
func histogramSum(h *metrics.Float64Histogram) float64 {
	if h == nil || len(h.Counts) == 0 {
		return 0
	}
	var sum float64
	for i, count := range h.Counts {
		if count == 0 {
			continue
		}
		// Средняя точка бакета: (lo + hi) / 2.
		lo := h.Buckets[i]
		hi := h.Buckets[i+1]
		mid := (lo + hi) / 2
		sum += float64(count) * mid
	}
	return sum
}
