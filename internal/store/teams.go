package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Team is a named group of users; hosts granted to a team may be used by
// every member.
type Team struct {
	ID        int64
	Name      string
	CreatedAt time.Time
	MemberIDs []int64  // sorted, never nil
	HostIDs   []string // sorted, never nil
}

// CreateTeam adds a team. A name in use (case-insensitive) returns ErrConflict.
func (s *Store) CreateTeam(ctx context.Context, name string) (Team, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO teams (name, created_at) VALUES (?, ?)`, name, formatTime(time.Now()))
	if isUniqueViolation(err) {
		return Team{}, ErrConflict
	}
	if err != nil {
		return Team{}, fmt.Errorf("create team: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Team{}, fmt.Errorf("create team: %w", err)
	}
	return s.TeamByID(ctx, id)
}

// RenameTeam renames a team: ErrNotFound for an unknown id, ErrConflict
// when another team has the name.
func (s *Store) RenameTeam(ctx context.Context, id int64, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE teams SET name = ? WHERE id = ?`, name, id)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return fmt.Errorf("rename team: %w", err)
	}
	return oneRow(res)
}

// DeleteTeam deletes a team with its memberships and host grants
// (ON DELETE CASCADE). An unknown id returns ErrNotFound.
func (s *Store) DeleteTeam(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM teams WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete team: %w", err)
	}
	return oneRow(res)
}

// oneRow maps "no row changed" to ErrNotFound.
func oneRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListTeams returns every team by name, with members and hosts.
func (s *Store) ListTeams(ctx context.Context) ([]Team, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, created_at FROM teams ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, fmt.Errorf("list teams: %w", err)
	}
	teams := []Team{}
	index := map[int64]int{}
	for rows.Next() {
		t, err := scanTeam(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("list teams: %w", err)
		}
		index[t.ID] = len(teams)
		teams = append(teams, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list teams: %w", err)
	}
	if err := s.fillTeams(ctx, teams, index, ""); err != nil {
		return nil, fmt.Errorf("list teams: %w", err)
	}
	return teams, nil
}

// TeamByID returns one team with members and hosts, or ErrNotFound.
func (s *Store) TeamByID(ctx context.Context, id int64) (Team, error) {
	t, err := scanTeam(s.db.QueryRowContext(ctx, `SELECT id, name, created_at FROM teams WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("query team: %w", err)
	}
	teams := []Team{t}
	if err := s.fillTeams(ctx, teams, map[int64]int{t.ID: 0}, ` WHERE team_id = ?`, id); err != nil {
		return Team{}, fmt.Errorf("query team: %w", err)
	}
	return teams[0], nil
}

func scanTeam(sc interface{ Scan(...any) error }) (Team, error) {
	t := Team{MemberIDs: []int64{}, HostIDs: []string{}}
	var created string
	if err := sc.Scan(&t.ID, &t.Name, &created); err != nil {
		return Team{}, err
	}
	var err error
	t.CreatedAt, err = parseTime(created)
	return t, err
}

// fillTeams adds member and host ids to teams (index: team id → position).
func (s *Store) fillTeams(ctx context.Context, teams []Team, index map[int64]int, where string, args ...any) error {
	members, err := s.db.QueryContext(ctx, `SELECT team_id, user_id FROM team_members`+where+` ORDER BY team_id, user_id`, args...)
	if err != nil {
		return err
	}
	for members.Next() {
		var tid, uid int64
		if err := members.Scan(&tid, &uid); err != nil {
			members.Close()
			return err
		}
		if i, ok := index[tid]; ok {
			teams[i].MemberIDs = append(teams[i].MemberIDs, uid)
		}
	}
	members.Close()
	if err := members.Err(); err != nil {
		return err
	}
	grants, err := s.db.QueryContext(ctx, `SELECT team_id, host_id FROM host_teams`+where+` ORDER BY team_id, host_id`, args...)
	if err != nil {
		return err
	}
	defer grants.Close()
	for grants.Next() {
		var tid int64
		var hid string
		if err := grants.Scan(&tid, &hid); err != nil {
			return err
		}
		if i, ok := index[tid]; ok {
			teams[i].HostIDs = append(teams[i].HostIDs, hid)
		}
	}
	return grants.Err()
}

// SetTeamMembers replaces a team's members in one transaction. version is
// the ListVersion of the members the caller saw ("" skips the check); a
// different current list returns ErrStale. An unknown team returns
// ErrNotFound; an unknown user returns *UnknownIDError. On any error
// nothing changes.
func (s *Store) SetTeamMembers(ctx context.Context, teamID int64, userIDs []int64, version string) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if err := lockRow(ctx, tx, "teams", teamID); err != nil {
			return err
		}
		if err := checkVersion[int64](ctx, tx,
			`SELECT user_id FROM team_members WHERE team_id = ? ORDER BY user_id`, teamID, version); err != nil {
			return err
		}
		for _, id := range userIDs {
			ok, err := rowExists(ctx, tx, `SELECT 1 FROM users WHERE id = ?`, id)
			if err != nil {
				return err
			}
			if !ok {
				return &UnknownIDError{Kind: "user", ID: idString(id)}
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM team_members WHERE team_id = ?`, teamID); err != nil {
			return err
		}
		for _, id := range uniqueInts(userIDs) {
			if _, err := tx.ExecContext(ctx, `INSERT INTO team_members VALUES (?, ?)`, teamID, id); err != nil {
				return err
			}
		}
		return nil
	})
	return wrapUnlessKnown(err, "set team members")
}

// SetTeamHosts replaces the hosts granted to a team in one transaction,
// with the same version check as SetTeamMembers. An unknown team returns
// ErrNotFound; an unknown host returns *UnknownIDError. On any error
// nothing changes.
func (s *Store) SetTeamHosts(ctx context.Context, teamID int64, hostIDs []string, version string) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if err := lockRow(ctx, tx, "teams", teamID); err != nil {
			return err
		}
		if err := checkVersion[string](ctx, tx,
			`SELECT host_id FROM host_teams WHERE team_id = ? ORDER BY host_id`, teamID, version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM host_teams WHERE team_id = ?`, teamID); err != nil {
			return err
		}
		return insertHostGrants(ctx, tx, "host_teams", teamID, hostIDs)
	})
	return wrapUnlessKnown(err, "set team hosts")
}

// SetTeamMember adds (member true) or removes one user from a team without
// touching the other members; doing it twice is the same as once. An
// unknown team returns ErrNotFound, an unknown user *UnknownIDError.
func (s *Store) SetTeamMember(ctx context.Context, teamID, userID int64, member bool) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if err := lockRow(ctx, tx, "teams", teamID); err != nil {
			return err
		}
		ok, err := rowExists(ctx, tx, `SELECT 1 FROM users WHERE id = ?`, userID)
		if err != nil {
			return err
		}
		if !ok {
			return &UnknownIDError{Kind: "user", ID: idString(userID)}
		}
		q := `DELETE FROM team_members WHERE team_id = ? AND user_id = ?`
		if member {
			q = `INSERT OR IGNORE INTO team_members VALUES (?, ?)`
		}
		_, err = tx.ExecContext(ctx, q, teamID, userID)
		return err
	})
	return wrapUnlessKnown(err, "set team member")
}
