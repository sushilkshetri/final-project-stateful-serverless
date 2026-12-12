package db

import (
	"context"
	"math/rand/v2"
	"time"
)

// Policy decides how a booking retries after losing a race: how many times it
// tries in total, and how long it waits between tries.
//
// The longest possible wait doubles after each attempt (exponential backoff),
// and the actual wait is picked at random between zero and that limit (full
// jitter). The randomness spreads the losers out, so they don't all try again
// at the same moment and collide again.
type Policy struct {
	MaxAttempts int           // tries in total, including the first
	BaseDelay   time.Duration // longest wait after the first try
	MaxDelay    time.Duration // the longest wait never grows past this
}

// DefaultPolicy is the retry policy the service uses. A booking that
// loses 50 times in a row gives up and answers 503.
var DefaultPolicy = Policy{
	MaxAttempts: 50,
	BaseDelay:   5 * time.Millisecond,
	MaxDelay:    200 * time.Millisecond,
}

// Delay returns how long to wait after the given attempt (1 for the first):
// a random time between 0 and min(BaseDelay × 2^(attempt-1), MaxDelay).
func (p Policy) Delay(attempt int) time.Duration {
	limit := p.BaseDelay
	for i := 1; i < attempt && limit < p.MaxDelay; i++ {
		limit *= 2
	}
	limit = min(limit, p.MaxDelay)
	if limit <= 0 {
		return 0
	}
	return rand.N(limit + 1)
}

// Wait pauses for Delay(attempt). It returns early with ctx's error if ctx
// ends first, for example when the caller has gone away.
func (p Policy) Wait(ctx context.Context, attempt int) error {
	return sleep(ctx, p.Delay(attempt))
}

// sleep pauses for d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
