package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	tgbot "github.com/go-telegram/bot"

	"github.com/IvanNas-cmd/bookfinder-by/internal/bot"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/archive"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/bitrix"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/chitatel"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/officeton"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/openlibrary"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/storeutil"
	"github.com/IvanNas-cmd/bookfinder-by/internal/provider/wikisource"
	"github.com/IvanNas-cmd/bookfinder-by/internal/server"
	"github.com/IvanNas-cmd/bookfinder-by/internal/service"
	"github.com/IvanNas-cmd/bookfinder-by/internal/storage"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		logger.Error("TELEGRAM_BOT_TOKEN environment variable is required")
		os.Exit(1)
	}

	databaseURL := envOrDefault("DATABASE_URL", "postgres://bookfinder:bookfinder@localhost:5432/bookfinder?sslmode=disable")
	healthAddr := envOrDefault("HEALTH_ADDR", ":8080")
	searchTimeout := durationOrDefault("SEARCH_TIMEOUT", 12*time.Second)
	cacheTTL := durationOrDefault("CACHE_TTL", 30*time.Minute)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := storage.NewPostgres(ctx, databaseURL)
	if err != nil {
		logger.Error("failed to initialize postgresql storage", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	httpClient := storeutil.NewHTTPClient(10 * time.Second)

	finder := service.NewFinder(
		[]service.StoreProvider{
			bitrix.NewBelkniga(httpClient),
			bitrix.NewBukvaeshka(httpClient),
			officeton.NewClient(httpClient),
			chitatel.NewClient(httpClient),
		},
		[]service.DigitalProvider{
			wikisource.NewClient(httpClient),
			archive.NewClient(httpClient),
			openlibrary.NewClient(httpClient),
		},
		store,
		searchTimeout,
		cacheTTL,
		logger,
	)

	// Background worker to prune expired PostgreSQL cache rows cleanly on ctx.Done().
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				n, err := store.DeleteExpiredCache(cleanCtx)
				cancel()
				if err != nil {
					logger.Warn("cache cleanup failed", "err", err)
				} else if n > 0 {
					logger.Info("pruned expired cache entries", "deleted", n)
				}
			}
		}
	}()

	// HTTP server for /healthz, /metrics, /api/search JSON API, and local web test UI (/).
	healthSrv := &http.Server{
		Addr:              healthAddr,
		Handler:           server.NewMux(store, finder, finder),
		ReadHeaderTimeout: 3 * time.Second,
	}
	go func() {
		logger.Info("http server listening", "addr", healthAddr)
		if err := healthSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Warn("http server error", "err", err)
		}
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = healthSrv.Shutdown(shutCtx)
	}()

	handler := bot.NewHandler(finder, store, logger)

	b, err := tgbot.New(token, tgbot.WithDefaultHandler(handler.DefaultHandler))
	if err != nil {
		logger.Error("failed to create telegram bot", "err", err)
		os.Exit(1)
	}
	handler.Register(b)
	handler.RegisterCommands(ctx, b)

	logger.Info("bookfinder-by bot started", "timeout", searchTimeout, "cache_ttl", cacheTTL)
	b.Start(ctx)
	logger.Info("bookfinder-by bot stopped gracefully")
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func durationOrDefault(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}
