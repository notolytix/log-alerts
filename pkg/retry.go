package pkg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// maxRetryAfter caps server-requested retry delays so a hostile or
// misconfigured Retry-After header cannot stall a cycle.
const maxRetryAfter = time.Minute

type RetryOptions struct {
	MaxAttempts int
	Delay       time.Duration
}

// PermanentError marks an error as non-retryable: Retry returns immediately
// instead of repeating an attempt that cannot succeed (e.g. HTTP 400).
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

// RetryAfterError is retryable but carries a server-requested delay
// (e.g. from a Retry-After header on HTTP 429) overriding the default.
type RetryAfterError struct {
	Err   error
	After time.Duration
}

func (e *RetryAfterError) Error() string { return e.Err.Error() }
func (e *RetryAfterError) Unwrap() error { return e.Err }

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
		var perm *PermanentError
		if errors.As(err, &perm) {
			return fmt.Errorf("%s failed with non-retryable error on attempt %d: %w", operation, attempt, perm.Err)
		}
		if attempt >= opts.MaxAttempts {
			return fmt.Errorf("%s failed after %d attempts: %w", operation, attempt, err)
		}
		delay := opts.Delay
		var ra *RetryAfterError
		if errors.As(err, &ra) && ra.After > 0 {
			delay = min(ra.After, maxRetryAfter)
		}
		logger.Warn("operation failed, retrying",
			"operation", operation,
			"attempt", attempt,
			"error", err,
			"retry_in", delay,
		)
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s cancelled after %d attempts: %w", operation, attempt, ctx.Err())
		case <-time.After(delay):
		}
	}
}
