package store

// Passkeys (WebAuthn credentials) a user can sign in with. This file stores
// what the server verified; the ceremonies themselves are the caller's job
// (internal/server/passkeys.go).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrTooManyPasskeys: the user already has the most passkeys allowed.
var ErrTooManyPasskeys = errors.New("too many passkeys")

// Passkey is one credential of a user.
type Passkey struct {
	ID           int64
	UserID       int64
	CredentialID []byte
	PublicKey    []byte // COSE key
	// SignCount is the authenticator's signature counter at its last use
	// (0 for authenticators that do not count, such as synced passkeys).
	SignCount uint32
	AAGUID    []byte
	// Transports is how the authenticator can be reached, comma separated
	// ("internal,hybrid"), as the browser reported at registration.
	Transports string
	// BackupEligible: the passkey may be synced between devices;
	// BackupState: it is synced now.
	BackupEligible bool
	BackupState    bool
	Name           string
	CreatedAt      time.Time
	LastUsedAt     time.Time // zero = never used
}

const passkeyColumns = `id, user_id, credential_id, public_key, sign_count, aaguid, transports, backup_eligible, backup_state, name, created_at, last_used_at`

func scanPasskey(sc interface{ Scan(...any) error }) (Passkey, error) {
	var p Passkey
	var created int64
	var used sql.NullInt64
	if err := sc.Scan(&p.ID, &p.UserID, &p.CredentialID, &p.PublicKey, &p.SignCount, &p.AAGUID, &p.Transports,
		&p.BackupEligible, &p.BackupState, &p.Name, &created, &used); err != nil {
		return Passkey{}, err
	}
	p.CreatedAt = time.Unix(created, 0).UTC()
	if used.Valid {
		p.LastUsedAt = time.Unix(used.Int64, 0).UTC()
	}
	return p, nil
}

// PasskeyHandle returns the user handle passkeys of user id carry, creating
// it from candidate (32 random bytes) when the user has none yet. The
// handle never changes once set. An unknown id returns ErrNotFound.
func (s *Store) PasskeyHandle(ctx context.Context, id int64, candidate []byte) ([]byte, error) {
	var handle []byte
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET passkey_handle = COALESCE(passkey_handle, ?) WHERE id = ?`, candidate, id)
		if err != nil {
			return err
		}
		if err := oneRow(res); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT passkey_handle FROM users WHERE id = ?`, id).Scan(&handle)
	})
	if err != nil {
		return nil, wrapUnlessKnown(err, "passkey handle")
	}
	return handle, nil
}

// UserByPasskeyHandle returns the user a passkey's user handle belongs to,
// or ErrNotFound.
func (s *Store) UserByPasskeyHandle(ctx context.Context, handle []byte) (User, error) {
	if len(handle) == 0 {
		return User{}, ErrNotFound
	}
	return s.queryUser(ctx, `WHERE passkey_handle = ?`, handle)
}

// ListPasskeys returns the user's passkeys, oldest first (never nil).
func (s *Store) ListPasskeys(ctx context.Context, userID int64) ([]Passkey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+passkeyColumns+` FROM passkeys WHERE user_id = ? ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, fmt.Errorf("list passkeys: %w", err)
	}
	defer rows.Close()
	out := []Passkey{}
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return nil, fmt.Errorf("list passkeys: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list passkeys: %w", err)
	}
	return out, nil
}

// CountPasskeys counts the user's passkeys.
func (s *Store) CountPasskeys(ctx context.Context, userID int64) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM passkeys WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count passkeys: %w", err)
	}
	return n, nil
}

// AddPasskey stores a new passkey of p.UserID (ID and LastUsedAt are
// ignored) and returns it. A user holds at most max passkeys
// (ErrTooManyPasskeys); a credential id that is already stored, for any
// user, returns ErrConflict; an unknown user ErrNotFound.
func (s *Store) AddPasskey(ctx context.Context, p Passkey, max int) (Passkey, error) {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		// The no-op write takes the write lock before the count, so two
		// requests cannot both pass it.
		res, err := tx.ExecContext(ctx, `UPDATE users SET id = id WHERE id = ?`, p.UserID)
		if err != nil {
			return err
		}
		if err := oneRow(res); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM passkeys WHERE user_id = ?`, p.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= max {
			return ErrTooManyPasskeys
		}
		res, err = tx.ExecContext(ctx, `INSERT INTO passkeys
			(user_id, credential_id, public_key, sign_count, aaguid, transports, backup_eligible, backup_state, name, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.UserID, p.CredentialID, p.PublicKey, p.SignCount, p.AAGUID, p.Transports, p.BackupEligible, p.BackupState,
			p.Name, p.CreatedAt.Unix())
		if isUniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		p.ID, err = res.LastInsertId()
		return err
	})
	if errors.Is(err, ErrTooManyPasskeys) {
		return Passkey{}, err
	}
	if err != nil {
		return Passkey{}, wrapUnlessKnown(err, "add passkey")
	}
	p.CreatedAt = time.Unix(p.CreatedAt.Unix(), 0).UTC()
	p.LastUsedAt = time.Time{}
	return p, nil
}

// PasskeyByID returns passkey id of the user, or ErrNotFound (also for
// another user's passkey).
func (s *Store) PasskeyByID(ctx context.Context, userID, id int64) (Passkey, error) {
	p, err := scanPasskey(s.db.QueryRowContext(ctx, `SELECT `+passkeyColumns+` FROM passkeys WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Passkey{}, ErrNotFound
	}
	if err != nil {
		return Passkey{}, fmt.Errorf("query passkey: %w", err)
	}
	return p, nil
}

// RenamePasskey renames passkey id of the user; ErrNotFound for an unknown
// id or another user's passkey.
func (s *Store) RenamePasskey(ctx context.Context, userID, id int64, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE passkeys SET name = ? WHERE id = ? AND user_id = ?`, name, id, userID)
	if err != nil {
		return fmt.Errorf("rename passkey: %w", err)
	}
	return oneRow(res)
}

// DeletePasskey removes passkey id of the user; ErrNotFound for an unknown
// id or another user's passkey.
func (s *Store) DeletePasskey(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM passkeys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("delete passkey: %w", err)
	}
	return oneRow(res)
}

// DeleteUserPasskeys removes every passkey of the user and returns how
// many there were. With endSessions (an admin or CLI removal after a lost
// device) all the user's sessions end in the same transaction. The user
// handle stays. An unknown id returns ErrNotFound.
func (s *Store) DeleteUserPasskeys(ctx context.Context, userID int64, endSessions bool) (int, error) {
	var n int64
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET id = id WHERE id = ?`, userID)
		if err != nil {
			return err
		}
		if err := oneRow(res); err != nil {
			return err
		}
		if res, err = tx.ExecContext(ctx, `DELETE FROM passkeys WHERE user_id = ?`, userID); err != nil {
			return err
		}
		if n, err = res.RowsAffected(); err != nil {
			return err
		}
		if endSessions {
			_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
		}
		return err
	})
	return int(n), wrapUnlessKnown(err, "delete passkeys")
}

// UsePasskey records a sign-in with passkey id: the authenticator's new
// signature counter, whether the passkey is synced now, and the time. The
// counter only ever moves forward: when the stored one is not 0 and
// signCount is not above it, nothing changes and the result is false (the
// caller already refused that sign-in; this makes two concurrent ones with
// the same counter impossible). An unknown id returns ErrNotFound.
func (s *Store) UsePasskey(ctx context.Context, id int64, signCount uint32, backupState bool, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE passkeys SET sign_count = ?, backup_state = ?, last_used_at = ?
		WHERE id = ? AND (sign_count < ? OR (sign_count = 0 AND ? = 0))`,
		signCount, backupState, now.Unix(), id, signCount, signCount)
	if err != nil {
		return false, fmt.Errorf("use passkey: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 1 {
		return true, nil
	}
	ok := false
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM passkeys WHERE id = ?)`, id).Scan(&ok); err != nil {
		return false, fmt.Errorf("use passkey: %w", err)
	}
	if !ok {
		return false, ErrNotFound
	}
	return false, nil
}
