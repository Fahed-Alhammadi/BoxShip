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
	defaultSessionTTL    = 7 * 24 * time.Hour
	defaultSessionMaxAge = 30 * 24 * time.Hour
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
	// MaxAge is the longest a session lasts from sign-in, however often it
	// is used; read on every check. nil (or a non-positive result) means
	// 30 days.
	MaxAge func() time.Duration
	Now    func() time.Time // nil means time.Now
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

// CurrentMaxAge is the longest a session lasts from sign-in right now.
func (s *Sessions) CurrentMaxAge() time.Duration {
	if s.MaxAge != nil {
		if d := s.MaxAge(); d > 0 {
			return d
		}
	}
	return defaultSessionMaxAge
}

// expiry is the end of a session created at created, slid at now: the
// sliding TTL, never past the session's maximum age.
func (s *Sessions) expiry(created, now time.Time) time.Time {
	exp := now.Add(s.CurrentTTL())
	if limit := created.Add(s.CurrentMaxAge()); exp.After(limit) {
		return limit
	}
	return exp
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
	return s.create(func(sess store.Session) error {
		sess.UserID = userID
		return s.Store.CreateSession(ctx, sess)
	})
}

// ErrPasswordChanged: the password is no longer the one that was checked.
var ErrPasswordChanged = errors.New("the password was changed meanwhile")

// CreateForPassword is Create after a password check: the session is stored
// only if u still has the password hash that was checked. Checking takes a
// moment, and a password reset in that moment ends the sessions that exist,
// not the one about to be made. Else ErrPasswordChanged.
func (s *Sessions) CreateForPassword(ctx context.Context, u store.User) (token, csrf string, err error) {
	return s.create(func(sess store.Session) error {
		sess.UserID = u.ID
		err := s.Store.CreateSessionForPassword(ctx, sess, u.PasswordHash)
		if errors.Is(err, store.ErrNotFound) {
			return ErrPasswordChanged
		}
		return err
	})
}

func (s *Sessions) create(save func(store.Session) error) (token, csrf string, err error) {
	if token, err = randomToken(); err != nil {
		return "", "", err
	}
	if csrf, err = randomToken(); err != nil {
		return "", "", err
	}
	now := s.now()
	if err = save(store.Session{
		TokenHash:  hashToken(token),
		CSRFToken:  csrf,
		ExpiresAt:  s.expiry(now, now),
		LastSeenAt: now,
		CreatedAt:  now,
	}); err != nil {
		return "", "", err
	}
	return token, csrf, nil
}

// ValidateSlide returns the session and its user, or ErrInvalidSession. It
// extends the expiry when the session was last seen over a minute ago, and
// reports that, so the caller can renew the browser cookie to match.
func (s *Sessions) ValidateSlide(ctx context.Context, token string) (store.Session, store.User, bool, error) {
	sess, user, err := s.lookup(ctx, token)
	if err != nil {
		return store.Session{}, store.User{}, false, err
	}
	now := s.now()
	slid := false
	if now.Sub(sess.LastSeenAt) > slideInterval {
		expires := s.expiry(sess.CreatedAt, now)
		if err := s.Store.TouchSession(ctx, sess.TokenHash, now, expires); err != nil {
			return store.Session{}, store.User{}, false, err
		}
		sess.LastSeenAt, sess.ExpiresAt = now, expires
		slid = true
	}
	return sess, user, slid, nil
}

// Check returns the user of a live session, or ErrInvalidSession, without
// extending it: for the re-checks of open streams and sockets, which run
// without anyone using the page. Any other error is a failed read and says
// nothing about the session.
func (s *Sessions) Check(ctx context.Context, token string) (store.User, error) {
	_, user, err := s.lookup(ctx, token)
	return user, err
}

// lookup returns the live session behind token and its user, or
// ErrInvalidSession.
func (s *Sessions) lookup(ctx context.Context, token string) (store.Session, store.User, error) {
	if token == "" {
		return store.Session{}, store.User{}, ErrInvalidSession
	}
	sess, err := s.Store.SessionByTokenHash(ctx, hashToken(token))
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, store.User{}, ErrInvalidSession
	}
	if err != nil {
		return store.Session{}, store.User{}, err
	}
	now := s.now()
	// The maximum age is checked here too, so a lowered setting applies at
	// once to sessions that slid further under the old one.
	if !sess.ExpiresAt.After(now) || !sess.CreatedAt.Add(s.CurrentMaxAge()).After(now) {
		return store.Session{}, store.User{}, ErrInvalidSession
	}
	user, err := s.Store.UserByID(ctx, sess.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, store.User{}, ErrInvalidSession
	}
	if err != nil {
		return store.Session{}, store.User{}, err
	}
	return sess, user, nil
}

// Remaining is how long sess lasts from now (on the manager's clock): the
// browser cookie's Max-Age after a slide.
func (s *Sessions) Remaining(sess store.Session) time.Duration {
	return sess.ExpiresAt.Sub(s.now())
}

// Active reports whether token names a live session of an existing user,
// without sliding its expiry (for answers that only differ for signed-in
// callers, such as the version on /api/health). Errors count as false.
func (s *Sessions) Active(ctx context.Context, token string) bool {
	_, err := s.Check(ctx, token)
	return err == nil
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
