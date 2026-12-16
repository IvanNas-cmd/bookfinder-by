package bot

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRateLimiter_ConcurrentSafety(t *testing.T) {
	rl := NewRateLimiter(50 * time.Millisecond)

	const workers = 50
	var allowed atomic.Int32
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			if rl.Allow(12345) {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := allowed.Load(); got != 1 {
		t.Fatalf("expected exactly 1 allowed request in cooldown window, got %d", got)
	}

	// Different user should be allowed immediately.
	if !rl.Allow(99999) {
		t.Fatalf("expected independent user to be allowed")
	}

	time.Sleep(60 * time.Millisecond)
	if !rl.Allow(12345) {
		t.Fatalf("expected original user to be allowed after cooldown")
	}
}

func TestRateLimiter_PrunesExpiredAndCapsSize(t *testing.T) {
	rl := NewRateLimiter(40 * time.Millisecond)
	rl.maxEntries = 3

	for uid := int64(1); uid <= 3; uid++ {
		if !rl.Allow(uid) {
			t.Fatalf("expected user %d allowed", uid)
		}
	}

	// After cooldown expires, a new user triggers pruning of expired entries.
	time.Sleep(55 * time.Millisecond)
	if !rl.Allow(4) {
		t.Fatalf("expected user 4 allowed")
	}
	rl.mu.Lock()
	sizeAfterPrune := len(rl.lastSeen)
	rl.mu.Unlock()
	if sizeAfterPrune != 1 {
		t.Fatalf("expected expired entries pruned to 1 entry, got %d", sizeAfterPrune)
	}

	// Inserting more active users than maxEntries evicts oldest entries to keep map bounded.
	for uid := int64(5); uid <= 8; uid++ {
		if !rl.Allow(uid) {
			t.Fatalf("expected user %d allowed", uid)
		}
	}
	rl.mu.Lock()
	sizeCapped := len(rl.lastSeen)
	rl.mu.Unlock()
	if sizeCapped > rl.maxEntries {
		t.Fatalf("expected rate limiter size <= %d, got %d", rl.maxEntries, sizeCapped)
	}
}
