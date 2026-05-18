package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Rinsuind/log-alerts/internal/app"
	"github.com/Rinsuind/log-alerts/pkg"
)

func main() {
	configPath := flag.String("config", "config.toml", "the path to the configuration file")
	flag.Parse()

	boot := bootLogger()

	cfg, err := pkg.Load(*configPath)
	if err != nil {
		boot.Error("failed to load config", "path", *configPath, "error", err)
		os.Exit(1)
	}

	logger := pkg.NewLogger(cfg.Application.Logger, cfg.Application.LogLevel)
	logger.Info("configuration parsed successfully",
		"path", *configPath,
		"logLevel", cfg.Application.LogLevel,
		"logger", cfg.Application.Logger,
	)

	a, err := app.New(cfg, logger)
	if err != nil {
		logger.Error("failed to initialise application", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := a.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("run loop terminated with error", "error", err)
		os.Exit(1)
	}
	logger.Info("log-alerts stopped cleanly")
}

func bootLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
}
