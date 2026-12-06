package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrResealRequired is returned by UpdateRegistry when the address or user
// name changes without a new sealed password: the stored secret is bound to
// both (its AAD), and moving it to another address would send the old
// password there.
var ErrResealRequired = errors.New("registry address or user name changed without a new password")

// RegistryRow is one saved registry login. Secret is the sealed password
// (secret.Box, AAD "registry:<id>|<address>|<username>"); it never leaves
// the server.
type RegistryRow struct {
	ID        int64
	Name      string
	Kind      string // dockerhub, ghcr or v2
	Address   string // normalised: docker.io, ghcr.io, host[:port]
	Username  string
	Secret    []byte
	Shared    bool // every user may pull with it
	CreatedAt time.Time
	UpdatedAt time.Time
}

const registryColumns = `id, name, kind, address, username, secret, shared, created_at, updated_at`

func scanRegistry(sc interface{ Scan(...any) error }) (RegistryRow, error) {
	var r RegistryRow
	var created, updated string
	if err := sc.Scan(&r.ID, &r.Name, &r.Kind, &r.Address, &r.Username, &r.Secret, &r.Shared, &created, &updated); err != nil {
		return RegistryRow{}, err
	}
	var err error
	if r.CreatedAt, err = parseTime(created); err != nil {
		return RegistryRow{}, err
	}
	if r.UpdatedAt, err = parseTime(updated); err != nil {
		return RegistryRow{}, err
	}
	return r, nil
}

// CreateRegistry adds a registry. seal(id) returns the sealed password for
// the new row's id (insert, seal and update run in one transaction). A name
// (case-insensitive) or address in use returns ErrConflict.
func (s *Store) CreateRegistry(ctx context.Context, r RegistryRow, seal func(id int64) ([]byte, error)) (RegistryRow, error) {
	if seal == nil {
		return RegistryRow{}, errors.New("create registry: nil seal")
	}
	now := formatTime(time.Now())
	id, err := s.SealRow(ctx,
		func(tx *sql.Tx) (int64, error) {
			res, err := tx.ExecContext(ctx, `INSERT INTO registries
				(name, kind, address, username, secret, shared, created_at, updated_at)
				VALUES (?, ?, ?, ?, X'', ?, ?, ?)`, r.Name, r.Kind, r.Address, r.Username, r.Shared, now, now)
			if isUniqueViolation(err) {
				return 0, ErrConflict
			}
			if err != nil {
				return 0, fmt.Errorf("create registry: %w", err)
			}
			return res.LastInsertId()
		},
		seal,
		func(tx *sql.Tx, id int64, sealed []byte) error {
			_, err := tx.ExecContext(ctx, `UPDATE registries SET secret = ? WHERE id = ?`, sealed, id)
			return err
		})
	if err != nil {
		return RegistryRow{}, err
	}
	return s.RegistryByID(ctx, id)
}

// RegistryChange lists the fields a registry update sets; nil fields keep
// the stored value (so concurrent saves of other fields are not reverted).
type RegistryChange struct {
	Name     *string
	Shared   *bool
	Address  *string // normalised
	Username *string
}

// UpdateRegistry applies ch to registry id inside one transaction: the row
// is read, the sent fields are applied, and it is written back. reseal(next)
// returns the new sealed password for the resulting row (its final address
// and user name); nil keeps the stored one, which is allowed only when
// address and user name stay the same (ErrResealRequired otherwise).
// ErrNotFound for an unknown id, ErrConflict for a name or address in use.
func (s *Store) UpdateRegistry(ctx context.Context, id int64, ch RegistryChange, reseal func(next RegistryRow) ([]byte, error)) (RegistryRow, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RegistryRow{}, fmt.Errorf("update registry: %w", err)
	}
	defer tx.Rollback()
	// Take the write lock first (a read-then-write transaction fails at once
	// when another writer commits in between).
	if err := lockRow(ctx, tx, "registries", id); err != nil {
		if errors.Is(err, ErrNotFound) {
			return RegistryRow{}, ErrNotFound
		}
		return RegistryRow{}, fmt.Errorf("update registry: %w", err)
	}
	cur, err := scanRegistry(tx.QueryRowContext(ctx, `SELECT `+registryColumns+` FROM registries WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return RegistryRow{}, ErrNotFound
	}
	if err != nil {
		return RegistryRow{}, fmt.Errorf("update registry: %w", err)
	}
	next := cur
	if ch.Name != nil {
		next.Name = *ch.Name
	}
	if ch.Shared != nil {
		next.Shared = *ch.Shared
	}
	if ch.Address != nil {
		next.Address = *ch.Address
	}
	if ch.Username != nil {
		next.Username = *ch.Username
	}
	if reseal != nil {
		if next.Secret, err = reseal(next); err != nil {
			return RegistryRow{}, err
		}
	} else if cur.Address != next.Address || cur.Username != next.Username {
		return RegistryRow{}, ErrResealRequired
	}
	next.UpdatedAt = time.Now().UTC()
	_, err = tx.ExecContext(ctx, `UPDATE registries SET name = ?, address = ?, username = ?, secret = ?,
		shared = ?, updated_at = ? WHERE id = ?`,
		next.Name, next.Address, next.Username, next.Secret, next.Shared, formatTime(next.UpdatedAt), id)
	if isUniqueViolation(err) {
		return RegistryRow{}, ErrConflict
	}
	if err != nil {
		return RegistryRow{}, fmt.Errorf("update registry: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return RegistryRow{}, fmt.Errorf("update registry: %w", err)
	}
	return next, nil
}

// ListRegistries returns every registry by name.
func (s *Store) ListRegistries(ctx context.Context) ([]RegistryRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+registryColumns+` FROM registries ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, fmt.Errorf("list registries: %w", err)
	}
	defer rows.Close()
	out := []RegistryRow{}
	for rows.Next() {
		r, err := scanRegistry(rows)
		if err != nil {
			return nil, fmt.Errorf("list registries: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RegistryByID returns one registry or ErrNotFound.
func (s *Store) RegistryByID(ctx context.Context, id int64) (RegistryRow, error) {
	return s.queryRegistry(ctx, `WHERE id = ?`, id)
}

// RegistryByAddress returns the registry saved for a normalised address
// (one login per address) or ErrNotFound.
func (s *Store) RegistryByAddress(ctx context.Context, addr string) (RegistryRow, error) {
	return s.queryRegistry(ctx, `WHERE address = ?`, addr)
}

func (s *Store) queryRegistry(ctx context.Context, where string, args ...any) (RegistryRow, error) {
	r, err := scanRegistry(s.db.QueryRowContext(ctx, `SELECT `+registryColumns+` FROM registries `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return RegistryRow{}, ErrNotFound
	}
	if err != nil {
		return RegistryRow{}, fmt.Errorf("query registry: %w", err)
	}
	return r, nil
}

// DeleteRegistry deletes a registry; ErrNotFound for an unknown id.
func (s *Store) DeleteRegistry(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM registries WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete registry: %w", err)
	}
	return oneRow(res)
}
