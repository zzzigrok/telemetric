package telemetric

import (
	"fmt"
	"strings"
	"time"

	"github.com/telemetric/telemetric/internal/debounce"
)

// CallbackHandler — обработчик нажатий на inline-кнопки дашборда.
//
// Отвечает за:
//   - Валидацию User.ID на соответствие срезу AdminIDs.
//   - Защиту от спама кликов через debounce-фильтр (800 мс).
//   - Маршрутизацию callback data по действиям (refresh, dump, rps_curve, help).
//
// Потокобезопасен. Не хранит состояние сессии — каждый вызов Handle
// независим и оперирует снимком MetricsStorage.
type CallbackHandler struct {
	storage   *MetricsStorage
	render    *DashboardRenderer
	debounce  *debounce.Filter
	adminIDs  map[int64]struct{}
	trigger   string
	dumper    *GoroutineDumper // генератор дампов горутин
}

// NewCallbackHandler создаёт обработчик с заданными зависимостями.
func NewCallbackHandler(
	storage *MetricsStorage,
	render *DashboardRenderer,
	debounceFilter *debounce.Filter,
	adminIDs []int64,
	trigger string,
) *CallbackHandler {
	adminSet := make(map[int64]struct{}, len(adminIDs))
	for _, id := range adminIDs {
		adminSet[id] = struct{}{}
	}
	return &CallbackHandler{
		storage:  storage,
		render:   render,
		debounce: debounceFilter,
		adminIDs: adminSet,
		trigger:  trigger,
		dumper:   NewGoroutineDumper(storage),
	}
}

// IsAdmin проверяет, имеет ли пользователь с заданным ID доступ к панели.
func (h *CallbackHandler) IsAdmin(userID int64) bool {
	_, ok := h.adminIDs[userID]
	return ok
}

// Handle обрабатывает входящий callback.
//
// Логика:
//  1. Проверка на администратора. Если не админ — ActionResponse{Denied: true}.
//  2. Маршрутизация по CallbackQuery.Data.
//  3. Для действия refresh — проверка debounce. Если подавлено — ActionResponse{Suppressed: true}.
//  4. Выполнение действия и формирование ActionResponse.
func (h *CallbackHandler) Handle(cb CallbackQuery) ActionResponse {
	// 1. Проверка прав.
	if !h.IsAdmin(cb.FromUserID) {
		return ActionResponse{
			Denied:     true,
			AnswerText: "🚫 Доступ к панели мониторинга запрещён",
			Alert:      true,
		}
	}

	// 2. Маршрутизация.
	switch cb.Data {
	case CallbackRefresh:
		return h.handleRefresh(cb)
	case CallbackDumpGoroutines:
		return h.handleDumpGoroutines(cb)
	case CallbackRPSCurve:
		return h.handleRPSCurve(cb)
	case CallbackHelp:
		return h.handleHelp(cb)
	default:
		return ActionResponse{
			AnswerText: "❓ Неизвестная команда",
			Alert:      false,
		}
	}
}

// handleRefresh обрабатывает нажатие "🔄 Обновить".
//
// Защищён debounce-фильтром: если с последнего обновления прошло меньше
// 800 мс, возвращает Suppressed=true, и адаптер должен просто ответить
// answerCallbackQuery без editMessageText.
func (h *CallbackHandler) handleRefresh(cb CallbackQuery) ActionResponse {
	if !h.debounce.Allow() {
		return ActionResponse{
			Suppressed: true,
			AnswerText: "",
		}
	}

	text := h.render.Render(h.storage.Snapshot())
	kb := h.render.Keyboard()
	return ActionResponse{
		Text:     text,
		Keyboard: &kb,
	}
}

// handleDumpGoroutines обрабатывает нажатие "🪵 Дамп горутин".
//
// Защищён от повторного вызова через MetricsStorage.TryStartDump: если
// предыдущий дамп ещё не завершился, возвращает сообщение о занятости.
func (h *CallbackHandler) handleDumpGoroutines(cb CallbackQuery) ActionResponse {
	if !h.debounce.Allow() {
		return ActionResponse{Suppressed: true}
	}

	file, err := h.dumper.Dump()
	if err != nil {
		return ActionResponse{
			AnswerText: fmt.Sprintf("❌ Ошибка дампа: %v", err),
			Alert:      true,
		}
	}
	if file == nil {
		// Предыдущий дамп ещё выполняется.
		return ActionResponse{
			AnswerText: "⏳ Предыдущий дамп ещё выполняется, подождите…",
			Alert:      false,
		}
	}

	return ActionResponse{
		File:       file,
		AnswerText: fmt.Sprintf("🪵 Дамп горутин готов: %s", file.Name),
		Alert:      false,
	}
}

// handleRPSCurve обрабатывает нажатие "📈 RPS за 60 сек".
//
// Возвращает текстовый ASCII-график RPS за последние 60 секунд.
func (h *CallbackHandler) handleRPSCurve(cb CallbackQuery) ActionResponse {
	if !h.debounce.Allow() {
		return ActionResponse{Suppressed: true}
	}

	snap := h.storage.Snapshot()
	text := renderRPSCurve(snap.RPSBuffer)
	return ActionResponse{
		Text:       text,
		AnswerText: "📈 График RPS обновлён",
	}
}

// handleHelp обрабатывает нажатие "ℹ️ Помощь".
func (h *CallbackHandler) handleHelp(cb CallbackQuery) ActionResponse {
	// Help не требует debounce — это статичный текст.
	var b strings.Builder
	b.WriteString("ℹ️ <b>TeleMetric — справка</b>\n\n")
	b.WriteString("Доступные действия:\n")
	b.WriteString("• 🔄 <b>Обновить</b> — обновить метрики\n")
	b.WriteString("• 🪵 <b>Дамп горутин</b> — получить файл с трассировкой всех горутин\n")
	b.WriteString("• 📈 <b>RPS за 60 сек</b> — ASCII-график нагрузки\n")
	b.WriteString("• ℹ️ <b>Помощь</b> — этот текст\n\n")
	b.WriteString(fmt.Sprintf("Команда вызова панели: <code>/%s</code>\n", h.trigger))
	b.WriteString(fmt.Sprintf("Ваш User ID: <code>%d</code>\n", cb.FromUserID))

	return ActionResponse{
		Text:       b.String(),
		AnswerText: "ℹ️ Справка открыта",
	}
}

// renderRPSCurve строит ASCII-график RPS за последние 60 секунд.
//
// Использует символы блока Unicode (▁▂▃▄▅▆▇█) для отображения высоты столбца.
// График ориентирован "свежие данные справа" — слот head буфера
// (текущая секунда) находится справа.
func renderRPSCurve(buf [60]uint64) string {
	const blocks = "▁▂▃▄▅▆▇█"
	var maxVal uint64
	for _, v := range buf {
		if v > maxVal {
			maxVal = v
		}
	}

	var b strings.Builder
	b.WriteString("📈 <b>RPS за последние 60 секунд</b>\n\n")
	b.WriteString("<code>")

	if maxVal == 0 {
		b.WriteString("└────────────────────────────────────────────────────────────┘\n")
		b.WriteString(" (нет данных)\n")
		b.WriteString("</code>\n\n")
		b.WriteString(fmt.Sprintf("Максимум: 0   Среднее: 0.00   Текущий: 0\n"))
		return b.String()
	}

	// Строим график справа налево: позиция справа = текущая секунда.
	for _, v := range buf {
		if v == 0 {
			b.WriteByte(' ')
			continue
		}
		// Нормализуем к 0..7.
		idx := int(float64(v) / float64(maxVal) * 7)
		if idx > 7 {
			idx = 7
		}
		if idx < 0 {
			idx = 0
		}
		b.WriteByte(blocks[idx])
	}
	b.WriteString("\n")

	// Ось X.
	b.WriteString("└────────────────────────────────────────────────────────────┘\n")
	b.WriteString(" -60с                                                       0с\n")
	b.WriteString("</code>\n\n")

	// Сводка.
	var sum uint64
	for _, v := range buf {
		sum += v
	}
	avg := float64(sum) / 60.0
	current := buf[time.Now().Second()%60] // приблизительная текущая секунда
	b.WriteString(fmt.Sprintf("Максимум: <b>%d</b>   Среднее: <b>%.2f</b>   Текущий: <b>%d</b>\n",
		maxVal, avg, current))

	return b.String()
}
