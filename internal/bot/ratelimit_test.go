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
