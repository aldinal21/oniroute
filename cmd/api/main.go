package main

import (
	"context"
	"fmt"
	"log/slog"
	"oniroute/internal/config"
	"oniroute/internal/handlers"
	"oniroute/internal/repository/openrouter"
	"oniroute/internal/service"
	"oniroute/pkg/logger"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "oniroute/docs"
)

// @title OniRoute Gateway API
// @version 1.0
// @description AI Proxy Gateway with dynamic model filtering and OpenAI compatibility.
// @host localhost:10000
// @BasePath /
func main() {
	logger.Init()
	cfg := config.LoadConfig()

	// Validasi Budget & Kirim Notifikasi Telegram
	if cfg.PricePer1M >= 1.0 {
		warningMsg := fmt.Sprintf("⚠️ *OniRoute Warning*\nBatas harga model murah (MAX_PRICE_PER_1M) disetel ke $%v. Ini berpotensi menghabiskan saldo Anda lebih cepat.", cfg.PricePer1M)
		cfg.SendTelegramWarning(warningMsg)
	}

	// 1. Setup Layered Components (Dependency Injection)
	repo := openrouter.NewRepository(cfg)
	svc := service.NewModelService(repo, cfg)
	proxyHandler := handlers.NewProxyHandler(cfg, svc)

	// 2. Initialize and Start Server
	srv := NewServer(cfg, svc, proxyHandler)

	go func() {
		if err := srv.Start(); err != nil {
			slog.Error("Server error", "error", err)
		}
	}()

	// 5. Wait for Interrupt Signal (Graceful Shutdown)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	slog.Info("Interrupt signal received. Initiating graceful shutdown...")

	// Shutdown Echo Server with timeout
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("Server forced to shutdown", "error", err)
	}

	slog.Info("Server stopped cleanly. Goodbye! 👹")
}
