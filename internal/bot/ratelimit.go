package bot

import (
	"sync"
	"time"
)

// RateLimiter enforces a minimum cooldown interval per Telegram user ID.
type RateLimiter struct {
	mu       sync.Mutex
	cooldown time.Duration
	lastSeen map[int64]time.Time
}

// NewRateLimiter creates a per-user rate limiter with the given cooldown.
func NewRateLimiter(cooldown time.Duration) *RateLimiter {
	if cooldown <= 0 {
		cooldown = 2 * time.Second
	}
	return &RateLimiter{
		cooldown: cooldown,
		lastSeen: make(map[int64]time.Time),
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
	r.lastSeen[userID] = now
	return true
}
