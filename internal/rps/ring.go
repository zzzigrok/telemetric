// Package rps — внутренний пакет TeleMetric, реализующий расчёт
// Requests Per Second через кольцевый буфер.
//
// Использование ring buffer вместо слайса всех таймстампов даёт O(1) по памяти
// и амортизируемое O(1) по времени на каждый запрос, без аллокаций.
package rps

import (
	"sync"
	"time"
)

// WindowSize — размер кольцевого буфера: 60 ячеек = 60 секунд скользящего окна.
const WindowSize = 60

// Buffer — кольцевый буфер для расчёта RPS за последние WindowSize секунд.
//
// Каждую секунду (или иной SampleInterval) вызывается [Buffer.Advance], который
// сдвигает указатель head на следующую ячейку и обнуляет её. При каждом запросе
// вызывается [Buffer.Inc], который атомарно инкрементирует текущую ячейку.
//
// Потокобезопасность обеспечивается мьютексом RWMutex: запись в текущую ячейку
// и сдвиг head блокируют буфер на запись, чтение суммы — на чтение.
// В hot-path запроса (Inc) блокировка удерживается минимально.
type Buffer struct {
	mu   sync.RWMutex
	head int           // индекс текущей (накапливающей) секунды
	data [WindowSize]uint64
}

// New создаёт пустой кольцевый буфер.
func New() *Buffer {
	return &Buffer{}
}

// Inc атомарно инкрементирует счётчик текущей секунды.
// Вызывается на каждый входящий запрос из middleware.
func (b *Buffer) Inc() {
	b.mu.Lock()
	b.data[b.head]++
	b.mu.Unlock()
}

// Advance сдвигает окно на следующий слот: текущая ячейка становится "прошлой",
// а следующая обнуляется и начинает накапливать. Должен вызываться по тикеру
// с интервалом, равным SampleInterval.
func (b *Buffer) Advance() {
	b.mu.Lock()
	b.head = (b.head + 1) % WindowSize
	b.data[b.head] = 0
	b.mu.Unlock()
}

// Sum возвращает сумму всех ячеек буфера — общее число запросов за последние
// WindowSize секунд. Используется для расчёта RPS = Sum / WindowSize.
func (b *Buffer) Sum() uint64 {
	b.mu.RLock()
	var total uint64
	for i := 0; i < WindowSize; i++ {
		total += b.data[i]
	}
	b.mu.RUnlock()
	return total
}

// RPS возвращает текущее значение Requests Per Second как сумму запросов
// за последние WindowSize секунд, делённую на WindowSize.
func (b *Buffer) RPS() float64 {
	return float64(b.Sum()) / float64(WindowSize)
}

// Snapshot возвращает моментальный снимок буфера для отладки/визуализации.
// Возвращает копию массива и индекс head, чтобы вызывающий код мог построить
// временную диаграмму без удержания блокировки.
func (b *Buffer) Snapshot() ([WindowSize]uint64, int) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var out [WindowSize]uint64
	out = b.data
	return out, b.head
}

// Reset обнуляет все ячейки буфера. Используется в тестах.
func (b *Buffer) Reset() {
	b.mu.Lock()
	for i := range b.data {
		b.data[i] = 0
	}
	b.head = 0
	b.mu.Unlock()
}

// форматирование времени для дампов (вспомогательный метод).
var _ = time.Now // гарантируем импорт time для будущих расширений
