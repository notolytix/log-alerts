package pkg

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

type RetryOptions struct {
	MaxAttempts int
	Delay       time.Duration
}

func Retry(ctx context.Context, logger *slog.Logger, operation string, opts RetryOptions, fn func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 2
	}
	if opts.Delay <= 0 {
		opts.Delay = 5 * time.Second
	}
	for attempt := 1; ; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		if attempt >= opts.MaxAttempts {
			return fmt.Errorf("%s failed after %d attempts: %w", operation, attempt, err)
		}
		logger.Warn("operation failed, retrying",
			"operation", operation,
			"attempt", attempt,
			"error", err,
			"retry_in", opts.Delay,
		)
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s cancelled after %d attempts: %w", operation, attempt, ctx.Err())
		case <-time.After(opts.Delay):
		}
	}
}
