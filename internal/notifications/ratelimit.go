package notifications

import (
	"sync"
	"time"
)

// rateLimiter is a tiny token bucket: at most `max` events per `window` and
// key, shared across every channel. Keeps a flapping sensor from turning
// into 100 emails / 5 minutes during an alarm storm.
type rateLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	events map[string][]time.Time
}

func newRateLimiter(max int, window time.Duration) *rateLimiter {
	return &rateLimiter{max: max, window: window, events: map[string][]time.Time{}}
}

func (r *rateLimiter) setMax(n int) {
	r.mu.Lock()
	r.max = n
	r.mu.Unlock()
}

func (r *rateLimiter) allow() bool { return r.allowKey("") }

// allowKey returns true and records the event when capacity is available.
// Returns false (and does not record) when over budget; the caller
// drops the notification and logs it.
func (r *rateLimiter) allowKey(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-r.window)
	// Prune expired events.
	kept := r.events[key][:0]
	for _, t := range r.events[key] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	ok := len(kept) < r.max
	if ok {
		kept = append(kept, now)
	}
	r.events[key] = kept
	return ok
}
