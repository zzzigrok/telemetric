// Package telemetric — встраиваемый модуль мониторинга для Telegram-ботов.
//
// TeleMetric проектируется как событийно-управляемая библиотека (drop-in) с нулевыми
// внешними зависимостями. Она функционирует внутри адресного пространства бота,
// разделяя с ним процессорное время и память, но изолируя свои вычисления в фоновых горутинах.
//
// Базовый сценарий использования:
//
//	tm, err := telemetric.New(telemetric.Config{
//	    AdminIDs:       []int64{123456789},
//	    SampleInterval: time.Second,
//	    TriggerCommand: "telemetric",
//	    CatchPanics:    true,
//	})
//	if err != nil {
//	    log.Fatal(err)
//	}
//	defer tm.Close()
//
//	// Оборачиваем обработчик бота универсальным middleware.
//	handler = tm.Middleware(handler)
package telemetric
