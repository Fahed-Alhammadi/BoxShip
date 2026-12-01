package store

// Two-factor sign-in state: the sealed TOTP secret (and the one being set
// up), the replay guard and the recovery codes. Sealing is the caller's job
// (internal/secret, AAD "totp:<id>"); this file stores opaque bytes.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SetTOTPPending stores a sealed secret being set up (replacing any earlier
// one). It does not change whether two-factor sign-in is on.
func (s *Store) SetTOTPPending(ctx context.Context, id int64, sealed []byte) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET totp_pending = ? WHERE id = ?`, sealed, id)
	if err != nil {
		return fmt.Errorf("set totp pending: %w", err)
	}
	return oneRow(res)
}

// TOTPPending returns the sealed secret being set up, or nil if there is none.
func (s *Store) TOTPPending(ctx context.Context, id int64) ([]byte, error) {
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT totp_pending FROM users WHERE id = ?`, id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read totp pending: %w", err)
	}
	return sealed, nil
}

// TOTPSecret returns the sealed secret (nil when two-factor sign-in is off)
// and the last time step accepted.
func (s *Store) TOTPSecret(ctx context.Context, id int64) (sealed []byte, lastStep int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT totp_secret, totp_last_step FROM users WHERE id = ?`, id).Scan(&sealed, &lastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, fmt.Errorf("read totp secret: %w", err)
	}
	return sealed, lastStep, nil
}

// EnableTOTP turns two-factor sign-in on: in one transaction the pending
// secret becomes the secret (only if it is still sealedPending and 2FA is
// off, else ErrConflict), step is recorded as used, and the recovery codes
// are replaced by codeHashes.
func (s *Store) EnableTOTP(ctx context.Context, id int64, sealedPending []byte, step int64, codeHashes [][]byte) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users
			SET totp_secret = totp_pending, totp_pending = NULL, totp_last_step = ?
			WHERE id = ? AND totp_secret IS NULL AND totp_pending = ?`, step, id, sealedPending)
		if err != nil {
			return fmt.Errorf("enable totp: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return ErrConflict
		}
		return replaceRecoveryCodes(ctx, tx, id, codeHashes)
	})
}

// AdvanceTOTPStep records step as the last accepted one. It returns false
// when step is not after the stored one: the code was already used (two
// concurrent sign-ins with the same code cannot both pass).
func (s *Store) AdvanceTOTPStep(ctx context.Context, id int64, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_secret IS NOT NULL AND totp_last_step < ?`, step, id, step)
	if err != nil {
		return false, fmt.Errorf("advance totp step: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// DisableTOTP turns two-factor sign-in off: secret, pending secret, replay
// guard and recovery codes are cleared, in one transaction. With
// endSessions (an admin or CLI reset after a lost phone) all the user's
// sessions end in the same transaction; without it (the user turning it
// off themselves) the caller decides which sessions end. An unknown id
// returns ErrNotFound.
func (s *Store) DisableTOTP(ctx context.Context, id int64, endSessions bool) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE users SET totp_secret = NULL, totp_pending = NULL, totp_last_step = 0 WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if err := oneRow(res); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, id); err != nil {
			return err
		}
		if endSessions {
			_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
		}
		return err
	})
	return wrapUnlessKnown(err, "disable totp")
}

// ReplaceRecoveryCodes voids every recovery code of the user and stores
// codeHashes as the new set.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, id int64, codeHashes [][]byte) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error { return replaceRecoveryCodes(ctx, tx, id, codeHashes) })
}

func replaceRecoveryCodes(ctx context.Context, tx *sql.Tx, id int64, codeHashes [][]byte) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, id); err != nil {
		return fmt.Errorf("replace recovery codes: %w", err)
	}
	for _, h := range codeHashes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, id, h); err != nil {
			return fmt.Errorf("replace recovery codes: %w", err)
		}
	}
	return nil
}

// UseRecoveryCode marks the unused code with hash as used. It returns false
// for an unknown or already used code; one statement, so a code can be used
// only once even by concurrent requests.
func (s *Store) UseRecoveryCode(ctx context.Context, id int64, hash []byte) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
		formatTime(time.Now()), id, hash)
	if err != nil {
		return false, fmt.Errorf("use recovery code: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
