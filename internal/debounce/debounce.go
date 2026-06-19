// Package debounce — внутренний пакет TeleMetric, реализующий debounce-фильтр
// для защиты от превышения лимитов Telegram на частоту изменения сообщений
// (Flood control: не более 5 перерисовок в секунду для одного сообщения).
//
// При частых кликах пользователя на кнопку «Обновить» реальный вызов
// editMessageText блокируется на заданное время (по умолчанию 800 мс).
package debounce

import (
	"sync"
	"time"
)

// Filter — debounce-фильтр на основе скользящего окна.
//
// Потокобезопасен. Ключевой метод [Filter.Allow] возвращает true только если
// с момента последнего "пропущенного" вызова прошло не менее Window времени.
// Все вызовы в течение окна Window игнорируются.
type Filter struct {
	mu     sync.Mutex
	last   time.Time
	window time.Duration
}

// New создаёт новый фильтр с заданным окном подавления.
//
// Например, New(800 * time.Millisecond) подавляет все вызовы Allow(),
// возвращающие true, в течение 800 мс после последнего успешного пропуска.
func New(window time.Duration) *Filter {
	return &Filter{
		window: window,
	}
}

// Allow возвращает true, если с момента последнего успешного вызова Allow
// прошло не менее Window времени. В этом случае внутренний таймер
// обновляется. Возвращает false, если вызов подавлен debounce-фильтром.
func (f *Filter) Allow() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	now := time.Now()
	if now.Sub(f.last) >= f.window {
		f.last = now
		return true
	}
	return false
}

// Reset сбрасывает внутренний таймер, делая следующий вызов Allow успешным
// независимо от того, сколько времени прошло с момента последнего вызова.
// Используется, например, при переключении между разделами дашборда,
// когда немедленная перерисовка более важна, чем rate-limit.
func (f *Filter) Reset() {
	f.mu.Lock()
	f.last = time.Time{}
	f.mu.Unlock()
}

// Window возвращает сконфигурированный размер окна подавления.
func (f *Filter) Window() time.Duration {
	return f.window
}
