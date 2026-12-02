package store

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Automatic updates (migration 0006): the containers (by name) and BoxShip
// stacks of a host that an administrator chose to update as soon as a
// check finds a newer image.

// Automatic update kinds as stored (the CHECK of update_auto).
const (
	AutoContainer = "container"
	AutoStack     = "stack"
)

// MaxAutoPerHost caps the automatic update choices of one host.
const MaxAutoPerHost = 1000

// ErrTooManyAuto is returned by SetAuto when a host has MaxAutoPerHost.
var ErrTooManyAuto = errors.New("too many automatic updates on this host")

// AutoRow is one row of update_auto.
type AutoRow struct {
	HostID    string
	Kind      string // AutoContainer or AutoStack
	Target    string // container name or stack name
	FailedKey string // the version whose automatic update failed; "" = none
	FailedAt  *time.Time
}

// SetAuto turns automatic updates of (kind, target) on a host on; by is
// the administrator (0 = unknown). Turning it on twice is not an error
// and keeps the remembered failure.
func (s *Store) SetAuto(ctx context.Context, hostID, kind, target string, by int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists, n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM update_auto WHERE host_id = ? AND kind = ? AND target = ?`,
		hostID, kind, target).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM update_auto WHERE host_id = ?`, hostID).Scan(&n); err != nil {
		return err
	}
	if n >= MaxAutoPerHost {
		return ErrTooManyAuto
	}
	var user any
	if by > 0 {
		user = by
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO update_auto (host_id, kind, target, created_by, created_at)
		VALUES (?, ?, ?, ?, ?)`, hostID, kind, target, user, time.Now().Unix()); err != nil {
		return fmt.Errorf("set automatic update: %w", err)
	}
	return tx.Commit()
}

// ClearAuto turns automatic updates of (kind, target) off (not an error
// when they were off).
func (s *Store) ClearAuto(ctx context.Context, hostID, kind, target string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM update_auto WHERE host_id = ? AND kind = ? AND target = ?`, hostID, kind, target)
	if err != nil {
		return fmt.Errorf("clear automatic update: %w", err)
	}
	return nil
}

// AutoFailed remembers that the automatic update of (kind, target) to the
// version key failed at at ("" forgets the failure). It changes nothing
// when automatic updates are off for the target.
func (s *Store) AutoFailed(ctx context.Context, hostID, kind, target, key string, at time.Time) error {
	var when any
	if key != "" {
		when = at.Unix()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE update_auto SET failed_key = ?, failed_at = ? WHERE host_id = ? AND kind = ? AND target = ?`,
		key, when, hostID, kind, target)
	if err != nil {
		return fmt.Errorf("automatic update result: %w", err)
	}
	return nil
}

// Autos returns a host's automatic update choices.
func (s *Store) Autos(ctx context.Context, hostID string) ([]AutoRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, target, failed_key, failed_at FROM update_auto WHERE host_id = ? ORDER BY kind, target`, hostID)
	if err != nil {
		return nil, fmt.Errorf("automatic updates: %w", err)
	}
	defer rows.Close()
	var out []AutoRow
	for rows.Next() {
		r := AutoRow{HostID: hostID}
		var at *int64
		if err := rows.Scan(&r.Kind, &r.Target, &r.FailedKey, &at); err != nil {
			return nil, err
		}
		if at != nil {
			t := time.Unix(*at, 0).UTC()
			r.FailedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
