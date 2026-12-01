package agent

import (
	"errors"
	"math/rand/v2"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

// Retry timings (plan "Tunnel protocol", agent reaction to close codes).
const (
	backoffBase   = time.Second
	backoffMax    = 60 * time.Second
	stableSession = 60 * time.Second // a session this long resets the backoff
	slowRetry     = 5 * time.Minute  // removed, re-paired, authentication failed
	versionRetry  = 10 * time.Minute // incompatible versions
)

// Backoff is exponential backoff with full jitter: the n-th delay is
// uniform in [0, min(max, base·2ⁿ)].
type Backoff struct {
	attempt int
	// rand returns a number in [0, 1); nil means math/rand.
	rand func() float64
}

// Ceiling is the upper bound of the next delay.
func (b *Backoff) Ceiling() time.Duration {
	d := backoffBase
	for i := 0; i < b.attempt && d < backoffMax; i++ {
		d *= 2
	}
	return min(d, backoffMax)
}

// Next returns the next delay and moves on.
func (b *Backoff) Next() time.Duration {
	c := b.Ceiling()
	b.attempt++
	r := rand.Float64
	if b.rand != nil {
		r = b.rand
	}
	return time.Duration(r() * float64(c))
}

// Reset starts over after a stable session.
func (b *Backoff) Reset() { b.attempt = 0 }

// retryKind sorts a connect or session error.
type retryKind int

const (
	retryBackoff  retryKind = iota // network errors, 1001, 4000
	retryRemoved                   // 4001
	retryRepaired                  // 4002
	retryVersion                   // 4003
	retryAuth                      // 4004
)

// classify maps the error that ended a connection to its retry kind.
func classify(err error) (retryKind, tunnel.CloseCode) {
	var code tunnel.CloseCode
	var re *tunnel.RefusedError
	var ce *tunnel.CloseError
	switch {
	case errors.As(err, &re):
		code = re.Code
	case errors.As(err, &ce):
		code = ce.Code
	}
	switch code {
	case tunnel.CloseRemoved:
		return retryRemoved, code
	case tunnel.CloseRepaired:
		return retryRepaired, code
	case tunnel.CloseIncompatible:
		return retryVersion, code
	case tunnel.CloseAuthFailed:
		return retryAuth, code
	}
	return retryBackoff, code
}

// slowDelay is the fixed retry interval of a kind (0 for backoff).
func (k retryKind) slowDelay() time.Duration {
	switch k {
	case retryRemoved, retryRepaired, retryAuth:
		return slowRetry
	case retryVersion:
		return versionRetry
	}
	return 0
}
