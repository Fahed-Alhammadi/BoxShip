package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// UserListing is a user with the teams they belong to and the hosts
// granted to them directly (team grants are on the teams).
type UserListing struct {
	User
	TeamIDs []int64  // sorted, never nil
	HostIDs []string // direct grants, sorted, never nil
	// Passkeys is how many passkeys the user can sign in with.
	Passkeys int
}

// CreateUserMustChange inserts a user whose password an admin chose: they
// must change it at their next sign-in. ErrConflict if the username exists
// (case-insensitive).
func (s *Store) CreateUserMustChange(ctx context.Context, username, passwordHash string, isAdmin bool) (User, error) {
	return s.CreateUserWithProfile(ctx, username, passwordHash, isAdmin, "", "", "")
}

// CreateUserWithProfile is CreateUserMustChange with the optional first
// name, last name and email set in the same insert.
func (s *Store) CreateUserWithProfile(ctx context.Context, username, passwordHash string, isAdmin bool, firstName, lastName, email string) (User, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, username, password_hash, is_admin, must_change_password, created_at, first_name, last_name, email)
		 VALUES (`+nextUserID+`, ?, ?, ?, 1, ?, ?, ?, ?)`,
		username, passwordHash, isAdmin, formatTime(time.Now()), firstName, lastName, email)
	if isUniqueViolation(err) {
		return User{}, ErrConflict
	}
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return s.UserByID(ctx, id)
}

// Profile is a change to a user's optional details; nil leaves a field as
// it is, "" clears it.
type Profile struct {
	FirstName *string
	LastName  *string
	Email     *string
}

// SetUserProfile applies p to user id in one transaction. A changed email
// also drops the user's password reset links: they were sent to the old
// address. An unknown id returns ErrNotFound.
func (s *Store) SetUserProfile(ctx context.Context, id int64, p Profile) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		// The no-op write takes the write lock before the read below.
		res, err := tx.ExecContext(ctx, `UPDATE users SET id = id WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if err := oneRow(res); err != nil {
			return err
		}
		var first, last, email string
		if err := tx.QueryRowContext(ctx, `SELECT first_name, last_name, email FROM users WHERE id = ?`, id).Scan(&first, &last, &email); err != nil {
			return err
		}
		emailChanged := p.Email != nil && *p.Email != email
		if p.FirstName != nil {
			first = *p.FirstName
		}
		if p.LastName != nil {
			last = *p.LastName
		}
		if p.Email != nil {
			email = *p.Email
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET first_name = ?, last_name = ?, email = ? WHERE id = ?`, first, last, email, id); err != nil {
			return err
		}
		if emailChanged {
			_, err = tx.ExecContext(ctx, `DELETE FROM password_resets WHERE user_id = ?`, id)
		}
		return err
	})
	return wrapUnlessKnown(err, "set user profile")
}

// AdminEmails returns the distinct email addresses of the administrators
// that have one (who gets BoxShip's notifications), sorted.
func (s *Store) AdminEmails(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT email FROM users WHERE is_admin = 1 AND email != '' ORDER BY email`)
	if err != nil {
		return nil, fmt.Errorf("admin emails: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			return nil, fmt.Errorf("admin emails: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("admin emails: %w", err)
	}
	return out, nil
}

// ListUsers returns every user by name, with team ids and direct host grants.
func (s *Store) ListUsers(ctx context.Context) ([]UserListing, error) {
	out, err := s.listUsers(ctx, "", nil)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return out, nil
}

// UserListingByID returns one user with teams and direct host grants, or
// ErrNotFound.
func (s *Store) UserListingByID(ctx context.Context, id int64) (UserListing, error) {
	out, err := s.listUsers(ctx, " WHERE id = ?", id)
	if err != nil {
		return UserListing{}, fmt.Errorf("query user: %w", err)
	}
	if len(out) == 0 {
		return UserListing{}, ErrNotFound
	}
	return out[0], nil
}

// listUsers reads users (optionally one, where = " WHERE id = ?") and their
// teams and direct grants.
func (s *Store) listUsers(ctx context.Context, where string, id any) ([]UserListing, error) {
	var args []any
	if id != nil {
		args = []any{id}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users`+where+` ORDER BY username COLLATE NOCASE, id`, args...)
	if err != nil {
		return nil, err
	}
	out := []UserListing{}
	index := map[int64]int{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		index[u.ID] = len(out)
		out = append(out, UserListing{User: u, TeamIDs: []int64{}, HostIDs: []string{}})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sub := ""
	if id != nil {
		sub = " WHERE user_id = ?"
	}
	if err := eachPair(ctx, s.db, `SELECT user_id, team_id FROM team_members`+sub+` ORDER BY user_id, team_id`, args,
		func(uid, v int64) {
			if i, ok := index[uid]; ok {
				out[i].TeamIDs = append(out[i].TeamIDs, v)
			}
		}); err != nil {
		return nil, err
	}
	if err := eachPair(ctx, s.db, `SELECT user_id, host_id FROM host_users`+sub+` ORDER BY user_id, host_id`, args,
		func(uid int64, v string) {
			if i, ok := index[uid]; ok {
				out[i].HostIDs = append(out[i].HostIDs, v)
			}
		}); err != nil {
		return nil, err
	}
	if err := eachPair(ctx, s.db, `SELECT user_id, COUNT(*) FROM passkeys`+sub+` GROUP BY user_id`, args,
		func(uid int64, n int) {
			if i, ok := index[uid]; ok {
				out[i].Passkeys = n
			}
		}); err != nil {
		return nil, err
	}
	return out, nil
}

// eachPair runs q (two columns: an int64 key and a value of type T)
// and calls fn for every row with the key and the value.
func eachPair[T any](ctx context.Context, db *sql.DB, q string, args []any, fn func(int64, T)) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key int64
		var v T
		if err := rows.Scan(&key, &v); err != nil {
			return err
		}
		fn(key, v)
	}
	return rows.Err()
}

// RenameUser changes a username: ErrConflict when another user has it
// (case-insensitive), ErrNotFound for an unknown id.
func (s *Store) RenameUser(ctx context.Context, id int64, name string) error {
	return s.UpdateUser(ctx, id, &name, nil)
}

// UpdateUser renames a user and/or sets the admin role in one transaction
// (nil leaves a field as it is): either both changes apply or neither.
// Demoting an admin also ends all their sessions in the same transaction.
// Removing the role from the last admin returns ErrLastAdmin, a taken name
// ErrConflict, an unknown id ErrNotFound.
func (s *Store) UpdateUser(ctx context.Context, id int64, name *string, admin *bool) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if admin != nil && *admin {
			res, err := tx.ExecContext(ctx, `UPDATE users SET is_admin = 1 WHERE id = ?`, id)
			if err != nil {
				return err
			}
			if err := oneRow(res); err != nil {
				return err
			}
		}
		if admin != nil && !*admin {
			// Only a row that is an admin now changes, so "demoted" is
			// exactly "a row changed"; the guard keeps one admin.
			res, err := tx.ExecContext(ctx,
				`UPDATE users SET is_admin = 0 WHERE id = ? AND is_admin = 1 AND `+lastAdminGuard, id)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n > 0 {
				if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
					return err
				}
			} else {
				var isAdmin bool
				err := tx.QueryRowContext(ctx, `SELECT is_admin FROM users WHERE id = ?`, id).Scan(&isAdmin)
				if errors.Is(err, sql.ErrNoRows) {
					return ErrNotFound
				}
				if err != nil {
					return err
				}
				if isAdmin {
					return ErrLastAdmin
				}
				// Already not an admin: nothing to do.
			}
		}
		if name != nil {
			res, err := tx.ExecContext(ctx, `UPDATE users SET username = ? WHERE id = ?`, *name, id)
			if isUniqueViolation(err) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			return oneRow(res)
		}
		if admin == nil {
			ok, err := rowExists(ctx, tx, `SELECT 1 FROM users WHERE id = ?`, id)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNotFound
			}
		}
		return nil
	})
	return wrapUnlessKnown(err, "update user")
}

// SetPasswordRevokeSessions replaces a user's password hash, sets or clears
// the must-change flag, ends all their sessions and drops their password
// reset links, in one transaction (an admin password reset). An unknown id returns ErrNotFound.
func (s *Store) SetPasswordRevokeSessions(ctx context.Context, id int64, hash string, mustChange bool) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE users SET password_hash = ?, must_change_password = ? WHERE id = ?`, hash, mustChange, id)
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
	return wrapUnlessKnown(err, "set password")
}
