package accessportal

import (
	"sync"
	"time"
)

// RateLimiter enforces per-token requests-per-minute (RPM) limits using a 60-second sliding window.
type RateLimiter struct {
	mu      sync.Mutex
	nowFunc func() time.Time
	windows map[string][]time.Time
}

// NewRateLimiter constructs a RateLimiter with an optional clock override for deterministic tests.
func NewRateLimiter(nowFunc func() time.Time) *RateLimiter {
	if nowFunc == nil {
		nowFunc = time.Now
	}
	return &RateLimiter{
		nowFunc: nowFunc,
		windows: make(map[string][]time.Time),
	}
}

// Allow checks and consumes one request slot for tokenID under rpmLimit.
// A non-positive rpmLimit disables rate limiting and always returns allowed=true.
func (l *RateLimiter) Allow(tokenID string, rpmLimit int) (allowed bool, remaining int, retryAfter time.Duration) {
	if l == nil || rpmLimit <= 0 {
		return true, 0, 0
	}
	now := l.nowFunc().UTC()
	cutoff := now.Add(-time.Minute)

	l.mu.Lock()
	defer l.mu.Unlock()

	timestamps := l.windows[tokenID]
	kept := timestamps[:0]
	for _, ts := range timestamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}

	if len(kept) >= rpmLimit {
		l.windows[tokenID] = kept
		wait := kept[0].Add(time.Minute).Sub(now)
		if wait < 0 {
			wait = 0
		}
		return false, 0, wait
	}

	kept = append(kept, now)
	l.windows[tokenID] = kept
	return true, rpmLimit - len(kept), 0
}

// Reset clears rate-limit state for a token (or all tokens when tokenID is empty).
func (l *RateLimiter) Reset(tokenID string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if tokenID == "" {
		l.windows = make(map[string][]time.Time)
		return
	}
	delete(l.windows, tokenID)
}
