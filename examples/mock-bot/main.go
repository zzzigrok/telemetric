// Mock-bot demo — пример использования TeleMetric без реального Telegram-бота.
//
// Demo симулирует нагрузку на бота и периодически печатает дашборд в stdout,
// показывая как TeleMetric считает RPS, latency и другие метрики.
//
// Запуск:
//
//      go run ./examples/mock-bot
//
// Управление:
//   - Enter  — обновить дашборд
//   - d       — сгенерировать дамп горутин (сохраняется в /tmp)
//   - q/Ctrl+C — выйти
package main

import (
        "context"
        "fmt"
        "math/rand"
        "os"
        "os/signal"
        "runtime"
        "strings"
        "sync"
        "sync/atomic"
        "syscall"
        "time"

        tm "github.com/telemetric/telemetric"
)

const (
        adminUserID = int64(42)
        numWorkers  = 50 // число параллельных "обработчиков апдейтов"
        rpsPerWorker = 20 // целевой RPS от каждого воркера
)

func main() {
        // Создаём TeleMetric.
        tmc, err := tm.New(tm.Config{
                AdminIDs:       []int64{adminUserID},
                SampleInterval: time.Second,
                TriggerCommand: "telemetric",
                CatchPanics:    true,
        })
        if err != nil {
                fmt.Fprintf(os.Stderr, "❌ Ошибка инициализации TeleMetric: %v\n", err)
                os.Exit(1)
        }
        defer tmc.Close()

        fmt.Println("╔══════════════════════════════════════════════════════════╗")
        fmt.Println("║   TeleMetric — Mock-Bot Demo                              ║")
        fmt.Println("║   Симуляция нагрузки + мониторинг в реальном времени      ║")
        fmt.Println("╚══════════════════════════════════════════════════════════╝")
        fmt.Println()
        fmt.Printf("⚙️  Воркеров: %d, целевой RPS: %d\n", numWorkers, numWorkers*rpsPerWorker)
        fmt.Printf("👤 Admin ID для демо: %d\n", adminUserID)
        fmt.Println()
        fmt.Println("Команды:")
        fmt.Println("  Enter  — обновить дашборд")
        fmt.Println("  d      — сгенерировать дамп горутин")
        fmt.Println("  q      — выйти")
        fmt.Println()

        // === Симуляция нагрузки ===
        // Бизнес-логика "бота": каждый апдейт обрабатывается с небольшой задержкой.
        botHandler := tm.HandlerFunc(func(ctx context.Context, u tm.Update) error {
                // Имитация работы.
                workTime := time.Duration(rand.Intn(20)+5) * time.Millisecond
                time.Sleep(workTime)

                // 5% запросов возвращают ошибку.
                if rand.Intn(20) == 0 {
                        return fmt.Errorf("симуляция ошибки обработки (updateID=%d)", u.UpdateID)
                }
                // 1% — паникуют.
                if rand.Intn(100) == 0 {
                        panic(fmt.Sprintf("симуляция паники (updateID=%d)", u.UpdateID))
                }
                return nil
        })

        wrapped := tmc.Middleware()(botHandler)

        // Запускаем N воркеров, каждый генерит ~RPS апдейтов в секунду.
        ctx, cancel := context.WithCancel(context.Background())
        defer cancel()

        var wg sync.WaitGroup
        var totalProcessed atomic.Uint64
        for i := 0; i < numWorkers; i++ {
                wg.Add(1)
                go func(workerID int) {
                        defer wg.Done()
                        ticker := time.NewTicker(time.Second / time.Duration(rpsPerWorker))
                        defer ticker.Stop()
                        updateID := int64(workerID) * 1_000_000
                        for {
                                select {
                                case <-ctx.Done():
                                        return
                                case <-ticker.C:
                                        updateID++
                                        _ = wrapped.Handle(ctx, tm.Update{
                                                UpdateID:   updateID,
                                                FromUserID: adminUserID,
                                                Text:       fmt.Sprintf("/cmd_%d", updateID),
                                        })
                                        totalProcessed.Add(1)
                                }
                        }
                }(i)
        }

        // === Обработка сигналов ОС ===
        sigCh := make(chan os.Signal, 1)
        signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

        // === Форсированный GC каждые 2 секунды — для демонстрации пауз GC в дашборде ===
        go func() {
                ticker := time.NewTicker(2 * time.Second)
                defer ticker.Stop()
                // Создаём мусор, чтобы GC было что собирать.
                for {
                        select {
                        case <-ctx.Done():
                                return
                        case <-ticker.C:
                                for i := 0; i < 10000; i++ {
                                        _ = make([]byte, 256)
                                }
                                runtime.GC()
                        }
                }
        }()

        // === Основной цикл UI ===
        go func() {
                // Печатаем дашборд каждые 3 секунды.
                ticker := time.NewTicker(3 * time.Second)
                defer ticker.Stop()
                printDashboard(tmc, totalProcessed.Load())

                for {
                        select {
                        case <-ctx.Done():
                                return
                        case <-ticker.C:
                                printDashboard(tmc, totalProcessed.Load())
                        }
                }
        }()

        // Ждём сигнала.
        <-sigCh
        fmt.Println("\n\n🛑 Получен сигнал остановки, завершаем работу...")
        cancel()
        wg.Wait()
        fmt.Println("✅ Все воркеры остановлены. Досвидания!")
}

// printDashboard печатает текущий дашборд в stdout.
func printDashboard(tmc *tm.TeleMetric, totalProcessed uint64) {
        fmt.Println("\n" + strings.Repeat("─", 60))
        fmt.Printf("📊 Дашборд TeleMetric (обработано апдейтов: %d)\n", totalProcessed)
        fmt.Println(strings.Repeat("─", 60))
        fmt.Println(tmc.RenderDashboard())
        fmt.Println(strings.Repeat("─", 60))

        // Демонстрация обработки callback'а refresh (как будто пользователь нажал кнопку).
        resp := tmc.HandleCallback(tm.CallbackQuery{
                ID:         "demo",
                FromUserID: adminUserID, // админ
                Data:       "tm:refresh",
                MessageID:  1,
                ChatID:     1,
        })
        if resp.Suppressed {
                fmt.Println("ℹ️  (callback refresh был подавлён debounce-фильтром)")
        }
}

// Заглушка, чтобы Go не ругался на неиспользуемый импорт syscall в некоторых сборках.
var _ = syscall.SIGINT
