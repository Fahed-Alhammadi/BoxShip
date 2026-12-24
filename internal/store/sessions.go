package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Session is a signed-in browser session, keyed by the hash of its token.
type Session struct {
	TokenHash  []byte
	UserID     int64
	CSRFToken  string
	ExpiresAt  time.Time
	LastSeenAt time.Time
	// CreatedAt is the sign-in time; the session ends a fixed time after it
	// however often it is used (Settings → Server "sessionMaxDays").
	CreatedAt time.Time
}

// CreateSession stores a new session.
func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, last_seen_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		sess.TokenHash, sess.UserID, sess.CSRFToken, formatTime(sess.ExpiresAt), formatTime(sess.LastSeenAt), formatTime(sess.CreatedAt))
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// CreateSessionForPassword is CreateSession on the condition that the user
// still has passwordHash, in one statement; else ErrNotFound and no session.
func (s *Store) CreateSessionForPassword(ctx context.Context, sess Session, passwordHash string) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, last_seen_at, created_at)
		 SELECT ?, id, ?, ?, ?, ? FROM users WHERE id = ? AND password_hash = ?`,
		sess.TokenHash, sess.CSRFToken, formatTime(sess.ExpiresAt), formatTime(sess.LastSeenAt), formatTime(sess.CreatedAt),
		sess.UserID, passwordHash)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return oneRow(res)
}

// SessionByTokenHash returns the session or ErrNotFound.
func (s *Store) SessionByTokenHash(ctx context.Context, hash []byte) (Session, error) {
	var sess Session
	var exp, seen, created string
	err := s.db.QueryRowContext(ctx,
		`SELECT token_hash, user_id, csrf_token, expires_at, last_seen_at, created_at FROM sessions WHERE token_hash = ?`, hash,
	).Scan(&sess.TokenHash, &sess.UserID, &sess.CSRFToken, &exp, &seen, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("query session: %w", err)
	}
	if sess.ExpiresAt, err = parseTime(exp); err != nil {
		return Session{}, err
	}
	if sess.LastSeenAt, err = parseTime(seen); err != nil {
		return Session{}, err
	}
	if created == "" {
		// Written by an older version after the migration (a rolled-back
		// server): count from the last use, as the migration does.
		sess.CreatedAt = sess.LastSeenAt
	} else if sess.CreatedAt, err = parseTime(created); err != nil {
		return Session{}, err
	}
	return sess, nil
}

// TouchSession updates a session's last-seen and expiry times.
func (s *Store) TouchSession(ctx context.Context, hash []byte, lastSeen, expires time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE token_hash = ?`,
		formatTime(lastSeen), formatTime(expires), hash)
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

// DeleteSession removes a session; deleting a missing one is not an error.
func (s *Store) DeleteSession(ctx context.Context, hash []byte) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteUserSessions removes every session of userID except the one whose
// token hash is exceptHash (nil: remove them all).
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64, exceptHash []byte) error {
	var err error
	if exceptHash == nil {
		_, err = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	} else {
		_, err = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, userID, exceptHash)
	}
	if err != nil {
		return fmt.Errorf("delete user sessions: %w", err)
	}
	return nil
}

// DeleteExpiredSessions removes sessions that expired at or before now and returns the count.
func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, formatTime(now))
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return res.RowsAffected()
}
