package updates

import (
	"sync"
	"time"
)

// Backoff bounds for a registry that rate-limited the checker.
const (
	backoffBase = 30 * time.Minute
	backoffMax  = 24 * time.Hour
)

// Backoff keeps, per key, when a rate-limited registry may be asked again:
// 30 minutes after the first 429, doubling up to 24 hours; a longer
// Retry-After wins. The checker keys Docker Hub requests the server makes
// by "hub" and engine requests by host and registry, so one host's answers
// never hold back the checks of another.
type Backoff struct {
	mu    sync.Mutex
	state map[string]backoffState
}

type backoffState struct {
	fails int
	until time.Time
}

// Allow reports whether key may be asked at now, and if not, from when.
func (b *Backoff) Allow(key string, now time.Time) (ok bool, retryAt time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, found := b.state[key]
	if !found || !now.Before(st.until) {
		return true, time.Time{}
	}
	return false, st.until
}

// Fail records a rate limit of key at now; retryAfter is the registry's
// Retry-After (0 when it sent none). A refusal that arrives while key is
// already held back answers a request sent before that: it is the same
// event, so the wait is not doubled again (only a longer Retry-After still
// counts).
func (b *Backoff) Fail(key string, now time.Time, retryAfter time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == nil {
		b.state = map[string]backoffState{}
	}
	st := b.state[key]
	if now.Before(st.until) {
		if until := now.Add(min(retryAfter, backoffMax)); until.After(st.until) {
			st.until = until
			b.state[key] = st
		}
		return
	}
	st.fails++
	wait := backoffBase
	for i := 1; i < st.fails && wait < backoffMax; i++ {
		wait *= 2
	}
	wait = min(wait, backoffMax)
	if retryAfter > wait {
		wait = min(retryAfter, backoffMax)
	}
	st.until = now.Add(wait)
	b.state[key] = st
}

// OK clears key after a successful answer.
func (b *Backoff) OK(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.state, key)
}
