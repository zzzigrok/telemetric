package telemetric

import (
        "fmt"
        "strings"
        "time"
)

// === Типы для View Layer ===

// KeyboardLayout — фреймворко-независимое описание inline-клавиатуры.
// Адаптеры под конкретные фреймворки транслируют эту структуру в свои типы.
type KeyboardLayout struct {
        Rows [][]KeyboardButton
}

// KeyboardButton — одна кнопка inline-клавиатуры.
type KeyboardButton struct {
        Text     string // видимый текст кнопки
        Callback string // callback data, по которой CallbackHandler сопоставляет действие
}

// CallbackQuery — абстракция нажатия на inline-кнопку.
type CallbackQuery struct {
        // ID — идентификатор callback'а (для answerCallbackQuery).
        ID string

        // FromUserID — ID пользователя, нажавшего на кнопку.
        FromUserID int64

        // Data — callback data кнопки.
        Data string

        // MessageID — ID сообщения, к которому привязана клавиатура.
        // Используется адаптером для editMessageText.
        MessageID int64

        // ChatID — ID чата, в котором находится сообщение.
        ChatID int64
}

// ActionResponse — инструкция адаптеру: что сделать в ответ на callback.
type ActionResponse struct {
        // Suppressed=true означает, что callback подавлен debounce-фильтром.
        // Адаптер должен просто answerCallbackQuery и ничего не редактировать.
        Suppressed bool

        // Denied=true означает, что пользователь не является администратором.
        // Адаптер должен ответить "доступ запрещён" и не выполнять действие.
        Denied bool

        // Text — новый текст сообщения для editMessageText.
        // Пустой, если Suppressed или Denied.
        Text string

        // Keyboard — новая inline-клавиатура. nil, если клавиатура не меняется.
        Keyboard *KeyboardLayout

        // File — файл для отправки через sendDocument (например, дамп горутин).
        // nil, если файл не нужен.
        File *FileAttachment

        // AnswerText — текст для answerCallbackQuery (короткое уведомление).
        // Пусто, если уведомление не нужно.
        AnswerText string

        // Alert — показывать ли answerCallbackQuery как модальное окно.
        Alert bool
}

// FileAttachment — описание файла для отправки через sendDocument.
type FileAttachment struct {
        // Name — имя файла (например, goroutines_dump_20240101_120000.txt).
        Name string

        // Content — содержимое файла в виде байт.
        Content []byte
}

// === DashboardRenderer ===

// DashboardRenderer — рендерер текстового дашборда.
//
// Генерирует текстовое представление метрик в формате, пригодном для
// отправки в Telegram-чат. Использует эмодзи состояния (🟢, 🔴, 📊)
// для визуального выделения здоровых/проблемных зон.
type DashboardRenderer struct {
        triggerCommand string
}

// NewDashboardRenderer создаёт рендерер с заданной триггер-командой.
func NewDashboardRenderer(triggerCommand string) *DashboardRenderer {
        return &DashboardRenderer{triggerCommand: triggerCommand}
}

// Render генерирует текст дашборда из снимка метрик.
//
// Возвращает строку с Markdown-разметкой (Telegram поддерживает MarkdownV2,
// но для простоты используем обычный текст с эмодзи — это работает в любом
// режиме форматирования).
func (r *DashboardRenderer) Render(s MetricsSnapshot) string {
        var b strings.Builder

        // === Заголовок ===
        b.WriteString("📊 <b>TeleMetric — Мониторинг бота</b>\n")
        b.WriteString("━━━━━━━━━━━━━━━━━━━━\n\n")

        // === Статус ===
        status := r.statusEmoji(s)
        b.WriteString(fmt.Sprintf("Статус: %s %s\n\n", status.emoji, status.text))

        // === Uptime ===
        b.WriteString("⏱ <b>Аптайм</b>\n")
        b.WriteString(fmt.Sprintf("   %s\n\n", formatDuration(s.Uptime())))

        // === Трафик ===
        b.WriteString("🌐 <b>Трафик</b>\n")
        b.WriteString(fmt.Sprintf("   RPS:            <b>%.2f</b>\n", s.RPS()))
        b.WriteString(fmt.Sprintf("   Всего апдейтов: <b>%d</b>\n", s.TotalUpdates))
        b.WriteString(fmt.Sprintf("   Ошибок:         <b>%d</b>\n", s.TotalErrors))
        b.WriteString(fmt.Sprintf("   Паник:          <b>%d</b>\n\n", s.TotalPanics))

        // === Производительность ===
        b.WriteString("⚡ <b>Производительность</b>\n")
        b.WriteString(fmt.Sprintf("   Ср. задержка: <b>%s</b>\n", formatLatency(s.AvgLatency)))

        // === Рантайм Go ===
        b.WriteString("\n🔧 <b>Рантайм Go</b>\n")
        b.WriteString(fmt.Sprintf("   Горутины:       <b>%d</b> %s\n", s.Goroutines, goroutineStatus(s.Goroutines)))
        b.WriteString(fmt.Sprintf("   Куча (heap):    <b>%s</b>\n", formatBytes(s.HeapBytes)))
        b.WriteString(fmt.Sprintf("   Всего RAM:      <b>%s</b>\n", formatBytes(s.TotalBytes)))
        b.WriteString(fmt.Sprintf("   Пауза GC (посл): <b>%s</b>\n", formatLatency(time.Duration(s.LastGCPauseNano))))
        b.WriteString(fmt.Sprintf("   Пауза GC (сред): <b>%s</b>\n", formatLatency(s.AvgGCPause())))

        // === Footer ===
        b.WriteString("\n━━━━━━━━━━━━━━━━━━━━\n")
        b.WriteString(fmt.Sprintf("Команда вызова: <code>/%s</code>\n", r.triggerCommand))

        return b.String()
}

// Keyboard возвращает стандартную inline-клавиатуру дашборда.
func (r *DashboardRenderer) Keyboard() KeyboardLayout {
        return KeyboardLayout{
                Rows: [][]KeyboardButton{
                        {
                                {Text: "🔄 Обновить", Callback: CallbackRefresh},
                        },
                        {
                                {Text: "🪵 Дамп горутин", Callback: CallbackDumpGoroutines},
                        },
                        {
                                {Text: "📈 RPS за 60 сек", Callback: CallbackRPSCurve},
                                {Text: "ℹ️ Помощь", Callback: CallbackHelp},
                        },
                },
        }
}

// === Callback константы ===

const (
        CallbackRefresh         = "tm:refresh"
        CallbackDumpGoroutines  = "tm:dump_goroutines"
        CallbackRPSCurve        = "tm:rps_curve"
        CallbackHelp            = "tm:help"
)

// === Вспомогательные функции ===

type statusInfo struct {
        emoji string
        text  string
}

// statusEmoji определяет сводный статус системы на основе снимка метрик.
//
// Логика:
//   - 🔴 Critical — есть паники ИЛИ горутин > 10000 ИЛИ куча > 1GB.
//   - 🟡 Warning — есть ошибки ИЛИ горутин > 1000 ИЛИ куча > 500MB.
//   - 🟢 OK — всё в норме.
func (r *DashboardRenderer) statusEmoji(s MetricsSnapshot) statusInfo {
        if s.TotalPanics > 0 || s.Goroutines > 10000 || s.HeapBytes > 1<<30 {
                return statusInfo{emoji: "🔴", text: "Critical"}
        }
        if s.TotalErrors > 0 || s.Goroutines > 1000 || s.HeapBytes > 500<<20 {
                return statusInfo{emoji: "🟡", text: "Warning"}
        }
        return statusInfo{emoji: "🟢", text: "OK"}
}

// goroutineStatus возвращает эмодзи-индикатор для числа горутин.
func goroutineStatus(n uint64) string {
        switch {
        case n > 10000:
                return "🔴"
        case n > 1000:
                return "🟡"
        default:
                return "🟢"
        }
}

// formatLatency форматирует задержку в человекочитаемый вид.
func formatLatency(d time.Duration) string {
        switch {
        case d == 0:
                return "—"
        case d < time.Microsecond:
                return fmt.Sprintf("%d нс", d.Nanoseconds())
        case d < time.Millisecond:
                return fmt.Sprintf("%.2f мкс", float64(d.Nanoseconds())/1000)
        case d < time.Second:
                return fmt.Sprintf("%.2f мс", float64(d.Nanoseconds())/1e6)
        default:
                return d.String()
        }
}

// formatBytes форматирует размер в байтах в человекочитаемый вид.
func formatBytes(b uint64) string {
        const unit = 1024
        if b < unit {
                return fmt.Sprintf("%d Б", b)
        }
        // Кириллические суффиксы — каждый символ многобайтовый в UTF-8,
        // поэтому индексируем через []rune, а не напрямую по строке.
        suffixes := []rune("КМГТП")
        div, exp := uint64(unit), 0
        for n := b / unit; n >= unit; n /= unit {
                div *= unit
                exp++
        }
        if exp >= len(suffixes) {
                exp = len(suffixes) - 1
        }
        return fmt.Sprintf("%.2f %cБ", float64(b)/float64(div), suffixes[exp])
}

// formatDuration форматирует длительность в виде "1д 2ч 3м 4с".
func formatDuration(d time.Duration) string {
        if d < 0 {
                d = 0
        }
        days := int(d / (24 * time.Hour))
        d -= time.Duration(days) * 24 * time.Hour
        hours := int(d / time.Hour)
        d -= time.Duration(hours) * time.Hour
        mins := int(d / time.Minute)
        d -= time.Duration(mins) * time.Minute
        secs := int(d / time.Second)

        if days > 0 {
                return fmt.Sprintf("%dд %dч %dм %dс", days, hours, mins, secs)
        }
        if hours > 0 {
                return fmt.Sprintf("%dч %dм %dс", hours, mins, secs)
        }
        if mins > 0 {
                return fmt.Sprintf("%dм %dс", mins, secs)
        }
        return fmt.Sprintf("%dс", secs)
}
