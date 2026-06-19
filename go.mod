// Module github.com/telemetric/telemetric — встроенный модуль мониторинга для Telegram-ботов.
//
// Ядро библиотеки имеет нулевые внешние зависимости — только стандартная библиотека Go.
// Адаптеры под go-telegram-bot-api и telego вынесены в подпакеты adapters/, поэтому
// пользователи, которым не нужен конкретный фреймворк, не тянут его зависимости.
module github.com/telemetric/telemetric

go 1.24.3

require (
	github.com/go-telegram-bot-api/telegram-bot-api/v5 v5.5.1
	github.com/mymmrac/telego v1.1.1
)

require (
	github.com/andybalholm/brotli v1.1.1 // indirect
	github.com/bytedance/sonic v1.13.2 // indirect
	github.com/bytedance/sonic/loader v0.2.4 // indirect
	github.com/cloudwego/base64x v0.1.5 // indirect
	github.com/grbit/go-json v0.11.0 // indirect
	github.com/klauspost/compress v1.18.0 // indirect
	github.com/klauspost/cpuid/v2 v2.0.9 // indirect
	github.com/twitchyliquid64/golang-asm v0.15.1 // indirect
	github.com/valyala/bytebufferpool v1.0.0 // indirect
	github.com/valyala/fasthttp v1.62.0 // indirect
	github.com/valyala/fastjson v1.6.4 // indirect
	golang.org/x/arch v0.0.0-20210923205945-b76863e36670 // indirect
)
