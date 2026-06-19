package telemetric

import (
	"bytes"
	"fmt"
	"runtime/pprof"
	"time"
)

// GoroutineDumper — генератор дампов стеков горутин через pprof.
//
// Использует низкоуровневый системный метод профилирования:
//
//	pprof.Lookup("goroutine").WriteTo(buf, 2)
//
// Флаг 2 активирует полную трассировку стека со всеми аргументами функций.
//
// ⚠️ Операция ресурсоемкая на высоконагруженных проектах (где > 10,000 горутин).
// Защита от повторного вызова реализована через MetricsStorage.TryStartDump:
// если предыдущий дамп ещё выполняется, возвращается nil без ошибки.
type GoroutineDumper struct {
	storage *MetricsStorage
}

// NewGoroutineDumper создаёт генератор дампов.
func NewGoroutineDumper(storage *MetricsStorage) *GoroutineDumper {
	return &GoroutineDumper{storage: storage}
}

// Dump генерирует дамп горутин и возвращает его как FileAttachment.
//
// Алгоритм:
//  1. Проверка флага занятости через TryStartDump. Если занято — return nil, nil.
//  2. Создание временного буфера в памяти.
//  3. pprof.Lookup("goroutine").WriteTo(buf, 2).
//  4. Упаковка в FileAttachment с именем goroutines_dump_YYYYMMDD_HHMMSS.txt.
//  5. Освобождение флага через EndDump.
//
// Имя файла генерируется по текущему времени в формате YYYYMMDD_HHMMSS,
// что позволяет сортировать дампы хронологически в чате Telegram.
func (d *GoroutineDumper) Dump() (*FileAttachment, error) {
	// 1. Защита от повторного вызова.
	if !d.storage.TryStartDump() {
		return nil, nil
	}
	defer d.storage.EndDump()

	// 2. Временный буфер в памяти.
	buf := new(bytes.Buffer)

	// 3. Низкоуровневый системный метод профилирования.
	// pprof.Lookup возвращает *Profile для горутин; WriteTo с debug=2
	// выводит полные стеки всех горутин с аргументами функций.
	profile := pprof.Lookup("goroutine")
	if profile == nil {
		return nil, fmt.Errorf("telemetric: профиль goroutine недоступен")
	}
	if err := profile.WriteTo(buf, 2); err != nil {
		return nil, fmt.Errorf("telemetric: ошибка записи дампа: %w", err)
	}

	// 4. Формирование имени файла: goroutines_dump_YYYYMMDD_HHMMSS.txt
	now := time.Now()
	name := fmt.Sprintf("goroutines_dump_%s.txt", now.Format("20060102_150405"))

	return &FileAttachment{
		Name:    name,
		Content: buf.Bytes(),
	}, nil
}
