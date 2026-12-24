package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ErrStale refuses a list replacement whose expected version is not the
// list's current version: someone else changed it since it was read.
var ErrStale = errors.New("changed by someone else")

// UnknownIDError is returned when a list of ids to grant or to add names an
// id that does not exist. Nothing was changed.
type UnknownIDError struct {
	Kind string // "host" or "user"
	ID   string
}

func (e *UnknownIDError) Error() string { return fmt.Sprintf("unknown %s %q", e.Kind, e.ID) }

// ListVersion is the version of a sorted id list (a user's direct hosts, a
// team's members or hosts): a short hash a client sends back with a
// replacement, so it cannot overwrite a change it has not seen.
func ListVersion[T int64 | string](sorted []T) string {
	parts := make([]string, len(sorted))
	for i, v := range sorted {
		parts[i] = fmt.Sprint(v)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

// withWriteTx runs fn in a transaction and commits it when fn succeeds.
// fn must start with a write statement: SQLite then takes the write lock
// at once, so a concurrent writer waits (busy_timeout) instead of failing
// on a read-to-write lock upgrade.
func (s *Store) withWriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// lockRow is the first statement of a write transaction on the row id of
// table ("users" or "teams"): a no-op write that takes the write lock and
// reports ErrNotFound when the row does not exist.
func lockRow(ctx context.Context, tx *sql.Tx, table string, id int64) error {
	res, err := tx.ExecContext(ctx, `UPDATE `+table+` SET id = id WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// lockHostRow is lockRow for a host, whose id is a text.
func lockHostRow(ctx context.Context, tx *sql.Tx, id string) error {
	res, err := tx.ExecContext(ctx, `UPDATE hosts SET id = id WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// rowExists runs an EXISTS query inside tx.
func rowExists(ctx context.Context, tx *sql.Tx, q string, arg any) (bool, error) {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (`+q+`)`, arg).Scan(&ok)
	return ok, err
}

// checkVersion compares the version of the list q returns (one column,
// sorted) with want; "" skips the check.
func checkVersion[T int64 | string](ctx context.Context, tx *sql.Tx, q string, arg any, want string) error {
	if want == "" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, q, arg)
	if err != nil {
		return err
	}
	defer rows.Close()
	cur := []T{}
	for rows.Next() {
		var v T
		if err := rows.Scan(&v); err != nil {
			return err
		}
		cur = append(cur, v)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if ListVersion(cur) != want {
		return ErrStale
	}
	return nil
}

// uniqueStrings returns ids sorted without duplicates.
func uniqueStrings(ids []string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

// uniqueInts returns ids sorted without duplicates.
func uniqueInts(ids []int64) []int64 {
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

// insertHostGrants checks that every host exists (the first unknown one in
// request order is reported) and inserts (host, owner) rows into table.
func insertHostGrants(ctx context.Context, tx *sql.Tx, table string, ownerID int64, hostIDs []string) error {
	for _, id := range hostIDs {
		ok, err := rowExists(ctx, tx, `SELECT 1 FROM hosts WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if !ok {
			return &UnknownIDError{Kind: "host", ID: id}
		}
	}
	for _, id := range uniqueStrings(hostIDs) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO `+table+` VALUES (?, ?)`, id, ownerID); err != nil {
			return err
		}
	}
	return nil
}

// SetUserHosts replaces the hosts granted to userID directly (team grants
// are not touched), in one transaction. version is the ListVersion of the
// grants the caller saw ("" skips the check); a different current list
// returns ErrStale. An unknown user returns ErrNotFound; an unknown host
// returns *UnknownIDError. On any error nothing changes.
func (s *Store) SetUserHosts(ctx context.Context, userID int64, hostIDs []string, version string) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if err := lockRow(ctx, tx, "users", userID); err != nil {
			return err
		}
		if err := checkVersion[string](ctx, tx,
			`SELECT host_id FROM host_users WHERE user_id = ? ORDER BY host_id`, userID, version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM host_users WHERE user_id = ?`, userID); err != nil {
			return err
		}
		return insertHostGrants(ctx, tx, "host_users", userID, hostIDs)
	})
	return wrapUnlessKnown(err, "set user hosts")
}

// wrapUnlessKnown adds context to database errors and passes the store's
// own errors through unchanged.
func wrapUnlessKnown(err error, what string) error {
	var unknown *UnknownIDError
	if err == nil || errors.As(err, &unknown) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) ||
		errors.Is(err, ErrLastAdmin) || errors.Is(err, ErrStale) {
		return err
	}
	return fmt.Errorf("%s: %w", what, err)
}

// idString formats a numeric id for UnknownIDError.
func idString(id int64) string { return strconv.FormatInt(id, 10) }
