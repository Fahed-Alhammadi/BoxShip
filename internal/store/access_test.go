package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// Grants and teams are written with SQL here; their store methods belong to
// the users-and-teams area (grants.go, teams.go).

func addTeam(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	res, err := s.db.Exec(`INSERT INTO teams (name, created_at) VALUES (?, ?)`, name, formatTime(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func canAccess(t *testing.T, s *Store, userID int64, hostID string) bool {
	t.Helper()
	ok, err := s.CanAccessHost(context.Background(), userID, hostID)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestAccessDirectAndTeam(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	other := mustUser(t, s, "o", false)
	for _, id := range []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc"} {
		if _, err := s.CreateHost(ctx, id, "h-"+id[:1]); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := s.AccessibleHostIDs(ctx, u.ID); err != nil || len(ids) != 0 {
		t.Fatalf("no grants: %v %v", ids, err)
	}
	mustExec(t, s, `INSERT INTO host_users VALUES ('bbbbbbbbbbbb', ?)`, u.ID)
	team := addTeam(t, s, "ops")
	mustExec(t, s, `INSERT INTO team_members VALUES (?, ?)`, team, u.ID)
	mustExec(t, s, `INSERT INTO host_teams VALUES ('local', ?), ('bbbbbbbbbbbb', ?)`, team, team)

	ids, err := s.AccessibleHostIDs(ctx, u.ID)
	if err != nil || !slices.Equal(ids, []string{"bbbbbbbbbbbb", "local"}) {
		t.Fatalf("ids %v %v", ids, err)
	}
	for host, want := range map[string]bool{"local": true, "bbbbbbbbbbbb": true, "aaaaaaaaaaaa": false, "cccccccccccc": false, "nope": false} {
		if got := canAccess(t, s, u.ID, host); got != want {
			t.Errorf("CanAccessHost(u, %s) = %v", host, got)
		}
	}
	if canAccess(t, s, other.ID, "local") || canAccess(t, s, other.ID, "bbbbbbbbbbbb") {
		t.Error("ungranted user has access")
	}
}

func TestAccessRevokedOnTeamRemoval(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	team := addTeam(t, s, "ops")
	mustExec(t, s, `INSERT INTO team_members VALUES (?, ?)`, team, u.ID)
	mustExec(t, s, `INSERT INTO host_teams VALUES ('local', ?)`, team)
	if !canAccess(t, s, u.ID, "local") {
		t.Fatal("no access through team")
	}
	mustExec(t, s, `DELETE FROM team_members WHERE team_id = ? AND user_id = ?`, team, u.ID)
	if canAccess(t, s, u.ID, "local") {
		t.Fatal("access kept after leaving the team")
	}
	mustExec(t, s, `INSERT INTO team_members VALUES (?, ?)`, team, u.ID)
	mustExec(t, s, `DELETE FROM teams WHERE id = ?`, team)
	if canAccess(t, s, u.ID, "local") {
		t.Fatal("access kept after the team was deleted")
	}
	// Removing a host removes its grants.
	if _, err := s.CreateHost(ctx, "aaaaaaaaaaaa", "a"); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, `INSERT INTO host_users VALUES ('aaaaaaaaaaaa', ?)`, u.ID)
	if err := s.DeleteHost(ctx, "aaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM host_users`).Scan(&n)
	if n != 0 {
		t.Fatalf("grants left: %d", n)
	}
}

func TestDeleteUserCascades(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	mustUser(t, s, "admin", true)
	u := mustUser(t, s, "u", false)
	team := addTeam(t, s, "ops")
	mustExec(t, s, `INSERT INTO team_members VALUES (?, ?)`, team, u.ID)
	mustExec(t, s, `INSERT INTO host_users VALUES ('local', ?)`, u.ID)
	mustExec(t, s, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, x'01')`, u.ID)
	if err := s.CreateSession(ctx, Session{TokenHash: []byte{9}, UserID: u.ID, CSRFToken: "c",
		ExpiresAt: time.Now().Add(time.Hour), LastSeenAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByTokenHash(ctx, []byte{9}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session left: %v", err)
	}
	for _, table := range []string{"team_members", "host_users", "recovery_codes"} {
		var n int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n)
		if n != 0 {
			t.Errorf("%s rows left: %d", table, n)
		}
	}
	var teams int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM teams`).Scan(&teams)
	if teams != 1 {
		t.Error("team deleted with its member")
	}
}

func TestDeleteUserSessionsExcept(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	o := mustUser(t, s, "o", false)
	for i, uid := range []int64{u.ID, u.ID, u.ID, o.ID} {
		if err := s.CreateSession(ctx, Session{TokenHash: []byte{byte(i + 1)}, UserID: uid, CSRFToken: "c",
			ExpiresAt: time.Now().Add(time.Hour), LastSeenAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteUserSessions(ctx, u.ID, []byte{2}); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{false, true, false, true} {
		_, err := s.SessionByTokenHash(ctx, []byte{byte(i + 1)})
		if (err == nil) != want {
			t.Errorf("session %d present=%v want %v", i+1, err == nil, want)
		}
	}
	if err := s.DeleteUserSessions(ctx, u.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByTokenHash(ctx, []byte{2}); !errors.Is(err, ErrNotFound) {
		t.Fatal("nil except kept a session")
	}
}
