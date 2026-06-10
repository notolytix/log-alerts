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
	httpTimeout             = 30 * time.Second
	httpFailedAttempts      = 3
	httpFailedDelay         = 5 * time.Second
	maxHttpCallsPerCycle    = 16
	// One call of the per-cycle HTTP budget is the VictoriaLogs query; the
	// rest bounds how many webhook posts a single cycle may make.
	maxSendsPerCycle       = maxHttpCallsPerCycle - 1
	defaultMaxQueryResults = 10000
)

var httpCallBudget = httpTimeout*time.Duration(httpFailedAttempts) +
	httpFailedDelay*time.Duration(httpFailedAttempts-1)
var cycleTimeout = httpCallBudget * time.Duration(maxHttpCallsPerCycle)

type App struct {
	logger   *slog.Logger
	cfg      *pkg.Config
	interval time.Duration
	maxBoxes int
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

	maxQueryResults := cfg.Application.MaxQueryResults
	if maxQueryResults < 0 {
		return nil, fmt.Errorf("maxQueryResults must not be negative, got %d", maxQueryResults)
	}
	if maxQueryResults == 0 {
		maxQueryResults = defaultMaxQueryResults
	}

	// maxGoogleChatBoxes = 0 used to mean "unlimited", but the number of
	// sends must stay within the cycle's HTTP budget or the cycle blows its
	// deadline mid-send and the whole batch is retried next tick.
	maxBoxes := cfg.Application.MaxGoogleChatBoxes
	if maxBoxes <= 0 || maxBoxes > maxSendsPerCycle {
		if maxBoxes > maxSendsPerCycle {
			logger.Warn("maxGoogleChatBoxes exceeds the per-cycle send budget; clamping",
				"configured", maxBoxes, "max", maxSendsPerCycle)
		}
		maxBoxes = maxSendsPerCycle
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
		maxQueryResults,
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
		maxBoxes: maxBoxes,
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
			a.maxBoxes,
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
