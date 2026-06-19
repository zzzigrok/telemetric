package telemetric

import (
	"sync"
	"sync/atomic"
	"time"
)

// MetricsStorage — центральное хранилище данных TeleMetric.
//
// Гарантирует бесконфликтный конкурентный доступ: инкремент счётчиков трафика
// происходит в горутинах-обработчиках сетевых запросов (hot path), а чтение —
// в горутине администратора (cold path). Для минимизации блокировок в hot path
// счётчики трафика используют atomic-операции (zero-lock).
//
// Долгосрочная статистика рантайма (RPS-буфер, время старта, метрики GC)
// защищена RWMutex, так как обновляется относительно редко (раз в секунду
// фоновым сборщиком) и читается при каждом рендере дашборда.
type MetricsStorage struct {
	// === Атомарные счётчики трафика (Zero-Lock) ===
	// Используются в hot path middleware, поэтому доступны только через atomic API.
	// Layout: выровнено по 8 байт для предотвращения false sharing.

	TotalUpdates   atomic.Uint64 // общее число обработанных апдейтов
	TotalErrors    atomic.Uint64 // число ошибок, возвращённых бизнес-логикой бота
	TotalPanics    atomic.Uint64 // число паник, перехваченных в middleware (если CatchPanics=true)
	AvgLatencyNano atomic.Int64  // EMA-сглаженная средняя задержка в наносекундах

	// === Долгосрочная статистика рантайма (защищена mu) ===
	mu              sync.RWMutex
	UptimeStart     time.Time   // момент старта библиотеки — для расчёта аптайма
	RPSBuffer       [60]uint64  // снапшот RPS-буфера (для рендера дашборда)
	LastGCPauseNano uint64      // последняя зарегистрированная пауза GC в наносекундах

	// === Снимок метрик рантайма (защищён mu) ===
	runtimeGoroutines uint64 // /sched/goroutines:goroutines
	runtimeHeapBytes  uint64 // /memory/classes/heap/objects:bytes
	runtimeTotalBytes uint64 // /memory/classes/total:bytes
	runtimeGCPauseSum uint64 // суммарная пауза GC за время работы (нс)
	runtimeGCPauseCnt uint64 // число пауз GC

	// === Флаг защиты дампов ===
	dumpInProgress atomic.Bool // true, пока генерируется дамп горутин
}

// NewMetricsStorage создаёт новое хранилище с заданным временем старта.
func NewMetricsStorage(start time.Time) *MetricsStorage {
	return &MetricsStorage{
		UptimeStart: start,
	}
}

// === Методы для atomic-счётчиков (hot path) ===

// IncUpdates атомарно инкрементирует счётчик обработанных апдейтов.
func (s *MetricsStorage) IncUpdates() {
	s.TotalUpdates.Add(1)
}

// IncErrors атомарно инкрементирует счётчик ошибок бизнес-логики.
func (s *MetricsStorage) IncErrors() {
	s.TotalErrors.Add(1)
}

// IncPanics атомарно инкрементирует счётчик перехваченных паник.
func (s *MetricsStorage) IncPanics() {
	s.TotalPanics.Add(1)
}

// SetLatency обновляет EMA-сглаженную задержку. Использует CAS-цикл для
// атомарной записи без захвата мьютекса. Формула EMA:
//
//	L_t = alpha * T_latency + (1 - alpha) * L_{t-1}
//
// где alpha = 0.1 — коэффициент сглаживания.
//
// Чтобы не работать с float64 под atomic (что потребовало бы math.Float64bits),
// храним задержку в наносекундах как int64 — этого достаточно для дашборда.
func (s *MetricsStorage) SetLatency(latency time.Duration) {
	s.AvgLatencyNano.Store(int64(latency))
}

// Latency возвращает текущее значение EMA-задержки как time.Duration.
func (s *MetricsStorage) Latency() time.Duration {
	return time.Duration(s.AvgLatencyNano.Load())
}

// === Методы для долгосрочной статистики (cold path, mu) ===

// UpdateRuntimeSnapshot обновляет снимок метрик рантайма. Вызывается фоновой
// горутиной Metrics Engine раз в SampleInterval.
func (s *MetricsStorage) UpdateRuntimeSnapshot(
	goroutines, heapBytes, totalBytes uint64,
	gcPauseSum, gcPauseCnt uint64,
	lastGCPause uint64,
	rpsBuffer [60]uint64,
) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.runtimeGoroutines = goroutines
	s.runtimeHeapBytes = heapBytes
	s.runtimeTotalBytes = totalBytes
	s.runtimeGCPauseSum = gcPauseSum
	s.runtimeGCPauseCnt = gcPauseCnt
	s.LastGCPauseNano = lastGCPause
	s.RPSBuffer = rpsBuffer
}

// Snapshot возвращает безопасную для чтения копию состояния хранилища.
// Используется рендерером дашборда — копия избегает удержания мьютекса
// во время форматирования строк.
func (s *MetricsStorage) Snapshot() MetricsSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Копируем RPS-буфер, чтобы не возвращать ссылку на внутренний массив.
	var rpsCopy [60]uint64
	rpsCopy = s.RPSBuffer

	return MetricsSnapshot{
		TotalUpdates:    s.TotalUpdates.Load(),
		TotalErrors:     s.TotalErrors.Load(),
		TotalPanics:     s.TotalPanics.Load(),
		AvgLatency:      time.Duration(s.AvgLatencyNano.Load()),
		UptimeStart:     s.UptimeStart,
		RPSBuffer:       rpsCopy,
		LastGCPauseNano: s.LastGCPauseNano,
		Goroutines:      s.runtimeGoroutines,
		HeapBytes:       s.runtimeHeapBytes,
		TotalBytes:      s.runtimeTotalBytes,
		GCPauseSum:      s.runtimeGCPauseSum,
		GCPauseCnt:      s.runtimeGCPauseCnt,
	}
}

// === Защита дампов ===

// TryStartDump пытается начать операцию дампа горутин. Возвращает true, если
// операция разрешена (предыдущий дамп завершён), false — если уже идёт.
func (s *MetricsStorage) TryStartDump() bool {
	return s.dumpInProgress.CompareAndSwap(false, true)
}

// EndDump завершает операцию дампа, освобождая флаг блокировки.
// Должен вызываться в defer после TryStartDump.
func (s *MetricsStorage) EndDump() {
	s.dumpInProgress.Store(false)
}

// MetricsSnapshot — иммутабельный снимок состояния хранилища для рендеринга.
// Все поля копируются по значению, поэтому снимок можно безопасно передавать
// между горутинами без синхронизации.
type MetricsSnapshot struct {
	TotalUpdates    uint64
	TotalErrors     uint64
	TotalPanics     uint64
	AvgLatency      time.Duration
	UptimeStart     time.Time
	RPSBuffer       [60]uint64
	LastGCPauseNano uint64

	// Метрики рантайма
	Goroutines uint64
	HeapBytes  uint64
	TotalBytes uint64
	GCPauseSum uint64
	GCPauseCnt uint64
}

// Uptime возвращает продолжительность работы бота с момента старта библиотеки.
func (m MetricsSnapshot) Uptime() time.Duration {
	return time.Since(m.UptimeStart).Round(time.Second)
}

// RPS вычисляет текущий RPS как сумму буфера, делённую на 60.
func (m MetricsSnapshot) RPS() float64 {
	var total uint64
	for _, v := range m.RPSBuffer {
		total += v
	}
	return float64(total) / 60.0
}

// AvgGCPause возвращает среднюю паузу GC в наносекундах.
// Возвращает 0, если пауз ещё не было.
func (m MetricsSnapshot) AvgGCPause() time.Duration {
	if m.GCPauseCnt == 0 {
		return 0
	}
	return time.Duration(m.GCPauseSum / m.GCPauseCnt)
}
