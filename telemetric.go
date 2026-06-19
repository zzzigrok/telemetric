package telemetric

import (
	"context"
	"errors"
	"time"

	"github.com/telemetric/telemetric/internal/debounce"
	"github.com/telemetric/telemetric/internal/rps"
)

// TeleMetric — основной тип библиотеки, агрегирующий все подсистемы.
//
// Создаётся через [New] и должен быть закрыт через [TeleMetric.Close] для
// корректной остановки фоновых горутин.
//
// Потокобезопасен после инициализации. Не должен копироваться после создания.
type TeleMetric struct {
	cfg     Config
	storage *MetricsStorage
	rpsBuf  *rps.Buffer
	engine  *metricsEngine

	// interceptor создан один раз и переиспользуется между Wrap-вызовами.
	interceptor *Interceptor

	// View Layer
	render    *DashboardRenderer
	callbacks *CallbackHandler

	// Управление жизненным циклом
	cancel  context.CancelFunc
	ctx     context.Context
	done    chan struct{}
	closed  bool
}

// New создаёт новый экземпляр TeleMetric с заданной конфигурацией.
//
// Запускает фоновую горутину сбора метрик рантайма. Не забудьте вызвать
// [TeleMetric.Close] для освобождения ресурсов.
//
// Возвращает ошибку, если конфигурация невалидна (нет AdminIDs, нулевой
// SampleInterval и т.д.).
func New(cfg Config) (*TeleMetric, error) {
	cfg = cfg.withDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	storage := NewMetricsStorage(time.Now())
	rpsBuf := rps.New()
	engine := newMetricsEngine(storage, rpsBuf, cfg.SampleInterval)
	interceptor := newInterceptor(storage, rpsBuf)

	render := NewDashboardRenderer(cfg.TriggerCommand)
	debounceFilter := debounce.New(defaultDebounceWindow)
	callbacks := NewCallbackHandler(storage, render, debounceFilter, cfg.AdminIDs, cfg.TriggerCommand)

	ctx, cancel := context.WithCancel(context.Background())
	tm := &TeleMetric{
		cfg:        cfg,
		storage:    storage,
		rpsBuf:     rpsBuf,
		engine:     engine,
		interceptor: interceptor,
		render:     render,
		callbacks:  callbacks,
		ctx:        ctx,
		cancel:     cancel,
		done:       make(chan struct{}),
	}

	// Запуск фоновой горутины сбора метрик.
	go func() {
		defer close(tm.done)
		engine.Run(ctx)
	}()

	return tm, nil
}

// defaultDebounceWindow — стандартное окно подавления перерисовок дашборда.
// 800 мс: меньше, чем лимит Telegram (5/сек = 200 мс), но с запасом на
// сетевую задержку и сериализацию запросов.
const defaultDebounceWindow = 800 * time.Millisecond

// Close останавливает фоновые горутины и освобождает ресурсы.
// Безопасен для повторного вызова.
func (tm *TeleMetric) Close() error {
	if tm.closed {
		return nil
	}
	tm.closed = true
	tm.cancel()
	<-tm.done
	return nil
}

// Storage возвращает ссылку на центральное хранилище метрик.
// Используется адаптерами и расширенными сценариями (например, для
// интеграции с внешними системами экспорта метрик).
func (tm *TeleMetric) Storage() *MetricsStorage {
	return tm.storage
}

// Config возвращает текущую конфигурацию библиотеки (с применёнными
// значениями по умолчанию).
func (tm *TeleMetric) Config() Config {
	return tm.cfg
}

// === Hot path API ===

// Middleware возвращает функцию-обёртку над хэндлером бота.
//
// Типовой паттерн использования:
//
//	handler := tm.Middleware()(myHandler)
//
// Если Config.CatchPanics=true, обёрнутый хэндлер не паникует.
func (tm *TeleMetric) Middleware() func(Handler) Handler {
	return func(next Handler) Handler {
		return tm.interceptor.Wrap(next, tm.cfg.CatchPanics)
	}
}

// === View Layer API ===

// IsAdmin проверяет, имеет ли пользователь с заданным ID доступ к панели.
// Используется адаптерами для фильтрации входящих команд.
func (tm *TeleMetric) IsAdmin(userID int64) bool {
	return tm.callbacks.IsAdmin(userID)
}

// RenderDashboard возвращает текстовое представление дашборда для отправки
// в чат. Используется адаптерами при первичной отрисовке.
func (tm *TeleMetric) RenderDashboard() string {
	return tm.render.Render(tm.storage.Snapshot())
}

// DashboardKeyboard возвращает описание inline-клавиатуры дашборда.
// Используется адаптерами для трансляции в специфичный тип фреймворка.
func (tm *TeleMetric) DashboardKeyboard() KeyboardLayout {
	return tm.render.Keyboard()
}

// HandleCallback обрабатывает нажатие на inline-кнопку.
// Возвращает ActionResponse с инструкциями для адаптера: какой текст отправить,
// какую клавиатуру прикрепить, какой файл прикрепить.
//
// Защищён debounce-фильтром от спама кликов: если с последнего обновления
// прошло меньше 800 мс, возвращает ActionResponse с Suppressed=true,
// и адаптер должен проигнорировать такой ответ.
func (tm *TeleMetric) HandleCallback(callback CallbackQuery) ActionResponse {
	return tm.callbacks.Handle(callback)
}

// === Errors ===

// ErrAlreadyClosed возвращается при попытке использовать закрытый TeleMetric.
var ErrAlreadyClosed = errors.New("telemetric: библиотека уже закрыта")
