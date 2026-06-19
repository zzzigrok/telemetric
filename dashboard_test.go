package telemetric

import (
	"strings"
	"testing"
	"time"

	"github.com/telemetric/telemetric/internal/debounce"
)

// === Тесты рендеринга дашборда ===

func TestDashboardRender_ContainsAllSections(t *testing.T) {
	t.Parallel()
	r := NewDashboardRenderer("telemetric")

	snap := MetricsSnapshot{
		TotalUpdates:    12345,
		TotalErrors:     5,
		TotalPanics:     0,
		AvgLatency:      10 * time.Millisecond,
		UptimeStart:     time.Now().Add(-3 * time.Hour),
		LastGCPauseNano: uint64(2 * time.Millisecond),
		Goroutines:      50,
		HeapBytes:       10 << 20,
		TotalBytes:      50 << 20,
	}
	for i := range snap.RPSBuffer {
		snap.RPSBuffer[i] = 5
	}

	text := r.Render(snap)

	// Проверяем наличие всех ключевых секций дашборда.
	required := []string{
		"📊",
		"TeleMetric",
		"⏱",
		"Аптайм",
		"🌐",
		"Трафик",
		"RPS",
		"Всего апдейтов",
		"Ошибок",
		"Паник",
		"⚡",
		"Производительность",
		"Ср. задержка",
		"🔧",
		"Рантайм Go",
		"Горутины",
		"Куча",
		"Всего RAM",
		"Пауза GC",
		"Команда вызова",
		"/telemetric",
	}

	for _, substr := range required {
		if !strings.Contains(text, substr) {
			t.Errorf("дашборд не содержит обязательный элемент %q\n--- полный текст ---\n%s", substr, text)
		}
	}
}

func TestDashboardRender_StatusEmojis(t *testing.T) {
	t.Parallel()
	r := NewDashboardRenderer("test")

	tests := []struct {
		name      string
		snapshot  MetricsSnapshot
		wantEmoji string
		wantText  string
	}{
		{
			name:      "OK — нет ошибок, мало горутин",
			snapshot:  MetricsSnapshot{Goroutines: 50, HeapBytes: 10 << 20},
			wantEmoji: "🟢",
			wantText:  "OK",
		},
		{
			name:      "Warning — есть ошибки",
			snapshot:  MetricsSnapshot{TotalErrors: 5, Goroutines: 50, HeapBytes: 10 << 20},
			wantEmoji: "🟡",
			wantText:  "Warning",
		},
		{
			name:      "Warning — много горутин (>1000)",
			snapshot:  MetricsSnapshot{Goroutines: 1500, HeapBytes: 10 << 20},
			wantEmoji: "🟡",
			wantText:  "Warning",
		},
		{
			name:      "Critical — есть паники",
			snapshot:  MetricsSnapshot{TotalPanics: 1, Goroutines: 10, HeapBytes: 10 << 20},
			wantEmoji: "🔴",
			wantText:  "Critical",
		},
		{
			name:      "Critical — горутин >10000",
			snapshot:  MetricsSnapshot{Goroutines: 15000, HeapBytes: 10 << 20},
			wantEmoji: "🔴",
			wantText:  "Critical",
		},
		{
			name:      "Critical — куча >1GB",
			snapshot:  MetricsSnapshot{Goroutines: 10, HeapBytes: 2 << 30},
			wantEmoji: "🔴",
			wantText:  "Critical",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := r.Render(tt.snapshot)
			if !strings.Contains(text, tt.wantEmoji) {
				t.Errorf("ожидали эмодзи %s в статусе, текст: %s", tt.wantEmoji, text)
			}
			if !strings.Contains(text, tt.wantText) {
				t.Errorf("ожидали текст %q в статусе, текст: %s", tt.wantText, text)
			}
		})
	}
}

func TestDashboardRender_KeyboardHasAllButtons(t *testing.T) {
	t.Parallel()
	r := NewDashboardRenderer("test")
	kb := r.Keyboard()

	// Собираем все callback data для проверки.
	callbacks := make(map[string]string) // callback -> text
	for _, row := range kb.Rows {
		for _, btn := range row {
			callbacks[btn.Callback] = btn.Text
		}
	}

	required := map[string]string{
		CallbackRefresh:        "🔄 Обновить",
		CallbackDumpGoroutines: "🪵 Дамп горутин",
		CallbackRPSCurve:       "📈 RPS за 60 сек",
		CallbackHelp:           "ℹ️ Помощь",
	}

	for cb, wantText := range required {
		gotText, ok := callbacks[cb]
		if !ok {
			t.Errorf("клавиатура не содержит callback %q", cb)
			continue
		}
		if gotText != wantText {
			t.Errorf("для callback %q ожидали текст %q, получили %q", cb, wantText, gotText)
		}
	}
}

// === Тесты валидации AdminIDs ===

func TestCallbackHandler_IsAdmin(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	render := NewDashboardRenderer("test")
	df := debounce.New(800 * time.Millisecond)

	ch := NewCallbackHandler(storage, render, df, []int64{100, 200, 300}, "test")

	if !ch.IsAdmin(100) {
		t.Error("ожидали, что 100 — админ")
	}
	if !ch.IsAdmin(200) {
		t.Error("ожидали, что 200 — админ")
	}
	if !ch.IsAdmin(300) {
		t.Error("ожидали, что 300 — админ")
	}
	if ch.IsAdmin(999) {
		t.Error("ожидали, что 999 — не админ")
	}
	if ch.IsAdmin(0) {
		t.Error("ожидали, что 0 — не админ")
	}
}

func TestCallbackHandler_DeniesNonAdmin(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	render := NewDashboardRenderer("test")
	df := debounce.New(800 * time.Millisecond)

	ch := NewCallbackHandler(storage, render, df, []int64{100}, "test")

	resp := ch.Handle(CallbackQuery{
		ID:         "cb1",
		FromUserID: 999, // не админ
		Data:       CallbackRefresh,
		MessageID:  1,
		ChatID:     1,
	})

	if !resp.Denied {
		t.Error("ожидали Denied=true для не-админа")
	}
	if !resp.Alert {
		t.Error("ожидали Alert=true для отказа в доступе")
	}
	if resp.AnswerText == "" {
		t.Error("ожидали непустой AnswerText для отказа")
	}
}

func TestCallbackHandler_AllowsAdmin(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	render := NewDashboardRenderer("test")
	df := debounce.New(0) // без задержки для теста

	ch := NewCallbackHandler(storage, render, df, []int64{100}, "test")

	resp := ch.Handle(CallbackQuery{
		ID:         "cb1",
		FromUserID: 100, // админ
		Data:       CallbackRefresh,
		MessageID:  1,
		ChatID:     1,
	})

	if resp.Denied {
		t.Error("ожидали Denied=false для админа")
	}
	if resp.Suppressed {
		t.Error("ожидали Suppressed=false для первого вызова (debounce=0)")
	}
	if resp.Text == "" {
		t.Error("ожидали непустой Text для refresh")
	}
	if resp.Keyboard == nil {
		t.Error("ожидали непустой Keyboard для refresh")
	}
}

// === Тесты debounce-фильтра ===

func TestDebounce_FirstCallAlwaysAllowed(t *testing.T) {
	t.Parallel()
	f := debounce.New(100 * time.Millisecond)

	if !f.Allow() {
		t.Error("первый Allow должен вернуть true")
	}
}

func TestDebounce_SecondCallWithinWindowBlocked(t *testing.T) {
	t.Parallel()
	f := debounce.New(100 * time.Millisecond)

	if !f.Allow() {
		t.Fatal("первый Allow должен вернуть true")
	}
	if f.Allow() {
		t.Error("второй Allow в течение окна должен вернуть false")
	}
}

func TestDebounce_AllowsAfterWindowExpires(t *testing.T) {
	t.Parallel()
	f := debounce.New(20 * time.Millisecond)

	if !f.Allow() {
		t.Fatal("первый Allow должен вернуть true")
	}
	time.Sleep(30 * time.Millisecond) // ждём больше окна
	if !f.Allow() {
		t.Error("Allow после истечения окна должен вернуть true")
	}
}

func TestDebounce_ResetMakesNextCallAllowed(t *testing.T) {
	t.Parallel()
	f := debounce.New(100 * time.Millisecond)

	if !f.Allow() {
		t.Fatal("первый Allow должен вернуть true")
	}
	if f.Allow() {
		t.Error("второй Allow должен быть заблокирован")
	}
	f.Reset()
	if !f.Allow() {
		t.Error("после Reset Allow должен вернуть true")
	}
}

// === Тесты HandleCallback для разных действий ===

func TestCallbackHandler_RefreshSuppressedByDebounce(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	render := NewDashboardRenderer("test")
	df := debounce.New(100 * time.Millisecond) // короткое окно для теста

	ch := NewCallbackHandler(storage, render, df, []int64{100}, "test")

	// Первый вызов — проходит.
	resp1 := ch.Handle(CallbackQuery{FromUserID: 100, Data: CallbackRefresh})
	if resp1.Suppressed {
		t.Error("первый refresh не должен быть подавлен")
	}

	// Второй вызов сразу — подавлен.
	resp2 := ch.Handle(CallbackQuery{FromUserID: 100, Data: CallbackRefresh})
	if !resp2.Suppressed {
		t.Error("второй refresh сразу после первого должен быть подавлен")
	}

	// Ждём истечения окна.
	time.Sleep(120 * time.Millisecond)

	// Третий вызов — проходит.
	resp3 := ch.Handle(CallbackQuery{FromUserID: 100, Data: CallbackRefresh})
	if resp3.Suppressed {
		t.Error("refresh после истечения окна не должен быть подавлен")
	}
}

func TestCallbackHandler_HelpAction(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	render := NewDashboardRenderer("test")
	df := debounce.New(0)
	ch := NewCallbackHandler(storage, render, df, []int64{100}, "test")

	resp := ch.Handle(CallbackQuery{
		FromUserID: 100,
		Data:       CallbackHelp,
	})

	if resp.Text == "" {
		t.Error("Help должен возвращать непустой текст")
	}
	if !strings.Contains(resp.Text, "справка") && !strings.Contains(resp.Text, "Справка") {
		t.Errorf("Help должен содержать слово 'справка': %s", resp.Text)
	}
	if !strings.Contains(resp.Text, "/test") {
		t.Errorf("Help должен содержать триггер-команду: %s", resp.Text)
	}
}

func TestCallbackHandler_RPSCurveAction(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	render := NewDashboardRenderer("test")
	df := debounce.New(0)
	ch := NewCallbackHandler(storage, render, df, []int64{100}, "test")

	// Подготавливаем снимок с данными RPS.
	storage.UpdateRuntimeSnapshot(10, 1<<20, 2<<20, 0, 0, 0, [60]uint64{1, 2, 3, 4, 5})

	resp := ch.Handle(CallbackQuery{
		FromUserID: 100,
		Data:       CallbackRPSCurve,
	})

	if resp.Text == "" {
		t.Error("RPS Curve должен возвращать непустой текст")
	}
	if !strings.Contains(resp.Text, "RPS") {
		t.Errorf("RPS Curve должен содержать 'RPS': %s", resp.Text)
	}
}

func TestCallbackHandler_UnknownAction(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	render := NewDashboardRenderer("test")
	df := debounce.New(0)
	ch := NewCallbackHandler(storage, render, df, []int64{100}, "test")

	resp := ch.Handle(CallbackQuery{
		FromUserID: 100,
		Data:       "tm:unknown",
	})

	if resp.AnswerText == "" {
		t.Error("Unknown callback должен возвращать непустой AnswerText")
	}
}

// === Тесты форматирования ===

func TestFormatBytes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input uint64
		want  string
	}{
		{0, "0 Б"},
		{500, "500 Б"},
		{1024, "1.00 КБ"},
		{1536, "1.50 КБ"},
		{1 << 20, "1.00 МБ"},
		{1<<30 + 1<<29, "1.50 ГБ"},
	}

	for _, tt := range tests {
		got := formatBytes(tt.input)
		if got != tt.want {
			t.Errorf("formatBytes(%d) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestFormatLatency(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input time.Duration
		want  string
	}{
		{0, "—"},
		{500 * time.Nanosecond, "500 нс"},
		{5 * time.Microsecond, "5.00 мкс"},
		{5 * time.Millisecond, "5.00 мс"},
		{2 * time.Second, "2s"},
	}

	for _, tt := range tests {
		got := formatLatency(tt.input)
		if got != tt.want {
			t.Errorf("formatLatency(%v) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input time.Duration
		want  string
	}{
		{30 * time.Second, "30с"},
		{5 * time.Minute, "5м 0с"},
		{2 * time.Hour, "2ч 0м 0с"},
		{25 * time.Hour, "1д 1ч 0м 0с"},
	}

	for _, tt := range tests {
		got := formatDuration(tt.input)
		if got != tt.want {
			t.Errorf("formatDuration(%v) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

// === Тест генерации дампа горутин ===

func TestGoroutineDumper_Dump(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	dumper := NewGoroutineDumper(storage)

	file, err := dumper.Dump()
	if err != nil {
		t.Fatalf("Dump вернул ошибку: %v", err)
	}
	if file == nil {
		t.Fatal("Dump вернул nil file")
	}

	// Имя файла должно соответствовать шаблону.
	if !strings.HasPrefix(file.Name, "goroutines_dump_") {
		t.Errorf("имя файла должно начинаться с 'goroutines_dump_': %s", file.Name)
	}
	if !strings.HasSuffix(file.Name, ".txt") {
		t.Errorf("имя файла должно заканчиваться на '.txt': %s", file.Name)
	}

	// Содержимое должно быть непустым (всегда есть хотя бы главная горутина).
	if len(file.Content) == 0 {
		t.Error("дамп горутин пуст")
	}

	// В дампе должна быть хотя бы одна горутина.
	if !strings.Contains(string(file.Content), "goroutine") {
		t.Error("дамп должен содержать слово 'goroutine'")
	}
}

func TestGoroutineDumper_ReentrantBlocked(t *testing.T) {
	t.Parallel()

	storage := NewMetricsStorage(time.Now())
	dumper := NewGoroutineDumper(storage)

	// Ручками ставим флаг занятости — имитируем идущий дамп.
	if !storage.TryStartDump() {
		t.Fatal("TryStartDump должен быть успешным")
	}
	defer storage.EndDump()

	// Теперь Dump должен вернуть nil, nil.
	file, err := dumper.Dump()
	if err != nil {
		t.Errorf("не ожидали ошибку: %v", err)
	}
	if file != nil {
		t.Error("ожидали nil при занятом флаге дампа")
	}
}
