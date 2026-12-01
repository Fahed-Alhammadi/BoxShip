package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Host kinds.
const (
	HostKindLocal = "local"
	HostKindAgent = "agent"
)

// LocalHostID is the id of the host the server runs on (created by
// migration 0002, never deleted).
const LocalHostID = "local"

// HostRow is one row of the hosts table. Agent fields are empty for the
// local host and for agents that never connected.
type HostRow struct {
	ID, Name, Kind     string
	CreatedAt          time.Time
	JoinTokenExpiresAt *time.Time // a join token is outstanding until then
	HasKey             bool       // an agent key is pinned
	AgentPublicKey     []byte
	AgentVersion       string
	AgentHostname      string
	FirstAddr          string
	LastAddr           string
	LastError          string
	EnrolledAt         *time.Time
	LastSeenAt         *time.Time
}

const hostColumns = `id, name, kind, created_at, join_token_expires_at, agent_public_key,
	agent_enrolled_at, agent_version, agent_hostname, first_addr, last_addr, last_seen_at, last_error`

func scanHost(sc interface{ Scan(...any) error }) (HostRow, error) {
	var h HostRow
	var created string
	var tokenExp, enrolled, version, hostname, first, last, seen, lastErr sql.NullString
	if err := sc.Scan(&h.ID, &h.Name, &h.Kind, &created, &tokenExp, &h.AgentPublicKey,
		&enrolled, &version, &hostname, &first, &last, &seen, &lastErr); err != nil {
		return HostRow{}, err
	}
	var err error
	if h.CreatedAt, err = parseTime(created); err != nil {
		return HostRow{}, err
	}
	for _, p := range []struct {
		src sql.NullString
		dst **time.Time
	}{{tokenExp, &h.JoinTokenExpiresAt}, {enrolled, &h.EnrolledAt}, {seen, &h.LastSeenAt}} {
		if p.src.Valid {
			t, err := parseTime(p.src.String)
			if err != nil {
				return HostRow{}, err
			}
			*p.dst = &t
		}
	}
	h.HasKey = len(h.AgentPublicKey) > 0
	h.AgentVersion, h.AgentHostname = version.String, hostname.String
	h.FirstAddr, h.LastAddr, h.LastError = first.String, last.String, lastErr.String
	return h, nil
}

// ListHosts returns every host, the local host first, then by name.
func (s *Store) ListHosts(ctx context.Context) ([]HostRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+hostColumns+` FROM hosts ORDER BY kind = 'local' DESC, name COLLATE NOCASE, id`)
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	defer rows.Close()
	var out []HostRow
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, fmt.Errorf("list hosts: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// HostByID returns one host or ErrNotFound.
func (s *Store) HostByID(ctx context.Context, id string) (HostRow, error) {
	return s.queryHost(ctx, `WHERE id = ?`, id)
}

func (s *Store) queryHost(ctx context.Context, where string, args ...any) (HostRow, error) {
	h, err := scanHost(s.db.QueryRowContext(ctx, `SELECT `+hostColumns+` FROM hosts `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return HostRow{}, ErrNotFound
	}
	if err != nil {
		return HostRow{}, fmt.Errorf("query host: %w", err)
	}
	return h, nil
}

// CreateHost adds an agent host. A name in use (case-insensitive) or an id
// in use returns ErrConflict.
func (s *Store) CreateHost(ctx context.Context, id, name string) (HostRow, error) {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO hosts (id, name, kind, created_at) VALUES (?, ?, 'agent', ?)`, id, name, formatTime(now))
	if isUniqueViolation(err) || isPrimaryKeyViolation(err) {
		return HostRow{}, ErrConflict
	}
	if err != nil {
		return HostRow{}, fmt.Errorf("create host: %w", err)
	}
	return s.HostByID(ctx, id)
}

// RenameHost renames a host (the local host too). ErrNotFound for an
// unknown id, ErrConflict when the name is taken by another host.
func (s *Store) RenameHost(ctx context.Context, id, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE hosts SET name = ? WHERE id = ?`, name, id)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return fmt.Errorf("rename host: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteHost removes an agent host and its grants. The local host cannot be
// removed (ErrConflict); an unknown id returns ErrNotFound.
func (s *Store) DeleteHost(ctx context.Context, id string) error {
	if id == LocalHostID {
		return ErrConflict
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM hosts WHERE id = ? AND kind = 'agent'`, id)
	if err != nil {
		return fmt.Errorf("delete host: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// sqlitePrimaryKeyViolation is SQLITE_CONSTRAINT_PRIMARYKEY.
const sqlitePrimaryKeyViolation = 1555

func isPrimaryKeyViolation(err error) bool { return sqliteCode(err) == sqlitePrimaryKeyViolation }
