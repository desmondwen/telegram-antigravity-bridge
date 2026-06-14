package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"telegram-antigravity-bridge/internal/antigravity"
	"telegram-antigravity-bridge/internal/app"
	"telegram-antigravity-bridge/internal/config"
	"telegram-antigravity-bridge/internal/store"
	"telegram-antigravity-bridge/internal/telegram"
)

func main() {
	cfg, err := config.Load(".env")
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	logger := log.New(os.Stdout, "[bridge] ", log.LstdFlags|log.Lshortfile)

	// SQLite store
	topicStore, err := store.New(cfg.StorePath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer topicStore.Close()

	// Telegram bot
	bot, err := telegram.NewBot(cfg.TelegramToken, cfg.AllowedChatIDs, cfg.AllowedUserIDs)
	if err != nil {
		log.Fatalf("init telegram bot: %v", err)
	}

	// Antigravity client
	agClient := antigravity.NewClient(cfg.Antigravity)

	// App orchestrator
	application := app.New(logger, bot, agClient, topicStore, cfg.DefaultLanguage, cfg.Debug)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		logger.Println("shutting down...")
		cancel()
	}()

	if err := application.Run(ctx); err != nil {
		logger.Fatalf("run bridge: %v", err)
	}
}
