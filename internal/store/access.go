package store

import (
	"context"
	"fmt"
)

// Host access for non-admin users: a user may use a host granted to them
// directly (host_users) or to a team they belong to (host_teams). Admins may
// use every host; that rule lives in the server (server.canUseHost).

// AccessibleHostIDs returns the ids of the hosts userID may use through a
// direct grant or a team, sorted.
func (s *Store) AccessibleHostIDs(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT host_id FROM host_users WHERE user_id = ?
		UNION
		SELECT ht.host_id FROM host_teams ht JOIN team_members tm ON tm.team_id = ht.team_id
		WHERE tm.user_id = ?
		ORDER BY 1`, userID, userID)
	if err != nil {
		return nil, fmt.Errorf("accessible hosts: %w", err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("accessible hosts: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// CanAccessHost reports whether userID may use hostID through a direct grant
// or a team (one indexed query).
func (s *Store) CanAccessHost(ctx context.Context, userID int64, hostID string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM host_users WHERE host_id = ? AND user_id = ?)
		    OR EXISTS (SELECT 1 FROM host_teams ht JOIN team_members tm ON tm.team_id = ht.team_id
		               WHERE ht.host_id = ? AND tm.user_id = ?)`,
		hostID, userID, hostID, userID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check host access: %w", err)
	}
	return ok, nil
}
