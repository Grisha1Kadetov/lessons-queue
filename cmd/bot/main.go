package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"queue/internal/bot"
	"queue/internal/config"
	"queue/internal/queue"
	"queue/internal/store"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func main() {
	cfgPath := "config.yaml"
	if v := os.Getenv("CONFIG"); v != "" {
		cfgPath = v
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatalf("config load: %v", err)
	}

	botToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	if botToken == "" {
		botToken = cfg.BotToken
	}
	if botToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN not set")
	}

	api, err := tgbotapi.NewBotAPI(botToken)
	if err != nil {
		log.Fatalf("init bot: %v", err)
	}
	api.Debug = false
	log.Printf("Authorized on account %s", api.Self.UserName)

	st := store.NewInMemoryStore(cfg)
	dispatcher := queue.NewDispatcher(cfg, st, api)
	go dispatcher.Run()

	// Автозапуск по cron, если задан
	if cfg.Lesson.ScheduleCron != "" {
		go dispatcher.StartCron()
	}

	// Telegram updates
	upd := tgbotapi.NewUpdate(0)
	upd.Timeout = 30
	updates := api.GetUpdatesChan(upd)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	handlers := bot.NewHandlers(cfg, st, dispatcher, api)

	for {
		select {
		case <-ctx.Done():
			fmt.Println("\nShutting down...")
			dispatcher.Stop()
			return
		case u := <-updates:
			if err := handlers.HandleUpdate(u); err != nil {
				log.Printf("handle update: %v", err)
			}
		}
	}
}