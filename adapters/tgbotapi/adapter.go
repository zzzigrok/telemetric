// Package tgbotapi — адаптер TeleMetric под фреймворк go-telegram-bot-api v5.
//
// go-telegram-bot-api/telegram-bot-api — самый популярный Telegram-фреймворк
// для Go. Адаптер транслирует абстракции TeleMetric (Handler, Update,
// CallbackQuery, ActionResponse) в типы фреймворка.
//
// Типовой сценарий использования:
//
//      bot, err := tgbotapi.NewBotAPI(token)
//      if err != nil { log.Fatal(err) }
//
//      tm, _ := telemetric.New(telemetric.Config{
//          AdminIDs: []int64{adminID},
//      })
//      defer tm.Close()
//
//      adapter := tgbotapi.NewAdapter(bot, tm)
//
//      u := tgbotapi.NewUpdate(0)
//      updates := bot.GetUpdatesChan(u)
//
//      for update := range updates {
//          adapter.HandleUpdate(update)
//      }
package tgbotapi

import (
        "context"
        "fmt"
        "log"

        tg "github.com/go-telegram-bot-api/telegram-bot-api/v5"

        tm "github.com/telemetric/telemetric"
)

// Adapter — адаптер TeleMetric под go-telegram-bot-api v5.
//
// Хранит ссылку на bot API и TeleMetric, реализует логику маршрутизации
// входящих апдейтов: проверка триггер-команды, валидация админа, рендеринг
// дашборда, обработка callback'ов.
type Adapter struct {
        bot *tg.BotAPI
        tm  *tm.TeleMetric

        // handler — бизнес-логика бота, обёрнутая middleware TeleMetric.
        handler tm.Handler

        // userBotHandler — callback, который вызывающий код зарегистрировал
        // для обработки "нормальных" апдейтов (не команд мониторинга).
        // Если nil, апдейты просто считаются в метриках без вызова.
        userBotHandler func(context.Context, tm.Update) error

        // lastDashboardMessageID — ID последнего отправленного сообщения с
        // дашбордом в каждом чате. Используется для editMessageText вместо
        // отправки нового сообщения при обновлении.
        lastDashboardMessageID map[int64]int64
}

// NewAdapter создаёт адаптер. После создания нужно вызвать [Adapter.SetHandler]
// для регистрации бизнес-логики бота (необязательно — без него адаптер
// работает только как панель мониторинга).
func NewAdapter(bot *tg.BotAPI, t *tm.TeleMetric) *Adapter {
        a := &Adapter{
                bot:                    bot,
                tm:                     t,
                lastDashboardMessageID: make(map[int64]int64),
        }
        // По умолчанию handler — no-op, оборачиваем middleware.
        a.handler = a.tm.Middleware()(noopHandler{})
        return a
}

// SetHandler регистрирует бизнес-логику бота. Вызывайте ДО начала приёма апдейтов.
func (a *Adapter) SetHandler(h tm.Handler) {
        a.handler = a.tm.Middleware()(h)
}

// SetHandlerFunc — то же, что SetHandler, но принимает функцию.
func (a *Adapter) SetHandlerFunc(fn func(context.Context, tm.Update) error) {
        a.SetHandler(handlerFunc(fn))
}

// HandleUpdate обрабатывает один апдейт из tg.UpdatesChan.
//
// Логика:
//  1. Если апдейт — callback query от админа → handleCallback.
//  2. Если апдейт — команда /<trigger> от админа → handleTrigger.
//  3. Иначе → проброс в handler бизнес-логики (через middleware).
func (a *Adapter) HandleUpdate(update tg.Update) {
        ctx := context.Background()

        // 1. Callback query.
        if update.CallbackQuery != nil {
                a.handleCallback(ctx, update.CallbackQuery)
                return
        }

        // Конвертация в абстрактный Update.
        abstract := convertUpdate(update)

        // 2. Команда триггера.
        if update.Message != nil && update.Message.IsCommand() {
                if update.Message.Command() == a.tm.Config().TriggerCommand {
                        if a.tm.IsAdmin(abstract.FromUserID) {
                                a.handleTrigger(ctx, update.Message.Chat.ID)
                                return
                        }
                        // Не админ — отправляем отказ.
                        a.sendDenied(update.Message.Chat.ID)
                        return
                }
        }

        // 3. Проброс в бизнес-логику (через middleware TeleMetric).
        if err := a.handler.Handle(ctx, abstract); err != nil {
                log.Printf("telemetric: ошибка в хэндлере бота: %v", err)
        }
}

// handleTrigger отправляет дашборд в чат. Если в этом чате уже есть
// активное сообщение дашборда, оно редактируется; иначе создаётся новое.
func (a *Adapter) handleTrigger(ctx context.Context, chatID int64) {
        text := a.tm.RenderDashboard()
        kb := a.tm.DashboardKeyboard()
        keyboard := convertKeyboard(kb)

        if msgID, ok := a.lastDashboardMessageID[chatID]; ok {
                // Редактируем существующее сообщение.
                edit := tg.NewEditMessageTextAndMarkup(chatID, int(msgID), text, keyboard)
                if _, err := a.bot.Request(edit); err != nil {
                        // Если редактирование не удалось (например, сообщение удалено),
                        // отправляем новое.
                        a.sendNewDashboard(chatID, text, keyboard)
                }
                return
        }
        a.sendNewDashboard(chatID, text, keyboard)
}

// sendNewDashboard отправляет новое сообщение с дашбордом.
func (a *Adapter) sendNewDashboard(chatID int64, text string, keyboard tg.InlineKeyboardMarkup) {
        msg := tg.NewMessage(chatID, text)
        msg.ParseMode = tg.ModeHTML
        msg.ReplyMarkup = keyboard
        sent, err := a.bot.Send(msg)
        if err != nil {
                log.Printf("telemetric: ошибка отправки дашборда: %v", err)
                return
        }
        a.lastDashboardMessageID[chatID] = int64(sent.MessageID)
}

// sendDenied отправляет сообщение об отказе в доступе.
func (a *Adapter) sendDenied(chatID int64) {
        msg := tg.NewMessage(chatID, "🚫 Доступ к панели мониторинга запрещён.")
        _, _ = a.bot.Send(msg)
}

// handleCallback обрабатывает нажатие на inline-кнопку.
func (a *Adapter) handleCallback(ctx context.Context, cq *tg.CallbackQuery) {
        abstract := tm.CallbackQuery{
                ID:         cq.ID,
                FromUserID: cq.From.ID,
                Data:       cq.Data,
                MessageID:  int64(cq.Message.MessageID),
                ChatID:     cq.Message.Chat.ID,
        }

        resp := a.tm.HandleCallback(abstract)

        // AnswerCallbackQuery — обязательно для каждого callback'а,
        // иначе у пользователя остаётся "часики" на кнопке.
        callback := tg.NewCallback(cq.ID, resp.AnswerText)
        callback.ShowAlert = resp.Alert
        _, _ = a.bot.Request(callback)

        if resp.Suppressed {
                return
        }
        if resp.Denied {
                return
        }

        // Если есть файл — отправляем через sendDocument.
        if resp.File != nil {
                file := tg.FileReader{
                        Name:   resp.File.Name,
                        Reader: newBytesReader(resp.File.Content),
                }
                doc := tg.NewDocument(cq.Message.Chat.ID, file)
                doc.Caption = fmt.Sprintf("🪵 Дамп горутин: %s", resp.File.Name)
                _, _ = a.bot.Send(doc)
                return
        }

        // Если есть текст — редактируем сообщение.
        if resp.Text != "" {
                keyboard := tg.NewInlineKeyboardMarkup()
                if resp.Keyboard != nil {
                        keyboard = convertKeyboard(*resp.Keyboard)
                }
                edit := tg.NewEditMessageTextAndMarkup(
                        cq.Message.Chat.ID,
                        cq.Message.MessageID,
                        resp.Text,
                        keyboard,
                )
                edit.ParseMode = tg.ModeHTML
                if _, err := a.bot.Request(edit); err != nil {
                        log.Printf("telemetric: ошибка редактирования сообщения: %v", err)
                }
        }
}

// === Конвертеры типов ===

// convertUpdate транслирует tg.Update в абстрактный tm.Update.
func convertUpdate(update tg.Update) tm.Update {
        out := tm.Update{Raw: update}
        if update.Message != nil {
                out.UpdateID = int64(update.UpdateID)
                out.Text = update.Message.Text
                if update.Message.From != nil {
                        out.FromUserID = update.Message.From.ID
                }
        } else if update.CallbackQuery != nil {
                out.UpdateID = int64(update.UpdateID)
                out.FromUserID = update.CallbackQuery.From.ID
                out.Text = update.CallbackQuery.Data
        } else {
                out.UpdateID = int64(update.UpdateID)
        }
        return out
}

// convertKeyboard транслирует tm.KeyboardLayout в tg.InlineKeyboardMarkup.
func convertKeyboard(kb tm.KeyboardLayout) tg.InlineKeyboardMarkup {
        var rows [][]tg.InlineKeyboardButton
        for _, row := range kb.Rows {
                var buttons []tg.InlineKeyboardButton
                for _, btn := range row {
                        buttons = append(buttons, tg.NewInlineKeyboardButtonData(btn.Text, btn.Callback))
                }
                rows = append(rows, buttons)
        }
        return tg.NewInlineKeyboardMarkup(rows...)
}

// bytesReader — обёртка над []byte для удовлетворения интерфейса io.Reader,
// требуемого tg.FileReader.
type bytesReader struct {
        data []byte
        pos  int
}

func (r *bytesReader) Read(p []byte) (int, error) {
        if r.pos >= len(r.data) {
                return 0, fmt.Errorf("EOF")
        }
        n := copy(p, r.data[r.pos:])
        r.pos += n
        return n, nil
}

// newBytesReader создаёт io.Reader из []byte.
func newBytesReader(b []byte) *bytesReader {
        return &bytesReader{data: b}
}

// === Хэндлеры ===

// noopHandler — хэндлер, который ничего не делает. Используется по умолчанию.
type noopHandler struct{}

func (noopHandler) Handle(context.Context, tm.Update) error { return nil }

// handlerFunc — адаптер функции в tm.Handler.
type handlerFunc func(context.Context, tm.Update) error

func (f handlerFunc) Handle(ctx context.Context, u tm.Update) error { return f(ctx, u) }
