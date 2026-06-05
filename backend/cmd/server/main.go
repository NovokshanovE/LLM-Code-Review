package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"review-platform/backend/internal/agent"
	"review-platform/backend/internal/config"
	"review-platform/backend/internal/httpapi"
	"review-platform/backend/internal/runner"
	"review-platform/backend/internal/storage"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("load config", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	mongoCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	store, err := storage.NewMongoStore(mongoCtx, cfg.MongoURI, cfg.MongoDatabase)
	if err != nil {
		logger.Error("init storage", "error", err)
		os.Exit(1)
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer closeCancel()
		if err := store.Close(closeCtx); err != nil {
			logger.Error("close storage", "error", err)
		}
	}()

	api := httpapi.NewServer(
		cfg,
		store,
		runner.NewDockerRunner(cfg.RunnerImage, cfg.ReviewsRoot, cfg.RunnerNetwork, cfg.RunnerCertsPath, cfg.RunnerSSHPath, cfg.RunnerGitSSLVerify),
		agent.NewOpenAICompatibleAgent(),
		logger,
	)
	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	resumeCtx, resumeCancel := context.WithTimeout(ctx, 10*time.Second)
	if err := api.ResumeActiveReviews(resumeCtx); err != nil {
		logger.Error("resume active reviews", "error", err)
	}
	resumeCancel()

	go func() {
		logger.Info("server started", "addr", cfg.Addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("serve http", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown server", "error", err)
	}
}
