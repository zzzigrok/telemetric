package telemetric

import (
        "context"
        "fmt"
        "sync"
        "sync/atomic"
        "testing"
        "time"

        "github.com/telemetric/telemetric/internal/rps"
)

// === Unit-тесты EMA ===

func TestEMA_Update_ConvergesToInput(t *testing.T) {
        t.Parallel()
        e := newEMA()

        // Если постоянно подавать одно и то же значение, EMA должна сойтись к нему.
        target := 100 * time.Millisecond
        for i := 0; i < 200; i++ {
                e.Update(target)
        }

        got := e.Load()
        // Допускаем 1% отклонение из-за дискретизации int64.
        tolerance := target / 100
        if got < target-tolerance || got > target+tolerance {
                t.Errorf("EMA не сошлась к %v: получили %v", target, got)
        }
}

func TestEMA_Update_SmoothsSpikes(t *testing.T) {
        t.Parallel()
        e := newEMA()

        // Задаём большое базовое значение.
        base := 50 * time.Millisecond
        for i := 0; i < 100; i++ {
                e.Update(base)
        }
        // Один всплеск.
        spike := 5000 * time.Millisecond
        e.Update(spike)

        got := e.Load()
        // EMA с alpha=0.1: новое = 0.1*5000 + 0.9*50 = 545 мс (приблизительно).
        // Спайк не должен сразу сделать EMA равным спайку.
        if got >= spike {
                t.Errorf("EMA не сгладила спайк: %v >= %v", got, spike)
        }
        if got < 100*time.Millisecond {
                t.Errorf("EMA слишком мало изменилась после спайка: %v", got)
        }
}

func TestEMA_Update_Concurrent(t *testing.T) {
        t.Parallel()
        e := newEMA()

        // 100 горутин одновременно обновляют EMA. Не должно быть паник/race.
        const goroutines = 100
        const updatesPerG = 1000
        var wg sync.WaitGroup
        wg.Add(goroutines)
        for i := 0; i < goroutines; i++ {
                go func() {
                        defer wg.Done()
                        for j := 0; j < updatesPerG; j++ {
                                e.Update(time.Duration(j) * time.Microsecond)
                        }
                }()
        }
        wg.Wait()

        // Просто проверяем, что значение читается без паники.
        _ = e.Load()
}

// === Unit-тесты RPS-буфера ===

func TestRPSBuffer_IncAndSum(t *testing.T) {
        t.Parallel()
        b := rps.New()

        for i := 0; i < 100; i++ {
                b.Inc()
        }
        if got := b.Sum(); got != 100 {
                t.Errorf("ожидали Sum=100, получили %d", got)
        }

        // Сдвигаем окно — текущая ячейка обнуляется.
        b.Advance()
        // Сумма должна остаться 100 (все 100 в "прошлой" ячейке).
        if got := b.Sum(); got != 100 {
                t.Errorf("после Advance ожидали Sum=100, получили %d", got)
        }

        // Новые инкременты идут в новую ячейку.
        for i := 0; i < 50; i++ {
                b.Inc()
        }
        if got := b.Sum(); got != 150 {
                t.Errorf("ожидали Sum=150, получили %d", got)
        }
}

func TestRPSBuffer_AdvanceWraps(t *testing.T) {
        t.Parallel()
        b := rps.New()

        // 5 инкрементов в текущей ячейке.
        for i := 0; i < 5; i++ {
                b.Inc()
        }
        // Сдвигаем окно 70 раз — больше размера окна (60). Все 5 инкрементов
        // должны быть вытеснены из окна, Sum должна стать 0.
        for i := 0; i < 70; i++ {
                b.Advance()
        }

        if got := b.Sum(); got != 0 {
                t.Errorf("после 70 сдвигов ожидали Sum=0, получили %d", got)
        }
}

func TestRPSBuffer_AdvanceKeepsRecentEntries(t *testing.T) {
        t.Parallel()
        b := rps.New()

        // 10 инкрементов в текущей ячейке.
        for i := 0; i < 10; i++ {
                b.Inc()
        }
        // Сдвигаем окно 30 раз — данные всё ещё в окне.
        for i := 0; i < 30; i++ {
                b.Advance()
        }
        if got := b.Sum(); got != 10 {
                t.Errorf("после 30 сдвигов ожидали Sum=10, получили %d", got)
        }

        // Ещё 30 сдвигов — теперь данные вытеснены.
        for i := 0; i < 30; i++ {
                b.Advance()
        }
        if got := b.Sum(); got != 0 {
                t.Errorf("после 60 сдвигов ожидали Sum=0, получили %d", got)
        }
}

func TestRPSBuffer_RPS(t *testing.T) {
        t.Parallel()
        b := rps.New()

        // Добавляем 120 запросов в текущую ячейку.
        for i := 0; i < 120; i++ {
                b.Inc()
        }

        // RPS = 120 / 60 = 2.0
        got := b.RPS()
        want := 2.0
        if got != want {
                t.Errorf("ожидали RPS=%.2f, получили %.2f", want, got)
        }
}

// === Unit-тесты MetricsStorage ===

func TestMetricsStorage_AtomicCounters(t *testing.T) {
        t.Parallel()
        s := NewMetricsStorage(time.Now())

        // 1000 инкрементов каждого счётчика.
        const N = 1000
        for i := 0; i < N; i++ {
                s.IncUpdates()
                s.IncErrors()
                s.IncPanics()
        }

        if got := s.TotalUpdates.Load(); got != N {
                t.Errorf("ожидали TotalUpdates=%d, получили %d", N, got)
        }
        if got := s.TotalErrors.Load(); got != N {
                t.Errorf("ожидали TotalErrors=%d, получили %d", N, got)
        }
        if got := s.TotalPanics.Load(); got != N {
                t.Errorf("ожидали TotalPanics=%d, получили %d", N, got)
        }
}

func TestMetricsStorage_Snapshot(t *testing.T) {
        t.Parallel()
        s := NewMetricsStorage(time.Now())

        s.IncUpdates()
        s.IncUpdates()
        s.IncErrors()
        s.SetLatency(42 * time.Millisecond)

        s.UpdateRuntimeSnapshot(
                100,             // goroutines
                1<<20,           // heap
                2<<20,           // total
                uint64(time.Millisecond), // gc pause sum
                1,               // gc pause count
                uint64(time.Millisecond), // last gc pause
                [60]uint64{1, 2, 3}, // rps buffer
        )

        snap := s.Snapshot()
        if snap.TotalUpdates != 2 {
                t.Errorf("ожидали TotalUpdates=2, получили %d", snap.TotalUpdates)
        }
        if snap.TotalErrors != 1 {
                t.Errorf("ожидали TotalErrors=1, получили %d", snap.TotalErrors)
        }
        if snap.AvgLatency != 42*time.Millisecond {
                t.Errorf("ожидали AvgLatency=42ms, получили %v", snap.AvgLatency)
        }
        if snap.Goroutines != 100 {
                t.Errorf("ожидали Goroutines=100, получили %d", snap.Goroutines)
        }
        if snap.RPSBuffer[2] != 3 {
                t.Errorf("ожидали RPSBuffer[2]=3, получили %d", snap.RPSBuffer[2])
        }
}

func TestMetricsStorage_TryStartDump_EndDump(t *testing.T) {
        t.Parallel()
        s := NewMetricsStorage(time.Now())

        // Первый вызов должен пройти.
        if !s.TryStartDump() {
                t.Error("первый TryStartDump должен вернуть true")
        }
        // Повторный — нет.
        if s.TryStartDump() {
                t.Error("повторный TryStartDump должен вернуть false")
        }
        // После EndDump снова можно.
        s.EndDump()
        if !s.TryStartDump() {
                t.Error("после EndDump TryStartDump должен вернуть true")
        }
        s.EndDump()
}

// === Race-тест: 5000 параллельных запросов ===
// Это обязательный тест из ТЗ — эмулирует нагрузку в 5000 параллельных запросов
// для проверки отсутствия race-conditions. Запускается с флагом -race.

func TestInterceptor_Race_5000ParallelRequests(t *testing.T) {
        t.Parallel()

        // Создаём TeleMetric с конфигурацией по умолчанию.
        tm, err := New(Config{
                AdminIDs:       []int64{1, 2, 3},
                SampleInterval: 100 * time.Millisecond,
                CatchPanics:    true,
        })
        if err != nil {
                t.Fatalf("не удалось создать TeleMetric: %v", err)
        }
        defer tm.Close()

        // Хэндлер, который что-то делает (эмулируем работу).
        handler := handlerFunc(func(ctx context.Context, u Update) error {
                // Небольшая работа.
                _ = u.Text
                if u.Text == "error" {
                        return fmt.Errorf("симуляция ошибки")
                }
                if u.Text == "panic" {
                        panic("симуляция паники")
                }
                return nil
        })

        wrapped := tm.Middleware()(handler)

        // 5000 горутин, каждая делает по 10 запросов = 50000 запросов всего.
        const goroutines = 5000
        const perG = 10
        const total = goroutines * perG

        var wg sync.WaitGroup
        wg.Add(goroutines)

        var successCount atomic.Uint64
        var errorCount atomic.Uint64

        for i := 0; i < goroutines; i++ {
                go func(idx int) {
                        defer wg.Done()
                        for j := 0; j < perG; j++ {
                                update := Update{
                                        UpdateID:   int64(idx*perG + j),
                                        FromUserID: int64(idx % 3), // ротация по админам
                                        Text:       "ok",
                                }
                                // 1% запросов с ошибкой, 0.1% с паникой.
                                if (idx*perG+j)%100 == 0 {
                                        update.Text = "error"
                                }
                                if (idx*perG+j)%1000 == 0 {
                                        update.Text = "panic"
                                }

                                err := wrapped.Handle(context.Background(), update)
                                if err != nil {
                                        errorCount.Add(1)
                                } else {
                                        successCount.Add(1)
                                }
                        }
                }(i)
        }

        wg.Wait()

        // Проверяем, что счётчики согласованы.
        gotTotal := tm.Storage().TotalUpdates.Load()
        if gotTotal != total {
                t.Errorf("ожидали TotalUpdates=%d, получили %d", total, gotTotal)
        }

        // RPS-буфер должен содержать все запросы (окно не сдвигалось или сдвигалось мало).
        rpsSum := tm.rpsBuf.Sum()
        if rpsSum > uint64(total) {
                t.Errorf("RPS-сумма больше total: %d > %d (race condition?)", rpsSum, total)
        }

        t.Logf("Итого: успехов=%d, ошибок=%d, паник=%d, TotalUpdates=%d, RPS-сумма=%d",
                successCount.Load(), errorCount.Load(), tm.Storage().TotalPanics.Load(), gotTotal, rpsSum)
}

// === Unit-тесты Interceptor ===

func TestInterceptor_CountsUpdatesAndLatency(t *testing.T) {
        t.Parallel()

        storage := NewMetricsStorage(time.Now())
        rpsBuf := rps.New()
        interceptor := newInterceptor(storage, rpsBuf)

        handler := handlerFunc(func(ctx context.Context, u Update) error {
                time.Sleep(10 * time.Millisecond)
                return nil
        })

        wrapped := interceptor.Wrap(handler, false)

        for i := 0; i < 10; i++ {
                _ = wrapped.Handle(context.Background(), Update{Text: "test"})
        }

        if got := storage.TotalUpdates.Load(); got != 10 {
                t.Errorf("ожидали TotalUpdates=10, получили %d", got)
        }

        // EMA latency должна быть > 0.
        latency := storage.Latency()
        if latency <= 0 {
                t.Errorf("ожидали положительную latency, получили %v", latency)
        }
        t.Logf("EMA latency после 10 запросов по 10мс: %v", latency)
}

func TestInterceptor_CountsErrors(t *testing.T) {
        t.Parallel()

        storage := NewMetricsStorage(time.Now())
        rpsBuf := rps.New()
        interceptor := newInterceptor(storage, rpsBuf)

        failingHandler := handlerFunc(func(ctx context.Context, u Update) error {
                return fmt.Errorf("ошибка")
        })

        wrapped := interceptor.Wrap(failingHandler, false)

        for i := 0; i < 5; i++ {
                _ = wrapped.Handle(context.Background(), Update{})
        }

        if got := storage.TotalErrors.Load(); got != 5 {
                t.Errorf("ожидали TotalErrors=5, получили %d", got)
        }
}

func TestInterceptor_CatchesPanics(t *testing.T) {
        t.Parallel()

        storage := NewMetricsStorage(time.Now())
        rpsBuf := rps.New()
        interceptor := newInterceptor(storage, rpsBuf)

        panicHandler := handlerFunc(func(ctx context.Context, u Update) error {
                panic("boom")
        })

        wrapped := interceptor.Wrap(panicHandler, true) // catchPanics=true

        // Не должно паниковать.
        for i := 0; i < 3; i++ {
                _ = wrapped.Handle(context.Background(), Update{})
        }

        if got := storage.TotalPanics.Load(); got != 3 {
                t.Errorf("ожидали TotalPanics=3, получили %d", got)
        }
}

func TestInterceptor_PanicPropagates_WhenCatchDisabled(t *testing.T) {
        t.Parallel()

        storage := NewMetricsStorage(time.Now())
        rpsBuf := rps.New()
        interceptor := newInterceptor(storage, rpsBuf)

        panicHandler := handlerFunc(func(ctx context.Context, u Update) error {
                panic("boom")
        })

        wrapped := interceptor.Wrap(panicHandler, false) // catchPanics=false

        defer func() {
                if r := recover(); r == nil {
                        t.Error("ожидали панику, но её не было")
                }
                // TotalPanics не должен увеличиться, так как catchPanics=false.
                if got := storage.TotalPanics.Load(); got != 0 {
                        t.Errorf("ожидали TotalPanics=0 при catchPanics=false, получили %d", got)
                }
        }()

        _ = wrapped.Handle(context.Background(), Update{})
}

// === Benchmark'и для раздела Performance Impact ===

// BenchmarkInterceptor_Handle_NoAlloc измеряет число аллокаций на запрос.
// Цель из ТЗ: 0 аллокаций на запрос в hot path middleware.
func BenchmarkInterceptor_Handle_NoAlloc(b *testing.B) {
        storage := NewMetricsStorage(time.Now())
        rpsBuf := rps.New()
        interceptor := newInterceptor(storage, rpsBuf)

        handler := handlerFunc(func(ctx context.Context, u Update) error {
                return nil
        })
        wrapped := interceptor.Wrap(handler, false)

        ctx := context.Background()
        update := Update{Text: "bench"}

        b.ReportAllocs()
        b.ResetTimer()
        for i := 0; i < b.N; i++ {
                _ = wrapped.Handle(ctx, update)
        }
}

// BenchmarkStorage_IncUpdates измеряет стоимость атомарного инкремента.
func BenchmarkStorage_IncUpdates(b *testing.B) {
        storage := NewMetricsStorage(time.Now())
        b.ReportAllocs()
        b.ResetTimer()
        for i := 0; i < b.N; i++ {
                storage.IncUpdates()
        }
}

// BenchmarkRPSBuffer_Inc измеряет стоимость инкремента RPS-буфера.
func BenchmarkRPSBuffer_Inc(b *testing.B) {
        buf := rps.New()
        b.ReportAllocs()
        b.ResetTimer()
        for i := 0; i < b.N; i++ {
                buf.Inc()
        }
}

// BenchmarkEMA_Update измеряет стоимость обновления EMA (CAS-цикл).
func BenchmarkEMA_Update(b *testing.B) {
        e := newEMA()
        d := 10 * time.Millisecond
        b.ReportAllocs()
        b.ResetTimer()
        for i := 0; i < b.N; i++ {
                e.Update(d)
        }
}

// BenchmarkDashboard_Render измеряет стоимость рендеринга дашборда.
// Это cold path, но всё равно важно знать порядок.
func BenchmarkDashboard_Render(b *testing.B) {
        r := NewDashboardRenderer("telemetric")
        snap := MetricsSnapshot{
                TotalUpdates:    12345,
                TotalErrors:     5,
                TotalPanics:     0,
                AvgLatency:      10 * time.Millisecond,
                UptimeStart:     time.Now().Add(-3 * time.Hour),
                LastGCPauseNano: uint64(2 * time.Millisecond),
                Goroutines:      50,
                HeapBytes:       10 << 20,
                TotalBytes:      50 << 20,
        }
        for i := range snap.RPSBuffer {
                snap.RPSBuffer[i] = uint64(i)
        }

        b.ReportAllocs()
        b.ResetTimer()
        for i := 0; i < b.N; i++ {
                _ = r.Render(snap)
        }
}
