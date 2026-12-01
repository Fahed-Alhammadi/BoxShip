package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Agent enrolment and connection records of the hosts table (Milestone 3).
//
// A join token is stored only as its SHA-256 hash, is single use (cleared in
// the same transaction that pins the agent's key) and expires. A host has at
// most one pinned key; issuing a new token revokes it.

// SetJoinToken stores a new join token (its hash) for an agent host and
// revokes the pinned agent key: the host waits for an agent to enrol again.
// The first address and the last error are cleared with the key, so the
// host card shows the next enrolment as new. ErrNotFound for an unknown id
// or the local host.
func (s *Store) SetJoinToken(ctx context.Context, hostID string, hash []byte, expires time.Time) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE hosts SET join_token_hash = ?, join_token_expires_at = ?,
		       agent_public_key = NULL, agent_enrolled_at = NULL, first_addr = NULL, last_error = NULL
		WHERE id = ? AND kind = 'agent'`, hash, formatTime(expires), hostID)
	if isUniqueViolation(err) {
		// Two tokens with the same hash: only with a broken random source.
		return ErrConflict
	}
	if err != nil {
		return fmt.Errorf("set join token: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// EnrolAgent pins pub as the agent key of the host whose join token hashes
// to tokenHash, and clears the token, in one transaction. The token must
// exist, be unexpired at now, and the host must have no key yet; otherwise
// ErrNotFound. A key already pinned for another host returns ErrConflict.
func (s *Store) EnrolAgent(ctx context.Context, tokenHash, pub []byte, now time.Time) (HostRow, error) {
	if len(tokenHash) == 0 || len(pub) == 0 {
		return HostRow{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return HostRow{}, fmt.Errorf("enrol agent: %w", err)
	}
	defer tx.Rollback()
	var id string
	// One guarded UPDATE: two agents racing with the same token cannot both
	// match, because the first clears join_token_hash.
	err = tx.QueryRowContext(ctx, `
		UPDATE hosts SET agent_public_key = ?, agent_enrolled_at = ?,
		       join_token_hash = NULL, join_token_expires_at = NULL, last_error = NULL
		WHERE join_token_hash = ? AND kind = 'agent' AND agent_public_key IS NULL
		  AND join_token_expires_at > ?
		RETURNING id`, pub, formatTime(now), tokenHash, formatTime(now)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return HostRow{}, ErrNotFound
	}
	if isUniqueViolation(err) {
		return HostRow{}, ErrConflict
	}
	if err != nil {
		return HostRow{}, fmt.Errorf("enrol agent: %w", err)
	}
	h, err := scanHost(tx.QueryRowContext(ctx, `SELECT `+hostColumns+` FROM hosts WHERE id = ?`, id))
	if err != nil {
		return HostRow{}, fmt.Errorf("enrol agent: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return HostRow{}, fmt.Errorf("enrol agent: %w", err)
	}
	return h, nil
}

// HostByAgentKey returns the agent host whose pinned key is pub, or
// ErrNotFound.
func (s *Store) HostByAgentKey(ctx context.Context, pub []byte) (HostRow, error) {
	if len(pub) == 0 {
		return HostRow{}, ErrNotFound
	}
	return s.queryHost(ctx, `WHERE agent_public_key = ? AND kind = 'agent'`, pub)
}

// HostByJoinToken returns the agent host with an outstanding join token
// hashing to tokenHash (expired or not), or ErrNotFound. It only lets a
// refusal be recorded on the right host card; EnrolAgent decides.
func (s *Store) HostByJoinToken(ctx context.Context, tokenHash []byte) (HostRow, error) {
	if len(tokenHash) == 0 {
		return HostRow{}, ErrNotFound
	}
	return s.queryHost(ctx, `WHERE join_token_hash = ? AND kind = 'agent'`, tokenHash)
}

// RecordAgentConnect records an accepted agent connection: its version,
// hostname and address (the first address only once per enrolment), the
// time, and clears the last error.
func (s *Store) RecordAgentConnect(ctx context.Context, hostID, version, hostname, addr string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE hosts SET agent_version = ?, agent_hostname = ?, first_addr = COALESCE(first_addr, ?),
		       last_addr = ?, last_seen_at = ?, last_error = NULL
		WHERE id = ? AND kind = 'agent'`,
		version, agentNullable(hostname), addr, addr, formatTime(now), hostID)
	if err != nil {
		return fmt.Errorf("record agent connect: %w", err)
	}
	return nil
}

// RecordAgentSeen records that the host's agent was last seen at now, with
// lastErr as the reason it is not connected ("" clears it).
func (s *Store) RecordAgentSeen(ctx context.Context, hostID string, now time.Time, lastErr string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE hosts SET last_seen_at = ?, last_error = ? WHERE id = ? AND kind = 'agent'`,
		formatTime(now), agentNullable(lastErr), hostID)
	if err != nil {
		return fmt.Errorf("record agent seen: %w", err)
	}
	return nil
}

// HostAccessUser is a user granted a host directly.
type HostAccessUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

// HostAccessTeam is a team granted a host, with its members.
type HostAccessTeam struct {
	ID      int64            `json:"id"`
	Name    string           `json:"name"`
	Members []HostAccessUser `json:"members"`
}

// HostAccess lists who was granted hostID: users directly and teams (with
// their members), each sorted by name. Admins, who may use every host, are
// not listed.
func (s *Store) HostAccess(ctx context.Context, hostID string) ([]HostAccessUser, []HostAccessTeam, error) {
	users := []HostAccessUser{}
	rows, err := s.db.QueryContext(ctx, `
		SELECT u.id, u.username FROM host_users hu JOIN users u ON u.id = hu.user_id
		WHERE hu.host_id = ? ORDER BY u.username COLLATE NOCASE, u.id`, hostID)
	if err != nil {
		return nil, nil, fmt.Errorf("host access: %w", err)
	}
	for rows.Next() {
		var u HostAccessUser
		if err := rows.Scan(&u.ID, &u.Username); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("host access: %w", err)
		}
		users = append(users, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("host access: %w", err)
	}

	teams := []HostAccessTeam{}
	byID := map[int64]int{}
	rows, err = s.db.QueryContext(ctx, `
		SELECT t.id, t.name, u.id, u.username
		FROM host_teams ht JOIN teams t ON t.id = ht.team_id
		LEFT JOIN team_members tm ON tm.team_id = t.id
		LEFT JOIN users u ON u.id = tm.user_id
		WHERE ht.host_id = ?
		ORDER BY t.name COLLATE NOCASE, t.id, u.username COLLATE NOCASE, u.id`, hostID)
	if err != nil {
		return nil, nil, fmt.Errorf("host access: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			tid   int64
			tname string
			uid   sql.NullInt64
			uname sql.NullString
		)
		if err := rows.Scan(&tid, &tname, &uid, &uname); err != nil {
			return nil, nil, fmt.Errorf("host access: %w", err)
		}
		i, ok := byID[tid]
		if !ok {
			i = len(teams)
			byID[tid] = i
			teams = append(teams, HostAccessTeam{ID: tid, Name: tname, Members: []HostAccessUser{}})
		}
		if uid.Valid {
			teams[i].Members = append(teams[i].Members, HostAccessUser{ID: uid.Int64, Username: uname.String})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("host access: %w", err)
	}
	return users, teams, nil
}

func agentNullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
