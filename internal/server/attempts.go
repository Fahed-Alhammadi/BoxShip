package server

import (
	"sync"
	"time"
)

// Sign-in attempts per client group (limitIP), counted before an argon2
// slot is taken, for every attempt: valid, unknown and malformed usernames
// alike. Without it one client could keep all maxConcurrentLogins slots
// busy by changing the username on each request (the per-username limiter
// never trips) and lock everyone else out.
const (
	loginAttemptBurst    = 10              // attempts a client may make at once
	loginAttemptInterval = 3 * time.Second // then one more attempt every interval (20 a minute)
	loginAttemptClients  = 10000           // client groups tracked; the oldest idle ones go first
)

// attemptLimiter is a token bucket per key with a bounded number of keys.
type attemptLimiter struct {
	mu       sync.Mutex
	burst    float64
	interval time.Duration
	max      int
	now      func() time.Time
	buckets  map[string]*attemptBucket
}

type attemptBucket struct {
	tokens float64
	last   time.Time
}

func newAttemptLimiter(burst int, interval time.Duration, maxKeys int) *attemptLimiter {
	return &attemptLimiter{
		burst: float64(burst), interval: interval, max: maxKeys, now: time.Now,
		buckets: map[string]*attemptBucket{},
	}
}

// Allow takes one attempt for key, or reports false (and how long until the
// next attempt is allowed) when the key has none left. A nil limiter allows
// everything.
func (l *attemptLimiter) Allow(key string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) >= l.max {
			l.evict(now)
		}
		b = &attemptBucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	} else {
		b.tokens = min(l.burst, b.tokens+float64(now.Sub(b.last))/float64(l.interval))
		b.last = now
	}
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) * float64(l.interval))
	}
	b.tokens--
	return true, 0
}

// evict drops the buckets that have refilled completely (they behave like
// new ones); if none has, the least recently used one goes.
func (l *attemptLimiter) evict(now time.Time) {
	full := time.Duration(l.burst * float64(l.interval))
	var oldestKey string
	var oldest time.Time
	for k, b := range l.buckets {
		if now.Sub(b.last) >= full {
			delete(l.buckets, k)
			continue
		}
		if oldestKey == "" || b.last.Before(oldest) {
			oldestKey, oldest = k, b.last
		}
	}
	if len(l.buckets) >= l.max && oldestKey != "" {
		delete(l.buckets, oldestKey)
	}
}
