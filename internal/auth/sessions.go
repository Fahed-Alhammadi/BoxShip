package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

// ErrInvalidSession means the token is unknown, expired or its user is gone.
var ErrInvalidSession = errors.New("invalid session")

const (
	defaultSessionTTL = 7 * 24 * time.Hour
	// slideInterval is how stale LastSeenAt must be before expiry is extended,
	// so reads do not write on every request.
	slideInterval = time.Minute
)

// Sessions manages browser sessions with a sliding expiry. The database only
// holds sha256(token); the raw token exists only in the browser cookie.
type Sessions struct {
	Store *store.Store
	// TTL is read on every sign-in and slide, so a changed setting applies
	// without a restart. nil (or a non-positive result) means 7 days.
	TTL func() time.Duration
	Now func() time.Time // nil means time.Now
}

func (s *Sessions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// CurrentTTL is the session length that applies right now.
func (s *Sessions) CurrentTTL() time.Duration {
	if s.TTL != nil {
		if d := s.TTL(); d > 0 {
			return d
		}
	}
	return defaultSessionTTL
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Create starts a session for userID and returns the cookie token and CSRF token.
func (s *Sessions) Create(ctx context.Context, userID int64) (token, csrf string, err error) {
	if token, err = randomToken(); err != nil {
		return "", "", err
	}
	if csrf, err = randomToken(); err != nil {
		return "", "", err
	}
	now := s.now()
	err = s.Store.CreateSession(ctx, store.Session{
		TokenHash:  hashToken(token),
		UserID:     userID,
		CSRFToken:  csrf,
		ExpiresAt:  now.Add(s.CurrentTTL()),
		LastSeenAt: now,
	})
	if err != nil {
		return "", "", err
	}
	return token, csrf, nil
}

// Validate returns the session and its user, or ErrInvalidSession. It slides
// the expiry when the session was last seen over a minute ago.
func (s *Sessions) Validate(ctx context.Context, token string) (store.Session, store.User, error) {
	sess, user, _, err := s.ValidateSlide(ctx, token)
	return sess, user, err
}

// ValidateSlide is Validate that also reports whether the expiry was extended,
// so the caller can renew the browser cookie to match.
func (s *Sessions) ValidateSlide(ctx context.Context, token string) (store.Session, store.User, bool, error) {
	if token == "" {
		return store.Session{}, store.User{}, false, ErrInvalidSession
	}
	hash := hashToken(token)
	sess, err := s.Store.SessionByTokenHash(ctx, hash)
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, store.User{}, false, ErrInvalidSession
	}
	if err != nil {
		return store.Session{}, store.User{}, false, err
	}
	now := s.now()
	if !sess.ExpiresAt.After(now) {
		return store.Session{}, store.User{}, false, ErrInvalidSession
	}
	user, err := s.Store.UserByID(ctx, sess.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, store.User{}, false, ErrInvalidSession
	}
	if err != nil {
		return store.Session{}, store.User{}, false, err
	}
	slid := false
	if now.Sub(sess.LastSeenAt) > slideInterval {
		expires := now.Add(s.CurrentTTL())
		if err := s.Store.TouchSession(ctx, hash, now, expires); err != nil {
			return store.Session{}, store.User{}, false, err
		}
		sess.LastSeenAt, sess.ExpiresAt = now, expires
		slid = true
	}
	return sess, user, slid, nil
}

// Revoke deletes the session for token; revoking an unknown token is not an error.
func (s *Sessions) Revoke(ctx context.Context, token string) error {
	return s.Store.DeleteSession(ctx, hashToken(token))
}

// RevokeUser ends every session of userID except the one with keepToken
// ("" ends them all): after a password change, an admin password reset, a
// two-factor reset or a role change. Open sockets of the ended sessions
// close at their next re-check.
func (s *Sessions) RevokeUser(ctx context.Context, userID int64, keepToken string) error {
	var keep []byte
	if keepToken != "" {
		keep = hashToken(keepToken)
	}
	return s.Store.DeleteUserSessions(ctx, userID, keep)
}
