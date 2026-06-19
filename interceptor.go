package telemetric

import (
        "context"
        "log"
        "math"
        "sync/atomic"
        "time"
)

// alpha — коэффициент сглаживания EMA для расчёта средней задержки.
//
// L_t = alpha * T_latency + (1 - alpha) * L_{t-1}
//
// Значение 0.1 даёт умеренное сглаживание: новые измерения вносят 10%
// в текущее значение, а 90% остаётся от предыдущего. Это баланс между
// отзывчивостью дашборда и стабильностью отображения.
const alpha = 0.1

// emaState — состояние экспоненциального сглаживания.
//
// Поскольку в hot path мы должны избегать мьютексов, значение EMA хранится
// как int64 в атомарной переменной (в наносекундах). CAS-цикл ниже
// реализует атомарное обновление формулы EMA без захвата блокировки.
type emaState struct {
        value atomic.Int64 // EMA-сглаженное значение в наносекундах
}

// newEMA создаёт новое состояние EMA с нулевым начальным значением.
func newEMA() *emaState {
        var e emaState
        return &e
}

// Update применяет новое измерение к EMA: L_t = alpha * x + (1 - alpha) * L_{t-1}.
//
// Реализация через CAS-цикл:
//  1. Читаем текущее значение.
//  2. Вычисляем новое.
//  3. Пытаемся CAS. Если не удалось — повторяем с актуальным значением.
//
// Это позволяет атомарно обновлять EMA из множества горутин без блокировок.
// Преобразование float64 -> int64 делается через округление, что приемлемо
// для дашборда (потеря точности < 1 нс).
func (e *emaState) Update(x time.Duration) {
        xNs := int64(x)
        for {
                old := e.value.Load()
                newVal := int64(math.Round(alpha*float64(xNs) + (1-alpha)*float64(old)))
                if e.value.CompareAndSwap(old, newVal) {
                        return
                }
        }
}

// Load возвращает текущее EMA-сглаженное значение.
func (e *emaState) Load() time.Duration {
        return time.Duration(e.value.Load())
}

// Interceptor — универсальный middleware для подсчёта входящих апдейтов,
// замера latency и логики расчёта скользящего RPS.
//
// Оборачивает произвольный хэндлер бота. Типовая сигнатура хэндлера
// абстрагирована через интерфейс Handler — конкретные адаптеры под фреймворки
// транслируют свои типы в этот интерфейс.
//
// Потокобезопасен. Может оборачивать один хэндлер многократно (например,
// для разных типов апдейтов), но обычно применяется один раз на точке входа.
type Interceptor struct {
        storage *MetricsStorage
        ema     *emaState
        rpsBuf  rpsBufferLike
}

// rpsBufferLike — минимальный интерфейс, который нужен interceptor'у от RPS-буфера.
// Введён для тестируемости (можно подставить мок).
type rpsBufferLike interface {
        Inc()
}

// newInterceptor создаёт interceptor с привязкой к хранилищу и RPS-буферу.
func newInterceptor(storage *MetricsStorage, rpsBuf rpsBufferLike) *Interceptor {
        return &Interceptor{
                storage: storage,
                ema:     newEMA(),
                rpsBuf:  rpsBuf,
        }
}

// Handler — абстрактный интерфейс обработчика апдейта.
// Адаптеры под конкретные фреймворки реализуют этот интерфейс
// или адаптируют свои типы через обёртки.
type Handler interface {
        // Handle обрабатывает один апдейт. Возвращает ошибку бизнес-логики
        // (не используется для подсчёта ошибок — для этого есть HandleTracked).
        Handle(ctx context.Context, update Update) error
}

// Update — абстракция входящего апдейта Telegram.
// Содержит только те поля, которые нужны middleware для принятия решений.
type Update struct {
        // UpdateID — идентификатор апдейта (для идемпотентности).
        UpdateID int64

        // FromUserID — ID пользователя, инициировавшего апдейт.
        // 0, если апдейт не от пользователя (например, post в канале).
        FromUserID int64

        // Text — текст сообщения (для проверки триггер-команды).
        Text string

        // Raw — ссылка на оригинальный объект апдейта фреймворка.
        // Используется адаптерами для проброса в бизнес-логику.
        Raw any
}

// Wrap оборачивает переданный хэндлер, возвращая новый хэндлер с инструментарием.
//
// Если Config.CatchPanics=true, перехватывает паники бизнес-логики, инкрементирует
// счётчик TotalPanics и логирует stack trace, не роняя процесс бота.
func (i *Interceptor) Wrap(next Handler, catchPanics bool) Handler {
        return &wrappedHandler{
                interceptor: i,
                next:        next,
                catchPanics: catchPanics,
        }
}

// wrappedHandler — результат обёртки хэндлера interceptor'ом.
type wrappedHandler struct {
        interceptor *Interceptor
        next        Handler
        catchPanics bool
}

// Handle реализует Handler. Выполняет следующую последовательность:
//  1. Замеряет время старта (time.Now()).
//  2. Инкрементирует счётчик TotalUpdates.
//  3. Инкрементирует RPS-буфер.
//  4. Вызывает бизнес-логику (с опциональным recover).
//  5. Замеряет latency и обновляет EMA.
//  6. При ошибке бизнес-логики — инкрементирует TotalErrors.
func (h *wrappedHandler) Handle(ctx context.Context, update Update) (err error) {
        // Hot path — атомарные операции без блокировок.
        h.interceptor.storage.IncUpdates()
        h.interceptor.rpsBuf.Inc()

        start := time.Now()

        // Опциональный перехват паник.
        if h.catchPanics {
                defer func() {
                        if r := recover(); r != nil {
                                h.interceptor.storage.IncPanics()
                                log.Printf("telemetric: перехвачена паника в хэндлере: %v", r)
                                err = nil // проглатываем панику
                        }
                }()
        }

        // Вызов бизнес-логики.
        callErr := h.next.Handle(ctx, update)

        // Замер latency.
        latency := time.Since(start)
        h.interceptor.ema.Update(latency)
        h.interceptor.storage.SetLatency(h.interceptor.ema.Load())

        // Подсчёт ошибок бизнес-логики.
        if callErr != nil {
                h.interceptor.storage.IncErrors()
        }
        return callErr
}

// Импорт context и log — выше, чтобы сохранить читаемость.

// HandlerFunc — адаптер функции в [Handler], аналог http.HandlerFunc.
//
// Типовой сценарий:
//
//      tm.Middleware()(telemetric.HandlerFunc(func(ctx context.Context, u telemetric.Update) error {
//          // бизнес-логика
//          return nil
//      }))
type HandlerFunc func(context.Context, Update) error

// Handle реализует [Handler].
func (f HandlerFunc) Handle(ctx context.Context, u Update) error {
        return f(ctx, u)
}

// handlerFunc — алиас для внутреннего использования (короткое имя).
type handlerFunc = HandlerFunc
