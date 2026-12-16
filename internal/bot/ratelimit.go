package bot

import (
	"sync"
	"time"
)

const defaultMaxRateLimitEntries = 5000

// RateLimiter enforces a minimum cooldown interval per Telegram user ID.
type RateLimiter struct {
	mu         sync.Mutex
	cooldown   time.Duration
	maxEntries int
	lastSeen   map[int64]time.Time
}

// NewRateLimiter creates a per-user rate limiter with the given cooldown.
func NewRateLimiter(cooldown time.Duration) *RateLimiter {
	if cooldown <= 0 {
		cooldown = 2 * time.Second
	}
	return &RateLimiter{
		cooldown:   cooldown,
		maxEntries: defaultMaxRateLimitEntries,
		lastSeen:   make(map[int64]time.Time),
	}
}

// Allow reports whether userID is allowed to trigger a new search right now.
func (r *RateLimiter) Allow(userID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now()
	if prev, ok := r.lastSeen[userID]; ok && now.Sub(prev) < r.cooldown {
		return false
	}

	maxEntries := r.maxEntries
	if maxEntries <= 0 {
		maxEntries = defaultMaxRateLimitEntries
	}
	if _, exists := r.lastSeen[userID]; !exists && len(r.lastSeen) >= maxEntries {
		for id, ts := range r.lastSeen {
			if now.Sub(ts) >= r.cooldown {
				delete(r.lastSeen, id)
			}
		}
		for len(r.lastSeen) >= maxEntries {
			var oldestID int64
			var oldestTS time.Time
			first := true
			for id, ts := range r.lastSeen {
				if first || ts.Before(oldestTS) {
					oldestID = id
					oldestTS = ts
					first = false
				}
			}
			if first {
				break
			}
			delete(r.lastSeen, oldestID)
		}
	}

	r.lastSeen[userID] = now
	return true
}
