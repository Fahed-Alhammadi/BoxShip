package auth

import (
	"sync"
	"time"
)

const (
	defaultLimiterMax    = 5
	defaultLimiterWindow = 15 * time.Minute
	// limiterSweepSize is the map size at which Fail sweeps all expired keys,
	// bounding memory against many distinct keys.
	limiterSweepSize = 1024
)

// LoginLimiter allows up to max failures per key within a sliding window.
// It is safe for concurrent use; the zero value allows 5 failures per 15 minutes.
type LoginLimiter struct {
	// Limits, when set, is read on every call, so changed settings apply from
	// the next attempt. Otherwise Max and Window are used.
	Limits func() (max int, window time.Duration)
	Max    int
	Window time.Duration
	Now    func() time.Time

	mu       sync.Mutex
	failures map[string][]time.Time
	inflight map[string]int
}

func (l *LoginLimiter) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func (l *LoginLimiter) limits() (int, time.Duration) {
	max, window := l.Max, l.Window
	if l.Limits != nil {
		max, window = l.Limits()
	}
	if max <= 0 {
		max = defaultLimiterMax
	}
	if window <= 0 {
		window = defaultLimiterWindow
	}
	return max, window
}

// recent returns the failures for key still inside the window, storing the
// pruned list (or deleting the key). Caller holds l.mu.
func (l *LoginLimiter) recent(key string, now time.Time, window time.Duration) []time.Time {
	list := l.failures[key]
	cutoff := now.Add(-window)
	i := 0
	for i < len(list) && !list[i].After(cutoff) {
		i++
	}
	list = list[i:]
	if len(list) == 0 {
		delete(l.failures, key)
		return nil
	}
	l.failures[key] = list
	return list
}

// Allowed reports whether key may attempt a login.
func (l *LoginLimiter) Allowed(key string) bool {
	max, window := l.limits()
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(key, l.now(), window)) < max
}

// Fail records a failed attempt for key.
func (l *LoginLimiter) Fail(key string) {
	_, window := l.limits()
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failures == nil {
		l.failures = make(map[string][]time.Time)
	}
	if len(l.failures) >= limiterSweepSize {
		for k := range l.failures {
			l.recent(k, now, window)
		}
	}
	l.failures[key] = append(l.recent(key, now, window), now)
}

// Reset forgets failures for key, after a successful login.
func (l *LoginLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

// Acquire reserves an attempt for key: it succeeds only while recorded
// failures plus attempts in flight stay below Max, so concurrent requests
// cannot overshoot the limit. Every successful Acquire must be paired with
// Release; call Fail or Reset before Release to record the outcome.
func (l *LoginLimiter) Acquire(key string) bool {
	max, window := l.limits()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.recent(key, l.now(), window))+l.inflight[key] >= max {
		return false
	}
	if l.inflight == nil {
		l.inflight = make(map[string]int)
	}
	l.inflight[key]++
	return true
}

// Release ends an attempt reserved with Acquire.
func (l *LoginLimiter) Release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.inflight[key] <= 1 {
		delete(l.inflight, key)
		return
	}
	l.inflight[key]--
}
