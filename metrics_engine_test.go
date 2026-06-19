package telemetric

import (
	"context"
	"testing"
	"time"

	"github.com/telemetric/telemetric/internal/rps"
)

// TestMetricsEngine_TickComputesGCDelta проверяет, что metricsEngine корректно
// вычисляет дельту кумулятивной гистограммы /gc/pauses:seconds.
//
// Гистограмма накапливает все паузы с момента старта программы, поэтому
// без вычитания предыдущего значения мы бы получали постоянно растущую сумму.
func TestMetricsEngine_TickComputesGCDelta(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	rpsBuf := rps.New()
	engine := newMetricsEngine(storage, rpsBuf, 10*time.Millisecond)

	// Первый тик — устанавливает baseline (hasPrevGCPause становится true).
	// До этого момента GC пауз не было, lastGCPause должен остаться 0.
	engine.tick()
	snap1 := storage.Snapshot()
	if snap1.LastGCPauseNano != 0 {
		t.Errorf("на первом тике LastGCPauseNano должен быть 0, получили %d", snap1.LastGCPauseNano)
	}
	if snap1.GCPauseCnt != 0 {
		t.Errorf("на первом тике GCPauseCnt должен быть 0, получили %d", snap1.GCPauseCnt)
	}

	// Просто проверяем, что после нескольких тиков счётчики остаются консистентными.
	// Реальные паузы GC в тесте вызвать сложно, поэтому проверяем только
	// отсутствие паник и корректность инвариантов.
	for i := 0; i < 10; i++ {
		engine.tick()
	}
	snap2 := storage.Snapshot()

	// GCPauseCnt не может превышать число тиков после первого (10).
	if snap2.GCPauseCnt > 10 {
		t.Errorf("GCPauseCnt=%d превышает число тиков (10)", snap2.GCPauseCnt)
	}
	// AvgGCPause должен быть 0, если пауз не было.
	if snap2.GCPauseCnt == 0 && snap2.AvgGCPause() != 0 {
		t.Errorf("AvgGCPause должен быть 0 при GCPauseCnt=0, получили %v", snap2.AvgGCPause())
	}
}

// TestMetricsEngine_AdvancesRPSBuffer проверяет, что каждый тик сдвигает RPS-буфер.
func TestMetricsEngine_AdvancesRPSBuffer(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	rpsBuf := rps.New()
	engine := newMetricsEngine(storage, rpsBuf, 10*time.Millisecond)

	// Добавим несколько инкрементов.
	for i := 0; i < 100; i++ {
		rpsBuf.Inc()
	}

	// До тика — сумма должна быть 100.
	if got := rpsBuf.Sum(); got != 100 {
		t.Fatalf("до тика Sum=%d, ожидали 100", got)
	}

	// Тик сдвигает буфер — текущая ячейка обнуляется, но данные остаются в окне.
	engine.tick()

	if got := rpsBuf.Sum(); got != 100 {
		t.Errorf("после 1 тика Sum=%d, ожидали 100 (данные ещё в окне)", got)
	}

	// 60 тиков — данные вытеснены.
	for i := 0; i < 60; i++ {
		engine.tick()
	}
	if got := rpsBuf.Sum(); got != 0 {
		t.Errorf("после 61 тика Sum=%d, ожидали 0 (данные вытеснены)", got)
	}
}

// TestMetricsEngine_Run_StopsOnContextCancel проверяет, что Run завершается
// при отмене контекста и не оставляет висящих горутин.
func TestMetricsEngine_Run_StopsOnContextCancel(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	rpsBuf := rps.New()
	engine := newMetricsEngine(storage, rpsBuf, 10*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		engine.Run(ctx)
		close(done)
	}()

	// Даём двигателю поработать 50мс.
	time.Sleep(50 * time.Millisecond)

	// Отменяем контекст — Run должен завершиться.
	cancel()

	select {
	case <-done:
		// OK — горутина завершилась.
	case <-time.After(time.Second):
		t.Fatal("metricsEngine.Run не завершился после отмены контекста")
	}
}

// TestHistogramSum_NilSafe проверяет защиту от nil гистограммы.
func TestHistogramSum_NilSafe(t *testing.T) {
	t.Parallel()

	if got := histogramSum(nil); got != 0 {
		t.Errorf("histogramSum(nil) = %v, want 0", got)
	}
}
