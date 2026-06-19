package telemetric

import (
        "errors"
        "time"
)

// Config — строго типизированная структура параметров инициализации библиотеки.
//
// Все поля имеют разумные значения по умолчанию, задаваемые в [New], поэтому
// нулевая конфигурация не валидна только из-за отсутствия AdminIDs — для работы
// панели мониторинга необходим хотя бы один администратор.
type Config struct {
        // AdminIDs — список Telegram User ID, имеющих доступ к панели мониторинга.
        // Сообщения от пользователей, не входящих в этот список, игнорируются
        // слоем валидации View Layer.
        AdminIDs []int64

        // SampleInterval — интервал обновления скользящего окна RPS.
        // Каждые SampleInterval секунд текущая ячейка кольцевого буфера
        // сбрасывается атомарно, а указатель сдвигается на следующую.
        // По умолчанию — 1 секунда.
        SampleInterval time.Duration

        // TriggerCommand — кастомная команда вызова панели мониторинга.
        // По умолчанию "telemetric" (вызывается как /telemetric в чате).
        TriggerCommand string

        // CatchPanics — флаг включения автоматического восстановления после паник
        // внутри middleware. Если true, перехваченная паника инкрементирует
        // счётчик TotalPanics и логируется, не роняя процесс бота.
        // По умолчанию — false (паника пробрасывается наверх).
        CatchPanics bool
}

// Значения по умолчанию для конфигурации.
const (
        defaultTriggerCommand = "telemetric"
        defaultSampleInterval = time.Second
)

// withDefaults заполняет значения по умолчанию для пустых полей конфигурации.
// Метод не мутирует исходную структуру, а возвращает новую.
func (c Config) withDefaults() Config {
        out := c
        if out.TriggerCommand == "" {
                out.TriggerCommand = defaultTriggerCommand
        }
        if out.SampleInterval == 0 {
                out.SampleInterval = defaultSampleInterval
        }
        return out
}

// validate проверяет корректность конфигурации.
// Возвращает ошибку, если конфигурация не может быть использована.
func (c Config) validate() error {
        if len(c.AdminIDs) == 0 {
                return errors.New("telemetric: Config.AdminIDs не может быть пустым — нужен хотя бы один администратор")
        }
        if c.SampleInterval < time.Millisecond {
                return errors.New("telemetric: Config.SampleInterval должен быть не менее 1 мс")
        }
        if c.TriggerCommand == "" {
                return errors.New("telemetric: Config.TriggerCommand не может быть пустым")
        }
        return nil
}
