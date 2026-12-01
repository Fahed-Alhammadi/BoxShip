package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// StackRow is one stack: its files (the .env sealed) and its last deploy.
type StackRow struct {
	ID           int64
	HostID       string
	Name         string
	Compose      string
	EnvSealed    []byte // nil = empty .env
	SourceKind   string
	SourceRef    string
	CreatedBy    *int64
	UpdatedBy    *int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DeployedAt   *time.Time
	DeployedHash []byte
	LastError    string
}

const stackColumns = `id, host_id, name, compose, env_sealed, source_kind, source_ref, created_by, updated_by,
	created_at, updated_at, deployed_at, deployed_hash, last_error`

func scanStack(sc interface{ Scan(...any) error }) (StackRow, error) {
	var r StackRow
	var createdBy, updatedBy sql.NullInt64
	var created, updated string
	var deployed sql.NullString
	if err := sc.Scan(&r.ID, &r.HostID, &r.Name, &r.Compose, &r.EnvSealed, &r.SourceKind, &r.SourceRef,
		&createdBy, &updatedBy, &created, &updated, &deployed, &r.DeployedHash, &r.LastError); err != nil {
		return StackRow{}, err
	}
	if createdBy.Valid {
		r.CreatedBy = &createdBy.Int64
	}
	if updatedBy.Valid {
		r.UpdatedBy = &updatedBy.Int64
	}
	var err error
	if r.CreatedAt, err = parseTime(created); err != nil {
		return StackRow{}, err
	}
	if r.UpdatedAt, err = parseTime(updated); err != nil {
		return StackRow{}, err
	}
	if deployed.Valid {
		t, err := parseTime(deployed.String)
		if err != nil {
			return StackRow{}, err
		}
		r.DeployedAt = &t
	}
	return r, nil
}

func nullID(id *int64) any {
	if id == nil {
		return nil
	}
	return *id
}

// CreateStack inserts row (ID, timestamps of the deploy and LastError are
// ignored) and seals its .env with seal(id), in one transaction. seal nil
// or returning nil stores no .env. A name already used on the host is
// ErrConflict; an unknown host is ErrNotFound.
func (s *Store) CreateStack(ctx context.Context, row StackRow, seal func(id int64) ([]byte, error)) (StackRow, error) {
	if seal == nil {
		seal = func(int64) ([]byte, error) { return nil, nil }
	}
	id, err := s.SealRow(ctx,
		func(tx *sql.Tx) (int64, error) {
			res, err := tx.ExecContext(ctx, `INSERT INTO stacks (host_id, name, compose, source_kind, source_ref,
				created_by, updated_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				row.HostID, row.Name, row.Compose, row.SourceKind, row.SourceRef,
				nullID(row.CreatedBy), nullID(row.UpdatedBy), formatTime(row.CreatedAt), formatTime(row.UpdatedAt))
			if isUniqueViolation(err) {
				return 0, ErrConflict
			}
			if sqliteCode(err) == sqliteStackForeignKey {
				return 0, ErrNotFound
			}
			if err != nil {
				return 0, fmt.Errorf("create stack: %w", err)
			}
			return res.LastInsertId()
		},
		seal,
		func(tx *sql.Tx, id int64, sealed []byte) error {
			if sealed == nil {
				return nil
			}
			_, err := tx.ExecContext(ctx, `UPDATE stacks SET env_sealed = ? WHERE id = ?`, sealed, id)
			return err
		})
	if err != nil {
		return StackRow{}, err
	}
	return s.stackByID(ctx, id)
}

// sqliteStackForeignKey is SQLITE_CONSTRAINT_FOREIGNKEY.
const sqliteStackForeignKey = 787

func (s *Store) stackByID(ctx context.Context, id int64) (StackRow, error) {
	r, err := scanStack(s.db.QueryRowContext(ctx, `SELECT `+stackColumns+` FROM stacks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return StackRow{}, ErrNotFound
	}
	if err != nil {
		return StackRow{}, fmt.Errorf("get stack: %w", err)
	}
	return r, nil
}

// ListStacks returns a host's stacks by name.
func (s *Store) ListStacks(ctx context.Context, hostID string) ([]StackRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+stackColumns+` FROM stacks WHERE host_id = ? ORDER BY name`, hostID)
	if err != nil {
		return nil, fmt.Errorf("list stacks: %w", err)
	}
	defer rows.Close()
	var out []StackRow
	for rows.Next() {
		r, err := scanStack(rows)
		if err != nil {
			return nil, fmt.Errorf("list stacks: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountStacks returns how many stack records a host has.
func (s *Store) CountStacks(ctx context.Context, hostID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM stacks WHERE host_id = ?`, hostID).Scan(&n)
	return n, err
}

// StackByName returns one stack of a host, or ErrNotFound.
func (s *Store) StackByName(ctx context.Context, hostID, name string) (StackRow, error) {
	r, err := scanStack(s.db.QueryRowContext(ctx,
		`SELECT `+stackColumns+` FROM stacks WHERE host_id = ? AND name = ?`, hostID, name))
	if errors.Is(err, sql.ErrNoRows) {
		return StackRow{}, ErrNotFound
	}
	if err != nil {
		return StackRow{}, fmt.Errorf("get stack: %w", err)
	}
	return r, nil
}

// UpdateStack saves row's Compose, UpdatedBy and UpdatedAt and the .env
// from seal(row.ID) (nil = empty), only when the stored updated_at still
// equals expectedUpdatedAt (else ErrStale; a missing row is ErrNotFound).
func (s *Store) UpdateStack(ctx context.Context, row StackRow, expectedUpdatedAt time.Time, seal func(id int64) ([]byte, error)) error {
	var sealed []byte
	if seal != nil {
		var err error
		if sealed, err = seal(row.ID); err != nil {
			return err
		}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE stacks SET compose = ?, env_sealed = ?, updated_by = ?, updated_at = ?
		WHERE id = ? AND updated_at = ?`,
		row.Compose, sealed, nullID(row.UpdatedBy), formatTime(row.UpdatedAt), row.ID, formatTime(expectedUpdatedAt))
	if err != nil {
		return fmt.Errorf("update stack: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	if _, err := s.stackByID(ctx, row.ID); err != nil {
		return err
	}
	return ErrStale
}

// RecordDeploy stores a deploy's outcome: on success (hash not nil) the
// deployed hash and time and an empty error; on failure only lastErr (the
// previous successful deploy stays recorded).
func (s *Store) RecordDeploy(ctx context.Context, id int64, hash []byte, at time.Time, lastErr string) error {
	var err error
	if hash != nil {
		_, err = s.db.ExecContext(ctx, `UPDATE stacks SET deployed_hash = ?, deployed_at = ?, last_error = '' WHERE id = ?`,
			hash, formatTime(at), id)
	} else {
		_, err = s.db.ExecContext(ctx, `UPDATE stacks SET last_error = ? WHERE id = ?`, lastErr, id)
	}
	if err != nil {
		return fmt.Errorf("record deploy: %w", err)
	}
	return nil
}

// DeleteStack removes a stack record (ErrNotFound when it is gone).
func (s *Store) DeleteStack(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM stacks WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete stack: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
