package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Rinsuind/log-alerts/internal/clients"
	"github.com/Rinsuind/log-alerts/internal/logs"
	"github.com/Rinsuind/log-alerts/internal/store"
	"github.com/Rinsuind/log-alerts/pkg"
)

const (
	defaultStatePath        = "/var/lib/log-alerts/data/time_position.json"
	defaultLookBackDuration = 5 * time.Minute
	maxLookBackDuration     = 1 * time.Hour
	defaultInterval         = 5 * time.Minute
	defaultIngestionDelay   = 30 * time.Second
	httpTimeout             = 30 * time.Second
	httpFailedAttempts      = 3
	httpFailedDelay         = 5 * time.Second
	maxHttpCallsPerCycle    = 16
)

var httpCallBudget = httpTimeout*time.Duration(httpFailedAttempts) +
	httpFailedDelay*time.Duration(httpFailedAttempts-1)
var cycleTimeout = httpCallBudget * time.Duration(maxHttpCallsPerCycle)

type App struct {
	logger   *slog.Logger
	cfg      *pkg.Config
	interval time.Duration
	vlc      *clients.VictoriaLogsClient
	notifier *clients.Notifier
}

func New(cfg *pkg.Config, logger *slog.Logger) (*App, error) {
	if cfg.Application.VictoriaLogsURL == "" ||
		cfg.Application.VictoriaLogsQuery == "" ||
		cfg.Receivers.GoogleChatWebHookUrl == "" {
		return nil, errors.New("missing required config: victoriaLogsURL, victoriaLogsQuery, googleChatWebHookUrl")
	}

	interval, err := parseInterval(cfg.Application.Interval)
	if err != nil {
		return nil, fmt.Errorf("invalid interval: %w", err)
	}

	ingestionDelay, err := parseIngestionDelay(cfg.Application.IngestionDelay)
	if err != nil {
		return nil, fmt.Errorf("invalid ingestionDelay: %w", err)
	}

	httpClient, err := clients.NewClient(clients.ClientOptions{Timeout: httpTimeout})
	if err != nil {
		return nil, fmt.Errorf("create http client: %w", err)
	}

	retry := pkg.RetryOptions{MaxAttempts: httpFailedAttempts, Delay: httpFailedDelay}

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
		cfg.Application.VictoriaLogsURL,
		cfg.Application.VictoriaLogsQuery,
		stateStore,
		retry,
		ingestionDelay,
	)

	notifier := clients.NewNotifier(
		httpClient,
		logger.With("component", "notifier"),
		cfg.Receivers.GoogleChatWebHookUrl,
		retry,
	)

	return &App{
		logger:   logger,
		cfg:      cfg,
		interval: interval,
		vlc:      vlc,
		notifier: notifier,
	}, nil
}

func (a *App) Run(ctx context.Context) error {
	a.logger.Info("starting run loop", "interval", a.interval)

	a.runCycle(ctx)

	ticker := time.NewTicker(a.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			a.logger.Info("shutdown requested, exiting run loop")
			return ctx.Err()
		case <-ticker.C:
			a.runCycle(ctx)
		}
	}
}

func (a *App) runCycle(ctx context.Context) {
	cycleCtx, cancel := context.WithTimeout(ctx, cycleTimeout)
	defer cancel()

	start := time.Now()
	err := a.cycle(cycleCtx)
	dur := time.Since(start)

	switch {
	case err == nil:
	case errors.Is(err, context.Canceled) && ctx.Err() != nil:
	case errors.Is(err, context.DeadlineExceeded) && cycleCtx.Err() != nil && ctx.Err() == nil:
		a.logger.Error("cycle exceeded safety timeout", "timeout", cycleTimeout, "error", err)
	default:
		a.logger.Error("cycle failed", "error", err)
	}

	if dur > a.interval && ctx.Err() == nil {
		a.logger.Warn("cycle exceeded poll interval; next tick may fire immediately",
			"duration", dur, "interval", a.interval)
	}
}

func (a *App) cycle(ctx context.Context) error {
	queryStart := time.Now()
	entries, end, err := a.vlc.QueryLogs(ctx)
	if err != nil {
		return fmt.Errorf("query logs: %w", err)
	}
	a.logger.Info("logs queried successfully",
		"count", len(entries),
		"duration_ms", time.Since(queryStart).Milliseconds(),
	)

	if len(entries) > 0 {
		formatter := logs.NewLogs(
			entries,
			a.logger.With("component", "formatter"),
			a.cfg.Application.LogLength,
			a.cfg.Application.MaxGoogleChatBoxes,
			a.cfg.Application.GrafanaLogsDashboardURL,
		)
		messages := formatter.Format()
		a.logger.Info("formatted log messages", "count", len(messages))

		sendStart := time.Now()
		for i, msg := range messages {
			if err := a.notifier.Send(ctx, msg); err != nil {
				return fmt.Errorf("send notification %d/%d: %w", i+1, len(messages), err)
			}
		}
		a.logger.Info("notifications sent successfully",
			"count", len(messages),
			"duration_ms", time.Since(sendStart).Milliseconds(),
		)
	} else {
		a.logger.Info("no new logs to process")
	}

	if err := a.vlc.Commit(end); err != nil {
		return fmt.Errorf("commit state: %w", err)
	}
	return nil
}

func parseIngestionDelay(raw string) (time.Duration, error) {
	if raw == "" {
		return defaultIngestionDelay, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, fmt.Errorf("ingestionDelay must not be negative, got %s", d)
	}
	return d, nil
}

func parseInterval(raw string) (time.Duration, error) {
	if raw == "" {
		return defaultInterval, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("interval must be positive, got %s", d)
	}
	return d, nil
}
