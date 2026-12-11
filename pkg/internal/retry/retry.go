// Package retry provides a generic exponential-backoff retry helper used by
// managed infrastructure clients (dbservice, kafkaproducer, kafkaconsumer,
// redisservice) that connect to external dependencies at Start — unlike
// http/server and grpc/server, those are expected to retry transient startup
// failures rather than fail fast.
package retry

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"
)

// Config configures the retry loop.
type Config struct {
	MaxAttempts int
	BackoffMin  time.Duration
	BackoffMax  time.Duration
	Jitter      float64
}

// DefaultConfig returns a reasonable default retry policy.
func DefaultConfig() Config {
	return Config{
		MaxAttempts: 10,
		BackoffMin:  500 * time.Millisecond,
		BackoffMax:  30 * time.Second,
		Jitter:      0.2,
	}
}

const backoffMultiplier = 1.5

func jittered(d time.Duration, fraction float64) time.Duration {
	if fraction <= 0 {
		return d
	}
	if fraction > 1 {
		fraction = 1
	}
	delta := time.Duration(float64(d) * fraction)
	return d - delta + time.Duration(rand.Int64N(int64(2*delta)+1)) //nolint:gosec // jitter does not need crypto randomness
}

// Do calls connect until it succeeds, ctx is canceled, or cfg.MaxAttempts is
// exhausted. Between attempts it waits with exponential backoff starting at
// cfg.BackoffMin and capped at cfg.BackoffMax. MaxAttempts <= 0 is treated
// as 1 (a single attempt, no retries).
func Do[T any](ctx context.Context, cfg Config, connect func(context.Context) (T, error)) (T, error) {
	maxAttempts := cfg.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}

	backoff := cfg.BackoffMin
	var lastErr error
	var zero T

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		result, err := connect(ctx)
		if err == nil {
			return result, nil
		}
		lastErr = err

		if attempt == maxAttempts {
			break
		}

		select {
		case <-ctx.Done():
			return zero, fmt.Errorf("retry: context canceled after %d attempts: %w", attempt, ctx.Err())
		case <-time.After(jittered(backoff, cfg.Jitter)):
		}

		backoff = min(time.Duration(float64(backoff)*backoffMultiplier), cfg.BackoffMax)
	}

	return zero, fmt.Errorf("retry: failed after %d attempts: %w", maxAttempts, lastErr)
}
