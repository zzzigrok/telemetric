<div align="center">

# 📊 TeleMetric

**Встроенный модуль мониторинга для Telegram-ботов на Go**

Drop-in библиотека с нулевыми внешними зависимостями. Считает RPS, latency, ошибки, паники и метрики рантайма Go, не покидая адресного пространства бота.

[![Go Version](https://img.shields.io/badge/Go-1.22+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Tests](https://img.shields.io/badge/tests-passing-brightgreen)](#-тесты)
[![0 allocs/request](https://img.shields.io/badge/hot%20path-0%20allocs%2Frequest-success)](#-performance-impact)

</div>

---

## 📑 Содержание

- [О библиотеке](#-о-библиотеке)
- [Архитектура](#-архитектура)
- [Установка](#-установка)
- [Quick Start](#-quick-start)
- [Конфигурация](#-конфигурация)
- [Адаптеры под фреймворки](#-адаптеры-под-фреймворки)
- [API Reference](#-api-reference)
- [Performance Impact](#-performance-impact)
- [Тесты](#-тесты)
- [Верификация](#-верификация)
- [Roadmap](#-roadmap)
- [Лицензия](#-лицензия)

---

## 🎯 О библиотеке

**TeleMetric** — это встраиваемый модуль мониторинга, который живёт внутри процесса вашего Telegram-бота и предоставляет в реальном времени:

- **📊 RPS** — запросов в секунду через кольцевой буфер 60 ячеек.
- **⚡ Latency** — EMA-сглаженная средняя задержка обработки апдейтов.
- **🔢 Счётчики** — общее число апдейтов, ошибок, перехваченных паник.
- **🔧 Метрики рантайма Go** — число горутин, размер кучи, общее потребление RAM, паузы GC.
- **🪵 Дампы горутин** — по нажатию кнопки в чат отправляется файл с полной трассировкой стеков через `pprof`.

Все метрики отображаются в админ-панели прямо внутри Telegram — никаких внешних дашбордов, Prometheus или Grafana не требуется.

### Ключевые особенности

| Особенность | Описание |
|---|---|
| 🪶 **Нулевые зависимости** | Ядро использует только стандартную библиотеку Go. |
| 🚀 **0 аллокаций/запрос** | Hot path middleware не делает ни одной аллокации. |
| 🔒 **Race-free** | Все счётчики атомарны, протестировано под `-race` на 5000 горутин. |
| 🧩 **Drop-in** | Один вызов `tm.Middleware()(handler)` — и мониторинг работает. |
| 📱 **Telegram-native UI** | Дашборд рендерится прямо в чате с inline-кнопками. |
| 🔌 **Под оба фреймворка** | Готовые адаптеры под `go-telegram-bot-api/v5` и `telego`. |

---

## 🏗 Архитектура

TeleMetric состоит из трёх ключевых слоёв:

```
┌────────────────────────────────────────────────────────────────────┐
│  Telegram API / Входящий Update                                     │
└────────────────┬───────────────────────────────────────────────────┘
                 │
                 ▼
┌────────────────────────────────────┐    ┌──────────────────────────┐
│  Middleware / Interceptor          │───▶│  Core State              │
│  • Замер latency (time.Now())      │    │  (Metrics Engine)        │
│  • RPS ring buffer (60 slots)      │    │  • atomic counters       │
│  • Счётчики updates/errors/panics  │    │  • RWMutex для snapshot  │
└────────────────┬───────────────────┘    └──────────┬───────────────┘
                 │                                   │
                 ▼                                   │ (сбор данных)
┌────────────────────────────────────┐    ┌──────────▼───────────────┐
│  Бизнес-логика бота                │    │  runtime/metrics         │
│  (ваш код)                         │    │  • /sched/goroutines     │
└────────────────────────────────────┘    │  • /memory/classes/...   │
                                          │  • /gc/pauses            │
                                          └──────────┬───────────────┘
                                                     │
                                                     ▼
                                          ┌──────────────────────────┐
                                          │  View Layer (Dashboard)  │
                                          │  • Рендеринг с эмодзи    │
                                          │  • Inline-кнопки         │
                                          │  • Debounce 800 мс       │
                                          └──────────┬───────────────┘
                                                     │
                                                     ▼
                                          ┌──────────────────────────┐
                                          │  Администратор бота      │
                                          │  (Telegram-чат)          │
                                          └──────────────────────────┘
```

### Поток данных

1. **Входящий апдейт** перехватывается `Interceptor` middleware.
2. Middleware атомарно инкрементирует счётчики (`atomic.Uint64`), обновляет RPS-буфер и замеряет latency через `time.Now()`.
3. Бизнес-логика бота вызывается с опциональным `recover()` для перехвата паник.
4. Фоновая горутина `metricsEngine` раз в секунду читает метрики из `runtime/metrics` (O(1), без Stop-The-World) и сдвигает RPS-буфер.
5. При вызове команды `/telemetric` админом рендерится дашборд с inline-кнопками.
6. Нажатия на кнопки обрабатываются с debounce-фильтром (800 мс) для защиты от Telegram Flood Control.

---

## 📦 Установка

```bash
go get github.com/telemetric/telemetric
```

Минимальные требования:
- **Go 1.22+**
- Никаких внешних зависимостей для ядра (адаптеры тянут только выбранный фреймворк)

---

## 🚀 Quick Start

Минимальный пример с `go-telegram-bot-api/v5`:

```go
package main

import (
    "context"
    "log"
    "os"

    tg "github.com/go-telegram-bot-api/telegram-bot-api/v5"

    tm "github.com/telemetric/telemetric"
    "github.com/telemetric/telemetric/adapters/tgbotapi"
)

func main() {
    bot, err := tg.NewBotAPI(os.Getenv("BOT_TOKEN"))
    if err != nil {
        log.Fatal(err)
    }

    // 1. Создаём TeleMetric с конфигурацией.
    tmc, err := tm.New(tm.Config{
        AdminIDs:       []int64{123456789}, // ваш Telegram User ID
        SampleInterval: 0,                  // по умолчанию 1с
        TriggerCommand: "",                 // по умолчанию "telemetric"
        CatchPanics:    true,               // перехватывать паники бота
    })
    if err != nil {
        log.Fatal(err)
    }
    defer tmc.Close()

    // 2. Создаём адаптер под фреймворк.
    adapter := tgbotapi.NewAdapter(bot, tmc)

    // 3. Регистрируем бизнес-логику бота.
    adapter.SetHandlerFunc(func(ctx context.Context, u tm.Update) error {
        // Ваша бизнес-логика здесь.
        // TeleMetric уже посчитал RPS, latency, инкрементировал счётчики.
        return nil
    })

    // 4. Запускаем приём апдейтов.
    u := tg.NewUpdate(0)
    u.Timeout = 30
    updates := bot.GetUpdatesChan(u)

    for update := range updates {
        adapter.HandleUpdate(update)
    }
}
```

После запуска отправьте боту команду `/telemetric` — и в чат придёт дашборд с inline-кнопками:

```
📊 TeleMetric — Мониторинг бота
━━━━━━━━━━━━━━━━━━━━
Статус: 🟢 OK

⏱ Аптайм
   1м 23с

🌐 Трафик
   RPS:            42.18
   Всего апдейтов: 3 521
   Ошибок:         12
   Паник:          0

⚡ Производительность
   Ср. задержка: 18.42 мс

🔧 Рантайм Go
   Горутины:       127 🟢
   Куча (heap):    12.34 МБ
   Всего RAM:      45.67 МБ
   Пауза GC (посл): 0.82 мс
   Пауза GC (сред): 0.65 мс
━━━━━━━━━━━━━━━━━━━━
Команда вызова: /telemetric
```

Inline-кнопки:
- 🔄 **Обновить** — пересчитать метрики.
- 🪵 **Дамп горутин** — отправить файл с полной трассировкой стеков.
- 📈 **RPS за 60 сек** — ASCII-график нагрузки.
- ℹ️ **Помощь** — краткая справка.

---

## ⚙️ Конфигурация

```go
type Config struct {
    // AdminIDs — список Telegram User ID, имеющих доступ к панели.
    // Сообщения от пользователей не из этого списка игнорируются.
    AdminIDs []int64

    // SampleInterval — интервал обновления RPS-окна.
    // По умолчанию: 1 секунда.
    SampleInterval time.Duration

    // TriggerCommand — команда вызова панели.
    // По умолчанию: "telemetric" (вызывается как /telemetric).
    TriggerCommand string

    // CatchPanics — флаг перехвата паник в middleware.
    // Если true, паника бизнес-логики инкрементирует счётчик TotalPanics
    // и логируется, не роняя процесс бота.
    // По умолчанию: false (паника пробрасывается наверх).
    CatchPanics bool
}
```

### Примеры конфигурации

**Минимальная:**
```go
tm.New(tm.Config{AdminIDs: []int64{123456789}})
```

**С кастомной командой и интервалом:**
```go
tm.New(tm.Config{
    AdminIDs:       []int64{123, 456, 789},
    SampleInterval: 2 * time.Second,
    TriggerCommand: "stats",
    CatchPanics:    true,
})
// Команда вызова: /stats
```

---

## 🔌 Адаптеры под фреймворки

TeleMetric ядро не зависит от Telegram-фреймворка. Подключение происходит через адаптеры:

### go-telegram-bot-api/v5

```go
import (
    tg "github.com/go-telegram-bot-api/telegram-bot-api/v5"
    "github.com/telemetric/telemetric/adapters/tgbotapi"
)

adapter := tgbotapi.NewAdapter(bot, tmc)
adapter.SetHandlerFunc(myHandler)
```

### telego

```go
import (
    "github.com/mymmrac/telego"
    "github.com/telemetric/telemetric/adapters/telego"
)

adapter := telego.NewAdapter(bot, tmc)
adapter.SetHandlerFunc(myHandler)
```

### Свой фреймворк

Реализуйте интерфейс `telemetric.Handler` и используйте `tm.Middleware()` напрямую:

```go
type MyHandler struct{}

func (h *MyHandler) Handle(ctx context.Context, u telemetric.Update) error {
    // ваша логика
    return nil
}

wrapped := tmc.Middleware()(&MyHandler{})

// Для каждого апдейта вызывайте wrapped.Handle(ctx, abstractUpdate)
// где abstractUpdate — это telemetric.Update{UpdateID, FromUserID, Text, Raw}.
```

---

## 📚 API Reference

### `tm.New(cfg Config) (*TeleMetric, error)`

Создаёт экземпляр TeleMetric и запускает фоновую горутину сбора метрик.

### `tm.TeleMetric`

| Метод | Описание |
|---|---|
| `Close() error` | Останавливает фоновые горутины. Вызывать в `defer`. |
| `Middleware() func(Handler) Handler` | Возвращает функцию-обёртку над хэндлером бота. |
| `IsAdmin(userID int64) bool` | Проверяет, имеет ли пользователь доступ к панели. |
| `RenderDashboard() string` | Возвращает текст дашборда (HTML-разметка). |
| `DashboardKeyboard() KeyboardLayout` | Возвращает описание inline-клавиатуры. |
| `HandleCallback(cb CallbackQuery) ActionResponse` | Обрабатывает нажатие на inline-кнопку. |
| `Storage() *MetricsStorage` | Возвращает прямую ссылку на хранилище метрик. |
| `Config() Config` | Возвращает текущую конфигурацию (с дефолтами). |

### `tm.Handler`

```go
type Handler interface {
    Handle(ctx context.Context, update Update) error
}
```

Также есть `tm.HandlerFunc` — адаптер функции в `Handler` (аналог `http.HandlerFunc`).

### `tm.Update`

```go
type Update struct {
    UpdateID   int64
    FromUserID int64
    Text       string
    Raw        any // оригинальный объект апдейта фреймворка
}
```

### `tm.CallbackQuery`

```go
type CallbackQuery struct {
    ID         string
    FromUserID int64
    Data       string
    MessageID  int64
    ChatID     int64
}
```

### `tm.ActionResponse`

Ответ на callback, который адаптер транслирует в вызовы Telegram API:

```go
type ActionResponse struct {
    Suppressed bool             // true — debounce подавил, ничего не делать
    Denied     bool             // true — пользователь не админ
    Text       string           // новый текст для editMessageText
    Keyboard   *KeyboardLayout  // новая клавиатура
    File       *FileAttachment  // файл для sendDocument
    AnswerText string           // текст для answerCallbackQuery
    Alert      bool             // показывать как модальное окно
}
```

---

## ⚡ Performance Impact

### Hot path middleware: 0 аллокаций на запрос

```
BenchmarkInterceptor_Handle_NoAlloc-4    6206139    193.8 ns/op    0 B/op    0 allocs/op
BenchmarkStorage_IncUpdates-4          176012769      6.8 ns/op    0 B/op    0 allocs/op
BenchmarkRPSBuffer_Inc-4                32312724     35.5 ns/op    0 B/op    0 allocs/op
BenchmarkEMA_Update-4                   57605431     21.8 ns/op    0 B/op    0 allocs/op
BenchmarkDashboard_Render-4               213279   6223.0 ns/op 2736 B/op   41 allocs/op
```

| Операция | Время | Аллокаций | Где используется |
|---|---:|---:|---|
| `IncUpdates` | **6.8 нс** | 0 | Каждый апдейт |
| `RPSBuffer.Inc` | 35.5 нс | 0 | Каждый апдейт |
| `EMA.Update` | 21.8 нс | 0 | Каждый апдейт |
| Полный middleware | **193.8 нс** | **0** | Каждый апдейт |
| `Dashboard.Render` | 6.2 мкс | 41 | Только при показе дашборда |

### Итоговая нагрузка на запрос

- **CPU**: ~194 нс на запрос (≈0.02% от типичной обработки апдейта в 10 мс).
- **Память**: 0 байт (zero-allocation).
- **GC**: не оказывает дополнительной нагрузки на hot path.

### Нагрузка в idle

- Фоновая горутина `metricsEngine` просыпается раз в секунду, делает `metrics.Read()` (O(1), без Stop-The-World) и записывает snapshot.
- **CPU в idle**: < 0.1% (один тик в секунду).
- **Память**: ~4 КБ на MetricsStorage + 480 байт на RPS-буфер = **< 5 КБ** постоянной памяти.

### Сравнение с альтернативами

| Подход | Аллокаций/запрос | Stop-The-World | Внешние зависимости |
|---|---:|:---:|:---:|
| **TeleMetric** | **0** | нет | нет |
| `runtime.ReadMemStats()` | 0 | **да** | нет |
| Prometheus client | 2–5 | нет | да |
| OpenTelemetry | 10+ | нет | да |

> TeleMetric использует пакет `runtime/metrics` вместо устаревшего `runtime.ReadMemStats()`, который вызывает Stop-The-World для сбора некоторых счётчиков.

---

## 🧪 Тесты

Запуск всех тестов с race-детектором:

```bash
go test -race -timeout 60s ./...
```

Запуск только обязательного race-теста из ТЗ (5000 параллельных запросов):

```bash
go test -race -run TestInterceptor_Race_5000ParallelRequests -v .
```

Запуск benchmark'ов:

```bash
go test -bench=. -benchmem -benchtime=2s -run='^$' .
```

### Покрытие тестами

| Компонент | Тесты |
|---|---|
| `MetricsStorage` | атомарные счётчики, snapshot, флаг дампа |
| `Interceptor` | подсчёт апдейтов/latency/ошибок/паник, race на 5000 горутин |
| `emaState` | сходимость, сглаживание спайков, конкурентное обновление |
| `rps.Buffer` | инкремент, сумма, оборачивание окна, расчёт RPS |
| `DashboardRenderer` | наличие всех секций, эмодзи статусов, состав клавиатуры |
| `CallbackHandler` | валидация админа, debounce, все действия (refresh/dump/help) |
| `GoroutineDumper` | генерация дампа, защита от повторного вызова |
| Форматирование | `formatBytes`, `formatLatency`, `formatDuration` |

---

## 🔍 Верификация

Полный отчёт о тестировании, верификации и дебаге — в [VERIFICATION.md](VERIFICATION.md).

Краткие результаты:

| Проверка | Результат |
|---|:---:|
| `go build ./...` | ✅ OK |
| `go vet ./...` | ✅ OK |
| `go test -race ./...` (32 теста) | ✅ PASS |
| Покрытие тестами | **87.5%** |
| Race-тест 5000 горутин × 10 запросов | ✅ PASS |
| 0 аллокаций/запрос (hot path) | ✅ Подтверждено |
| Mock-bot demo (runtime-проверка) | ✅ Метрики корректны |

В ходе верификации найден и исправлен 1 баг: некорректный расчёт пауз GC из-за кумулятивной природы гистограммы `/gc/pauses:seconds`.

---

## 🛣 Roadmap

- [x] **Milestone 1**: Сбор системных метрик + Middleware (race-тест 5000)
- [x] **Milestone 2**: Интеграция с Telegram UI (валидация админа, рендеринг, debounce)
- [x] **Milestone 3**: Дампы горутин, адаптеры под `tgbotapi`/`telego`, README
- [ ] Экспорт метрик в Prometheus (опциональный адаптер)
- [ ] WebSocket-стриминг дашборда в реальном времени
- [ ] Тёмная тема дашборда
- [ ] Алерты при превышении порогов (goroutines > N, heap > X)

---

## 📄 Лицензия

MIT License. См. [LICENSE](LICENSE).

---

<div align="center">

**[⬆ Наверх](#-telemetric)**

Сделано с ❤️ для Go-сообщества.

</div>
