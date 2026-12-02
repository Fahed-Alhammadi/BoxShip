package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrTooManyResets: the user already has the most unexpired password reset
// links allowed.
var ErrTooManyResets = errors.New("too many password reset links")

// CreatePasswordReset stores the hash of a new password reset token for
// userID, valid until expires. A user holds at most max unexpired links
// (ErrTooManyResets); their expired ones are removed on the way. An unknown
// user returns ErrNotFound.
func (s *Store) CreatePasswordReset(ctx context.Context, userID int64, tokenHash []byte, now, expires time.Time, max int) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		// Also the write lock, so two requests cannot both pass the count.
		if _, err := tx.ExecContext(ctx, `DELETE FROM password_resets WHERE user_id = ? AND expires_at <= ?`, userID, now.Unix()); err != nil {
			return err
		}
		ok, err := rowExists(ctx, tx, `SELECT 1 FROM users WHERE id = ?`, userID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM password_resets WHERE user_id = ?`, userID).Scan(&n); err != nil {
			return err
		}
		if n >= max {
			return ErrTooManyResets
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO password_resets (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
			tokenHash, userID, expires.Unix(), now.Unix())
		return err
	})
	if errors.Is(err, ErrTooManyResets) {
		return err
	}
	return wrapUnlessKnown(err, "create password reset")
}

// PasswordResetUser returns the user an unexpired reset token (by hash)
// belongs to, or ErrNotFound. It does not use the token up.
func (s *Store) PasswordResetUser(ctx context.Context, tokenHash []byte, now time.Time) (User, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT user_id FROM password_resets WHERE token_hash = ? AND expires_at > ?`, tokenHash, now.Unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("password reset: %w", err)
	}
	return s.UserByID(ctx, id)
}

// UsePasswordReset uses an unexpired reset token up: in one transaction it
// sets the user's password hash, clears must-change, ends all their
// sessions and drops all their reset links. A token that is unknown,
// expired or already used returns ErrNotFound and changes nothing.
func (s *Store) UsePasswordReset(ctx context.Context, tokenHash []byte, now time.Time, passwordHash string) (User, error) {
	var id int64
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		// The DELETE is the single use: of two concurrent requests with
		// the same token only one removes the row.
		err := tx.QueryRowContext(ctx, `DELETE FROM password_resets WHERE token_hash = ? AND expires_at > ? RETURNING user_id`,
			tokenHash, now.Unix()).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = 0 WHERE id = ?`, passwordHash, id)
		if err != nil {
			return err
		}
		if err := oneRow(res); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM password_resets WHERE user_id = ?`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
		return err
	})
	if err != nil {
		return User{}, wrapUnlessKnown(err, "use password reset")
	}
	return s.UserByID(ctx, id)
}

// DeleteExpiredPasswordResets removes reset links that expired at or
// before now and returns the count.
func (s *Store) DeleteExpiredPasswordResets(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM password_resets WHERE expires_at <= ?`, now.Unix())
	if err != nil {
		return 0, fmt.Errorf("delete expired password resets: %w", err)
	}
	return res.RowsAffected()
}
