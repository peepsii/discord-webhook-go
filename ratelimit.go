package discordwebhook

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// rateLimitState tracks the rate limit bucket of a single webhook. It is
// shared by the queue worker and the direct Edit/Delete/Get calls.
type rateLimitState struct {
	mu        sync.Mutex
	remaining int
	resetAt   time.Time
}

// update parses the X-RateLimit-* headers from a response and stores the
// remaining request count and reset time. It prefers X-RateLimit-Reset-After
// (a relative duration) over X-RateLimit-Reset (an absolute Unix timestamp).
func (r *rateLimitState) update(headers http.Header) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if v := headers.Get("X-RateLimit-Remaining"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			r.remaining = n
		}
	}

	if v := headers.Get("X-RateLimit-Reset-After"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			r.resetAt = time.Now().Add(time.Duration(f * float64(time.Second)))
		}
	} else if v := headers.Get("X-RateLimit-Reset"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			r.resetAt = time.UnixMilli(int64(f * 1000))
		}
	}
}

// wait blocks until the rate limit reset time has passed (plus buffer) when
// the bucket has no remaining requests, or until ctx is done. The lock is
// not held while sleeping.
func (r *rateLimitState) wait(ctx context.Context, buffer time.Duration) error {
	r.mu.Lock()
	if r.remaining > 0 || r.resetAt.IsZero() {
		r.mu.Unlock()
		return ctx.Err()
	}
	resetAt := r.resetAt
	r.mu.Unlock()

	if d := time.Until(resetAt); d > 0 {
		if err := sleepCtx(ctx, d+buffer); err != nil {
			return err
		}
	}

	r.mu.Lock()
	// Only reset if no newer response updated the bucket meanwhile.
	if r.resetAt.Equal(resetAt) {
		r.remaining = -1
		r.resetAt = time.Time{}
	}
	r.mu.Unlock()
	return ctx.Err()
}
