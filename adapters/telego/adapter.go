// Package telego — адаптер TeleMetric под фреймворк telego.
//
// gearsdigital/telego — современный Telegram-фреймворк для Go с typed handlers
// и middleware из коробки. Адаптер транслирует абстракции TeleMetric в типы telego.
//
// Типовой сценарий использования:
//
//      bot, err := telego.NewBot(token)
//      if err != nil { log.Fatal(err) }
//
//      tm, _ := telemetric.New(telemetric.Config{
//          AdminIDs: []int64{adminID},
//      })
//      defer tm.Close()
//
//      adapter := telego.NewAdapter(bot, tm)
//
//      updates, _ := bot.UpdatesViaLongPulling(nil)
//      defer bot.StopLongPulling()
//
//      for update := range updates {
//          adapter.HandleUpdate(update)
//      }
package telego

import (
        "context"
        "fmt"
        "log"

        "github.com/mymmrac/telego"
        tu "github.com/mymmrac/telego/telegoutil"

        tm "github.com/telemetric/telemetric"
)

// Adapter — адаптер TeleMetric под фреймворк telego.
//
// Хранит ссылку на bot API и TeleMetric, реализует логику маршрутизации
// входящих апдейтов: проверка триггер-команды, валидация админа, рендеринг
// дашборда, обработка callback'ов.
type Adapter struct {
        bot *telego.Bot
        tm  *tm.TeleMetric

        // handler — бизнес-логика бота, обёрнутая middleware TeleMetric.
        handler tm.Handler

        // lastDashboardMessageID — ID последнего отправленного сообщения с
        // дашбордом в каждом чате.
        lastDashboardMessageID map[int64]int64
}

// NewAdapter создаёт адаптер. После создания нужно вызвать [Adapter.SetHandler]
// для регистрации бизнес-логики бота (необязательно).
func NewAdapter(bot *telego.Bot, t *tm.TeleMetric) *Adapter {
        a := &Adapter{
                bot:                    bot,
                tm:                     t,
                lastDashboardMessageID: make(map[int64]int64),
        }
        a.handler = a.tm.Middleware()(noopHandler{})
        return a
}

// SetHandler регистрирует бизнес-логику бота.
func (a *Adapter) SetHandler(h tm.Handler) {
        a.handler = a.tm.Middleware()(h)
}

// SetHandlerFunc — то же, что SetHandler, но принимает функцию.
func (a *Adapter) SetHandlerFunc(fn func(context.Context, tm.Update) error) {
        a.SetHandler(handlerFunc(fn))
}

// HandleUpdate обрабатывает один апдейт из telego.UpdatesViaLongPulling.
//
// Логика:
//  1. Если апдейт — callback query → handleCallback.
//  2. Если апдейт — команда /<trigger> → handleTrigger.
//  3. Иначе → проброс в handler бизнес-логики (через middleware).
func (a *Adapter) HandleUpdate(update telego.Update) {
        ctx := context.Background()

        // 1. Callback query.
        if update.CallbackQuery != nil {
                a.handleCallback(ctx, update.CallbackQuery)
                return
        }

        abstract := convertUpdate(update)

        // 2. Команда триггера.
        if update.Message != nil && update.Message.Text != "" {
                if isCommand(update.Message.Text, a.tm.Config().TriggerCommand) {
                        if a.tm.IsAdmin(abstract.FromUserID) {
                                a.handleTrigger(ctx, update.Message.Chat.ID)
                                return
                        }
                        a.sendDenied(ctx, update.Message.Chat.ID)
                        return
                }
        }

        // 3. Проброс в бизнес-логику.
        if err := a.handler.Handle(ctx, abstract); err != nil {
                log.Printf("telemetric: ошибка в хэндлере бота: %v", err)
        }
}

// isCommand проверяет, является ли text командой /<cmd>.
func isCommand(text, cmd string) bool {
        if len(text) == 0 || text[0] != '/' {
                return false
        }
        // Убираем ведущий '/' и обрезаем по первый пробел или @.
        body := text[1:]
        for i, r := range body {
                if r == ' ' || r == '@' {
                        body = body[:i]
                        break
                }
        }
        return body == cmd
}

// handleTrigger отправляет дашборд в чат.
func (a *Adapter) handleTrigger(ctx context.Context, chatID int64) {
        text := a.tm.RenderDashboard()
        kb := a.tm.DashboardKeyboard()
        keyboard := convertKeyboard(kb)

        if msgID, ok := a.lastDashboardMessageID[chatID]; ok {
                // Редактируем существующее сообщение.
                _, err := a.bot.EditMessageText(ctx, &telego.EditMessageTextParams{
                        ChatID:      telego.ChatID{ID: chatID},
                        MessageID:   int(msgID),
                        Text:        text,
                        ParseMode:   telego.ModeHTML,
                        ReplyMarkup: keyboard,
                })
                if err != nil {
                        // Если не удалось — отправляем новое.
                        a.sendNewDashboard(ctx, chatID, text, kb)
                }
                return
        }
        a.sendNewDashboard(ctx, chatID, text, kb)
}

// sendNewDashboard отправляет новое сообщение с дашбордом.
func (a *Adapter) sendNewDashboard(ctx context.Context, chatID int64, text string, kb tm.KeyboardLayout) {
        msg := &telego.SendMessageParams{
                ChatID:      telego.ChatID{ID: chatID},
                Text:        text,
                ParseMode:   telego.ModeHTML,
                ReplyMarkup: convertKeyboard(kb),
        }
        sent, err := a.bot.SendMessage(ctx, msg)
        if err != nil {
                log.Printf("telemetric: ошибка отправки дашборда: %v", err)
                return
        }
        a.lastDashboardMessageID[chatID] = int64(sent.MessageID)
}

// sendDenied отправляет сообщение об отказе в доступе.
func (a *Adapter) sendDenied(ctx context.Context, chatID int64) {
        _, _ = a.bot.SendMessage(ctx, &telego.SendMessageParams{
                ChatID: telego.ChatID{ID: chatID},
                Text:   "🚫 Доступ к панели мониторинга запрещён.",
        })
}

// handleCallback обрабатывает нажатие на inline-кнопку.
func (a *Adapter) handleCallback(ctx context.Context, cq *telego.CallbackQuery) {
        abstract := tm.CallbackQuery{
                ID:         cq.ID,
                FromUserID: cq.From.ID,
                Data:       cq.Data,
        }
        if cq.Message != nil {
                if msg, ok := cq.Message.(*telego.Message); ok {
                        abstract.MessageID = int64(msg.MessageID)
                        abstract.ChatID = msg.Chat.ID
                }
        }

        resp := a.tm.HandleCallback(abstract)

        // AnswerCallbackQuery — обязательно для каждого callback'а,
        // иначе у пользователя остаётся "часики" на кнопке.
        _ = a.bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
                CallbackQueryID: cq.ID,
                Text:            resp.AnswerText,
                ShowAlert:       resp.Alert,
        })

        if resp.Suppressed || resp.Denied {
                return
        }

        // Файл — через sendDocument.
        if resp.File != nil && abstract.ChatID != 0 {
                _, _ = a.bot.SendDocument(ctx, &telego.SendDocumentParams{
                        ChatID:   telego.ChatID{ID: abstract.ChatID},
                        Document: tu.FileFromBytes(resp.File.Content, resp.File.Name),
                        Caption:  fmt.Sprintf("🪵 Дамп горутин: %s", resp.File.Name),
                })
                return
        }

        // Текст — через editMessageText.
        if resp.Text != "" && abstract.MessageID != 0 {
                var markup *telego.InlineKeyboardMarkup
                if resp.Keyboard != nil {
                        markup = convertKeyboard(*resp.Keyboard)
                }
                _, err := a.bot.EditMessageText(ctx, &telego.EditMessageTextParams{
                        ChatID:      telego.ChatID{ID: abstract.ChatID},
                        MessageID:   int(abstract.MessageID),
                        Text:        resp.Text,
                        ParseMode:   telego.ModeHTML,
                        ReplyMarkup: markup,
                })
                if err != nil {
                        log.Printf("telemetric: ошибка редактирования сообщения: %v", err)
                }
        }
}

// === Конвертеры типов ===

// convertUpdate транслирует telego.Update в абстрактный tm.Update.
func convertUpdate(update telego.Update) tm.Update {
        out := tm.Update{Raw: update}
        out.UpdateID = int64(update.UpdateID)
        if update.Message != nil {
                out.Text = update.Message.Text
                if update.Message.From != nil {
                        out.FromUserID = update.Message.From.ID
                }
        } else if update.CallbackQuery != nil {
                out.FromUserID = update.CallbackQuery.From.ID
                out.Text = update.CallbackQuery.Data
        }
        return out
}

// convertKeyboard транслирует tm.KeyboardLayout в telego.InlineKeyboardMarkup.
//
// Возвращает указатель, потому что интерфейс ReplyMarkup в telego реализован
// через pointer receiver.
func convertKeyboard(kb tm.KeyboardLayout) *telego.InlineKeyboardMarkup {
        var rows [][]telego.InlineKeyboardButton
        for _, row := range kb.Rows {
                var buttons []telego.InlineKeyboardButton
                for _, btn := range row {
                        buttons = append(buttons, tu.InlineKeyboardButton(btn.Text).WithCallbackData(btn.Callback))
                }
                rows = append(rows, buttons)
        }
        return tu.InlineKeyboard(rows...)
}

// === Хэндлеры ===

type noopHandler struct{}

func (noopHandler) Handle(context.Context, tm.Update) error { return nil }

type handlerFunc func(context.Context, tm.Update) error

func (f handlerFunc) Handle(ctx context.Context, u tm.Update) error { return f(ctx, u) }
