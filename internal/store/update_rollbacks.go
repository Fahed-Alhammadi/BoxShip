package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Rollback records (Milestone 6, migration 0005): the previous image of a
// successful update, pinned by a local tag, kept for a manual rollback until
// it expires. One per (host, kind, target, service).

// Rollback kinds as stored (the CHECK of update_rollbacks).
const (
	RollbackContainer = "container"
	RollbackStack     = "stack"
	RollbackServer    = "server"
	RollbackAgent     = "agent"
)

// RollbackRow is one row of update_rollbacks.
type RollbackRow struct {
	ID          int64
	HostID      string
	Kind        string // RollbackContainer, RollbackStack, RollbackServer, RollbackAgent
	Target      string // container name, stack name, or "boxship"
	Service     string // stack service; "" otherwise
	ImageRef    string // the tag that was moved
	OldImageID  string
	NewImageID  string
	NewDigest   string
	RollbackTag string // boxship-rollback:… on OldImageID
	CreatedAt   time.Time
}

// PutRollback stores r, replacing the record of the same (host, kind,
// target, service), and returns the new ID. Read the old record first
// (RollbackFor) when its pin has to be removed.
func (s *Store) PutRollback(ctx context.Context, r RollbackRow) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM update_rollbacks WHERE host_id = ? AND kind = ? AND target = ? AND service = ?`,
		r.HostID, r.Kind, r.Target, r.Service); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO update_rollbacks
		(host_id, kind, target, service, image_ref, old_image_id, new_image_id, new_digest, rollback_tag, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.HostID, r.Kind, r.Target, r.Service, r.ImageRef, r.OldImageID, r.NewImageID, r.NewDigest, r.RollbackTag, r.CreatedAt.Unix())
	if err != nil {
		return 0, fmt.Errorf("save rollback: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

const rollbackColumns = `id, host_id, kind, target, service, image_ref, old_image_id, new_image_id, new_digest, rollback_tag, created_at`

func scanRollback(sc interface{ Scan(...any) error }) (RollbackRow, error) {
	var r RollbackRow
	var created int64
	if err := sc.Scan(&r.ID, &r.HostID, &r.Kind, &r.Target, &r.Service, &r.ImageRef, &r.OldImageID,
		&r.NewImageID, &r.NewDigest, &r.RollbackTag, &created); err != nil {
		return RollbackRow{}, err
	}
	r.CreatedAt = time.Unix(created, 0).UTC()
	return r, nil
}

func (s *Store) queryRollbacks(ctx context.Context, q string, args ...any) ([]RollbackRow, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RollbackRow
	for rows.Next() {
		r, err := scanRollback(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Rollbacks returns the rollback records of a host, by kind, target and
// service.
func (s *Store) Rollbacks(ctx context.Context, hostID string) ([]RollbackRow, error) {
	return s.queryRollbacks(ctx, `SELECT `+rollbackColumns+` FROM update_rollbacks WHERE host_id = ?
		ORDER BY kind, target, service`, hostID)
}

// RollbackFor returns the record of (host, kind, target, service)
// (ErrNotFound).
func (s *Store) RollbackFor(ctx context.Context, hostID, kind, target, service string) (RollbackRow, error) {
	r, err := scanRollback(s.db.QueryRowContext(ctx, `SELECT `+rollbackColumns+` FROM update_rollbacks
		WHERE host_id = ? AND kind = ? AND target = ? AND service = ?`, hostID, kind, target, service))
	if errors.Is(err, sql.ErrNoRows) {
		return RollbackRow{}, ErrNotFound
	}
	return r, err
}

// RollbackByID returns one record (ErrNotFound).
func (s *Store) RollbackByID(ctx context.Context, id int64) (RollbackRow, error) {
	r, err := scanRollback(s.db.QueryRowContext(ctx, `SELECT `+rollbackColumns+` FROM update_rollbacks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return RollbackRow{}, ErrNotFound
	}
	return r, err
}

// DeleteRollback removes a record (ErrNotFound when it does not exist).
func (s *Store) DeleteRollback(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM update_rollbacks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ExpiredRollbacks returns the records created before the unix time
// before, oldest first.
func (s *Store) ExpiredRollbacks(ctx context.Context, before int64) ([]RollbackRow, error) {
	return s.queryRollbacks(ctx, `SELECT `+rollbackColumns+` FROM update_rollbacks WHERE created_at < ?
		ORDER BY created_at, id`, before)
}

// RollbackTags returns the rollback tags this server's records name on a
// host (the sweep never touches other boxship-rollback tags).
func (s *Store) RollbackTags(ctx context.Context, hostID string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rollback_tag FROM update_rollbacks WHERE host_id = ?`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, err
		}
		out[tag] = true
	}
	return out, rows.Err()
}
