package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"time"

	"github.com/Rinsuind/log-alerts/internal/clients"
	"github.com/Rinsuind/log-alerts/internal/logs"
	"github.com/Rinsuind/log-alerts/internal/store"
	"github.com/Rinsuind/log-alerts/pkg"
)

// ? It will be env variables in the future, but for now it's easier to manage them as flags. --- IGNORE ---
const (
	defaultStatePath = "/var/lib/log-alerts/data/time_position.json"
	// proxyURL         = ""
)

var (
	httpFailedAttempts      = 2
	httpFailedDelay         = 5 * time.Second
	defaultLookBackDuration = 5 * time.Minute
	maxLookBackDuration     = 1 * time.Hour
)

func bootLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func main() {
	configPath := flag.String("config", "config.toml", "the path to the configuration file")
	flag.Parse()

	boot := bootLogger()

	cnf, err := pkg.Load(*configPath)
	if err != nil {
		boot.Error("failed to load config", "path", *configPath, "error", err)
		os.Exit(1)
	}

	logger := pkg.NewLogger(cnf.Application.Logger, cnf.Application.LogLevel)
	logger.Info("configuration parsed successfully",
		"path", *configPath,
		"logLevel", cnf.Application.LogLevel,
		"logger", cnf.Application.Logger,
	)

	fatal := func(msg string, args ...any) {
		logger.Error(msg, args...)
		os.Exit(1)
	}
	// TODO create better validation and error reporting for missing/invalid config values. For now just check the critical ones and fail noisily if they're not set.
	if cnf.Application.VictoriaLogsURL == "" || cnf.Application.VictoriaLogsQuery == "" || cnf.Receivers.GoogleChatWebHookUrl == "" {
		fatal("missing required configuration",
			"required", "victoriaLogsURL, victoriaLogsQuery, googleChatWebHookUrl")
	}

	httpClient, err := clients.NewClient(clients.ClientOptions{
		Timeout: 30 * time.Second,
	})
	if err != nil {
		fatal("failed to create http client", "error", err)
	}

	notifier := clients.NewNotifier(
		httpClient,
		logger.With("component", "notifier"),
		cnf.Receivers.GoogleChatWebHookUrl,
		pkg.RetryOptions{MaxAttempts: httpFailedAttempts, Delay: httpFailedDelay},
	)

	stateStore := store.NewJsonFileStore(
		defaultStatePath,
		logger.With("component", "state_store"),
		defaultLookBackDuration,
		maxLookBackDuration,
	)
	logger.Info("state store initialised", "path", defaultStatePath)

	vlc := clients.NewVictoriaLogsClient(
		httpClient,
		logger.With("component", "victoria_logs"),
		cnf.Application.VictoriaLogsURL,
		cnf.Application.VictoriaLogsQuery,
		stateStore,
		pkg.RetryOptions{MaxAttempts: httpFailedAttempts, Delay: httpFailedDelay},
	)

	ctx := context.Background()

	queryStart := time.Now()
	entries, err := vlc.QueryLogs(ctx)
	if err != nil {
		fatal("failed to query logs", "error", err)
	}
	logger.Info("logs queried successfully",
		"count", len(entries),
		"duration_ms", time.Since(queryStart).Milliseconds(),
	)
	if len(entries) == 0 {
		logger.Info("no new logs to process, exiting")
		return
	}

	formatter := logs.NewLogs(
		entries,
		logger.With("component", "formatter"),
		cnf.Application.LogLength,
		cnf.Application.MaxGoogleChatBoxes,
		cnf.Application.GrafanaLogsDashboardURL,
	)
	messages := formatter.Format()
	logger.Info("formatted log messages", "count", len(messages))

	sendStart := time.Now()
	for i, msg := range messages {
		if err := notifier.Send(ctx, msg); err != nil {
			fatal("failed to send notification",
				"error", err,
				"index", i,
				"total", len(messages),
			)
		}
	}
	logger.Info("notifications sent successfully",
		"count", len(messages),
		"duration_ms", time.Since(sendStart).Milliseconds(),
	)
}
