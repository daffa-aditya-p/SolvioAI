package coreapi

import (
	"context"
	"errors"
	"time"
)

// RetryPolicy configures manual retry behavior for transient Core API failures.
// Per AI-AGENT-TECH-SPEC.md §3.3.1 #3 and §10.4.1, MaxRetries defaults to 2
// (up to 3 total attempts).
type RetryPolicy struct {
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
}

// DefaultRetryPolicy returns the spec-locked manual retry policy:
// max 2 retries, 100ms base backoff, 2s cap.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxRetries: 2,
		BaseDelay:  100 * time.Millisecond,
		MaxDelay:   2 * time.Second,
	}
}

// DoWithRetry executes fn and retries ONLY on *TransientError up to
// policy.MaxRetries additional attempts. BusinessRejectError, StateConflictError,
// ContractError, and all other errors return immediately with zero retries.
// Backoff timers respect ctx cancellation and never sleep past ctx.Deadline().
func DoWithRetry(ctx context.Context, policy RetryPolicy, fn func(attempt int) error) error {
	maxRetries := policy.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	baseDelay := policy.BaseDelay
	if baseDelay < 0 {
		baseDelay = 0
	}
	maxDelay := policy.MaxDelay
	if maxDelay < 0 {
		maxDelay = 0
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		err := fn(attempt)
		if err == nil {
			return nil
		}
		lastErr = err

		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		var te *TransientError
		if !errors.As(err, &te) || attempt >= maxRetries {
			return err
		}

		delay := computeDelay(te.RetryAfter, baseDelay, maxDelay, attempt)
		if deadline, ok := ctx.Deadline(); ok {
			if time.Until(deadline) <= delay {
				return err
			}
		}

		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return lastErr
}

func computeDelay(retryAfter, baseDelay, maxDelay time.Duration, attempt int) time.Duration {
	if retryAfter > 0 {
		return retryAfter
	}
	if baseDelay <= 0 {
		return 0
	}
	if maxDelay > 0 && attempt >= 62 {
		return maxDelay
	}
	if maxDelay > 0 && baseDelay >= maxDelay {
		return maxDelay
	}
	delay := baseDelay
	for i := 0; i < attempt; i++ {
		if maxDelay > 0 && delay > maxDelay/2 {
			return maxDelay
		}
		delay *= 2
	}
	if maxDelay > 0 && delay > maxDelay {
		return maxDelay
	}
	return delay
}
