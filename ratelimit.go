package discordwebhook

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

// rateLimitState tracks the rate limit for a single webhook endpoint.
// The Client serializes access, so no extra locking is needed beyond
// protecting remaining/resetAt from concurrent reads in waitIfNeeded.
type rateLimitState struct {
	mu        sync.Mutex
	remaining int
	resetAt   time.Time
}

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

func (r *rateLimitState) waitIfNeeded(buffer time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.remaining > 0 || r.resetAt.IsZero() {
		return
	}

	wait := time.Until(r.resetAt)
	if wait > 0 {
		time.Sleep(wait + buffer)
	}

	r.remaining = -1
	r.resetAt = time.Time{}
}

func (r *rateLimitState) sleep(d time.Duration) {
	if d > 0 {
		time.Sleep(d)
	}
}
