package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// User is an account that can sign in.
type User struct {
	ID           int64
	Username     string
	PasswordHash string
	IsAdmin      bool
	// MustChangePassword is set for accounts whose password an admin chose:
	// until it is changed, the session may only change it or sign out.
	MustChangePassword bool
	// TwoFactorEnabled: a TOTP secret is set (sign-in needs a code).
	TwoFactorEnabled bool
	CreatedAt        time.Time
	// FirstName, LastName and Email are optional ("" = not set). Email is
	// where notifications and password reset links go; it is not unique
	// and never used to sign in.
	FirstName string
	LastName  string
	Email     string
}

// FullName is the first and last name joined ("" when neither is set).
func (u User) FullName() string {
	return strings.TrimSpace(u.FirstName + " " + u.LastName)
}

// CreateUser inserts a user. It returns ErrConflict if the username exists (case-insensitive).
func (s *Store) CreateUser(ctx context.Context, username, passwordHash string, isAdmin bool) (User, error) {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, username, password_hash, is_admin, created_at) VALUES (`+nextUserID+`, ?, ?, ?, ?)`,
		username, passwordHash, isAdmin, formatTime(now))
	if err != nil {
		if isUniqueViolation(err) {
			return User{}, ErrConflict
		}
		return User{}, fmt.Errorf("create user: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return User{ID: id, Username: username, PasswordHash: passwordHash, IsAdmin: isAdmin, CreatedAt: now}, nil
}

// nextUserID is the id of a new user: above every id in use and every id
// ever deleted (user_id_high, kept by a trigger), so an id is never reused
// and nothing recorded under a deleted user's id passes to a new user.
const nextUserID = `(SELECT max(coalesce((SELECT max(id) FROM users), 0),
	coalesce((SELECT last FROM user_id_high WHERE one = 1), 0)) + 1)`

// UserByUsername looks a user up case-insensitively.
func (s *Store) UserByUsername(ctx context.Context, username string) (User, error) {
	return s.queryUser(ctx, `WHERE username = ?`, username)
}

// UserByID looks a user up by id.
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	return s.queryUser(ctx, `WHERE id = ?`, id)
}

// userColumns are the columns scanUser reads, in order.
const userColumns = `id, username, password_hash, is_admin, must_change_password, totp_secret IS NOT NULL, created_at, first_name, last_name, email`

// scanUser reads one row of userColumns.
func scanUser(sc interface{ Scan(...any) error }) (User, error) {
	var u User
	var created string
	if err := sc.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.IsAdmin, &u.MustChangePassword, &u.TwoFactorEnabled, &created, &u.FirstName, &u.LastName, &u.Email); err != nil {
		return User{}, err
	}
	var err error
	if u.CreatedAt, err = parseTime(created); err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *Store) queryUser(ctx context.Context, where string, arg any) (User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("query user: %w", err)
	}
	return u, nil
}

// CountAdmins returns the number of admin users.
func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_admin = 1`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count admins: %w", err)
	}
	return n, nil
}

// lastAdminGuard is true when removing the admin role from (or deleting) the
// row being changed still leaves an admin. It is part of the same UPDATE or
// DELETE statement: SQLite takes the write lock before a write statement
// reads, so the count and the change are one atomic step and two concurrent
// requests can never remove the last two admins.
const lastAdminGuard = `(is_admin = 0 OR (SELECT COUNT(*) FROM users WHERE is_admin = 1) > 1)`

// SetUserAdmin grants or removes the admin role. Removing it from the last
// admin returns ErrLastAdmin; an unknown id returns ErrNotFound.
func (s *Store) SetUserAdmin(ctx context.Context, id int64, admin bool) error {
	q := `UPDATE users SET is_admin = ? WHERE id = ?`
	if !admin {
		q += ` AND ` + lastAdminGuard
	}
	res, err := s.db.ExecContext(ctx, q, admin, id)
	if err != nil {
		return fmt.Errorf("set user admin: %w", err)
	}
	return s.guardedResult(ctx, res, id)
}

// DeleteUser deletes a user; sessions, grants, team memberships, recovery
// codes and passkeys go with it (ON DELETE CASCADE). Deleting the last admin
// returns ErrLastAdmin; an unknown id returns ErrNotFound.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM users WHERE id = ? AND `+lastAdminGuard, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return s.guardedResult(ctx, res, id)
}

// guardedResult maps "no row changed" to ErrNotFound or ErrLastAdmin.
func (s *Store) guardedResult(ctx context.Context, res sql.Result, id int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if _, err := s.UserByID(ctx, id); err != nil {
		return err // ErrNotFound or a database error
	}
	return ErrLastAdmin
}

// SetPassword replaces a user's password hash and sets or clears the
// must-change flag. The user's password reset links stop working (as on
// every password change). An unknown id returns ErrNotFound.
func (s *Store) SetPassword(ctx context.Context, id int64, hash string, mustChange bool) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE users SET password_hash = ?, must_change_password = ? WHERE id = ?`, hash, mustChange, id)
		if err != nil {
			return err
		}
		if err := oneRow(res); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM password_resets WHERE user_id = ?`, id)
		return err
	})
	return wrapUnlessKnown(err, "set password")
}

// RecoveryCodesLeft counts a user's unused two-factor recovery codes.
func (s *Store) RecoveryCodesLeft(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count recovery codes: %w", err)
	}
	return n, nil
}
