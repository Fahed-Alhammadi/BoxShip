package auth

import (
	"crypto/sha256"
	"errors"
	"sync"
	"time"
)

// Pending sign-in limits.
const (
	// PendingTTL is how long a password-checked sign-in waits for its code.
	PendingTTL = 5 * time.Minute
	// PendingMaxAttempts is how many codes one challenge may try.
	PendingMaxAttempts = 5
	// PendingMaxEntries bounds the sign-ins waiting for a code.
	PendingMaxEntries = 1000
	// PendingMaxPerUser bounds one user's sign-ins waiting for a code; a
	// new one replaces that user's oldest, so one account cannot fill the
	// table for everyone else.
	PendingMaxPerUser = 3
)

// ErrPendingFull means too many sign-ins are waiting for their second step.
var ErrPendingFull = errors.New("too many sign-ins in progress")

type pendingEntry struct {
	userID      int64
	fingerprint []byte
	created     time.Time
	expires     time.Time
	attempts    int
}

// Pending holds sign-ins whose password was right and that now wait for a
// two-factor code. A challenge is a random token given to the browser; only
// its SHA-256 is kept. Nothing here is a session: the session is created
// only after the second step. The zero value is ready to use.
type Pending struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu      sync.Mutex
	entries map[[32]byte]*pendingEntry
	seq     int64 // orders entries created at the same instant
}

func (p *Pending) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// sweepLocked drops expired entries.
func (p *Pending) sweepLocked(now time.Time) {
	for k, e := range p.entries {
		if !now.Before(e.expires) {
			delete(p.entries, k)
		}
	}
}

// Create starts a pending sign-in for userID and returns its challenge.
// fingerprint identifies the credentials the password step checked (see
// Attempt). When the user already has PendingMaxPerUser pending sign-ins,
// the oldest one is dropped.
func (p *Pending) Create(userID int64, fingerprint []byte) (string, error) {
	challenge, err := randomToken()
	if err != nil {
		return "", err
	}
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = make(map[[32]byte]*pendingEntry)
	}
	// This user's live entries, oldest first out.
	var mine [][32]byte
	for k, e := range p.entries {
		if e.userID == userID && now.Before(e.expires) {
			mine = append(mine, k)
		}
	}
	for len(mine) >= PendingMaxPerUser {
		oldest := 0
		for i, k := range mine {
			if p.entries[k].created.Before(p.entries[mine[oldest]].created) {
				oldest = i
			}
		}
		delete(p.entries, mine[oldest])
		mine = append(mine[:oldest], mine[oldest+1:]...)
	}
	if len(p.entries) >= PendingMaxEntries {
		p.sweepLocked(now)
		if len(p.entries) >= PendingMaxEntries {
			return "", ErrPendingFull
		}
	}
	// created is strictly increasing so "oldest" is well defined even when
	// the clock does not move between calls.
	p.seq++
	p.entries[sha256.Sum256([]byte(challenge))] = &pendingEntry{
		userID: userID, fingerprint: append([]byte(nil), fingerprint...),
		created: now.Add(time.Duration(p.seq)), expires: now.Add(PendingTTL),
	}
	return challenge, nil
}

// Attempt reserves one code attempt on challenge and returns its user and
// the credentials fingerprint recorded at the password step (the caller
// compares it with the current one, so a password change or two-factor
// reset voids the challenge). It returns false for an unknown or expired
// challenge, or one that has used all its attempts (the challenge is then
// dropped). Reserving before the code is checked bounds attempts even for
// concurrent requests.
func (p *Pending) Attempt(challenge string) (userID int64, fingerprint []byte, ok bool) {
	if challenge == "" || len(challenge) > 128 {
		return 0, nil, false
	}
	key := sha256.Sum256([]byte(challenge))
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	e, found := p.entries[key]
	if !found {
		return 0, nil, false
	}
	if !now.Before(e.expires) || e.attempts >= PendingMaxAttempts {
		delete(p.entries, key)
		return 0, nil, false
	}
	e.attempts++
	return e.userID, e.fingerprint, true
}

// Done ends a pending sign-in (after its second step succeeded, or when it
// became invalid).
func (p *Pending) Done(challenge string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.entries, sha256.Sum256([]byte(challenge)))
}

// Len is the number of pending sign-ins, expired ones included (tests).
func (p *Pending) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}
