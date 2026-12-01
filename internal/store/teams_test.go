package store

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestTeamsCRUD(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	ops, err := s.CreateTeam(ctx, "Ops")
	if err != nil {
		t.Fatal(err)
	}
	if ops.ID == 0 || ops.Name != "Ops" || ops.CreatedAt.IsZero() || ops.MemberIDs == nil || ops.HostIDs == nil {
		t.Fatalf("created %+v", ops)
	}
	if _, err := s.CreateTeam(ctx, "ops"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	dev, err := s.CreateTeam(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.ListTeams(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "dev" || list[1].Name != "Ops" {
		t.Fatalf("list %+v %v", list, err)
	}
	if err := s.RenameTeam(ctx, dev.ID, "OPS"); !errors.Is(err, ErrConflict) {
		t.Fatalf("rename taken: %v", err)
	}
	if err := s.RenameTeam(ctx, dev.ID, "developers"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.TeamByID(ctx, dev.ID); got.Name != "developers" {
		t.Fatalf("renamed %+v", got)
	}
	if err := s.RenameTeam(ctx, 999, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rename unknown: %v", err)
	}
	if err := s.DeleteTeam(ctx, dev.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TeamByID(ctx, dev.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	if err := s.DeleteTeam(ctx, dev.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestSetTeamMembersAndHosts(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := mustUser(t, s, "a", false)
	b := mustUser(t, s, "b", false)
	if _, err := s.CreateHost(ctx, "aaaaaaaaaaaa", "nas"); err != nil {
		t.Fatal(err)
	}
	team, _ := s.CreateTeam(ctx, "ops")

	if err := s.SetTeamMembers(ctx, team.ID, []int64{b.ID, a.ID, a.ID}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTeamHosts(ctx, team.ID, []string{"local", "aaaaaaaaaaaa"}, ""); err != nil {
		t.Fatal(err)
	}
	got, _ := s.TeamByID(ctx, team.ID)
	if !slices.Equal(got.MemberIDs, []int64{a.ID, b.ID}) || !slices.Equal(got.HostIDs, []string{"aaaaaaaaaaaa", "local"}) {
		t.Fatalf("team %+v", got)
	}
	if !canAccess(t, s, a.ID, "aaaaaaaaaaaa") {
		t.Fatal("member has no access")
	}

	// Unknown ids: nothing changes; the error names the first unknown id.
	err := s.SetTeamMembers(ctx, team.ID, []int64{a.ID, 777, 888}, "")
	var unknown *UnknownIDError
	if !errors.As(err, &unknown) || unknown.Kind != "user" || unknown.ID != "777" {
		t.Fatalf("unknown member: %v", err)
	}
	err = s.SetTeamHosts(ctx, team.ID, []string{"local", "bbbbbbbbbbbb"}, "")
	if !errors.As(err, &unknown) || unknown.Kind != "host" || unknown.ID != "bbbbbbbbbbbb" {
		t.Fatalf("unknown host: %v", err)
	}
	got, _ = s.TeamByID(ctx, team.ID)
	if len(got.MemberIDs) != 2 || len(got.HostIDs) != 2 {
		t.Fatalf("changed after a failed replace: %+v", got)
	}

	// Replace with fewer; empty clears.
	if err := s.SetTeamMembers(ctx, team.ID, []int64{b.ID}, ""); err != nil {
		t.Fatal(err)
	}
	if canAccess(t, s, a.ID, "local") || !canAccess(t, s, b.ID, "local") {
		t.Fatal("membership not replaced")
	}
	if err := s.SetTeamHosts(ctx, team.ID, nil, ""); err != nil {
		t.Fatal(err)
	}
	if canAccess(t, s, b.ID, "local") {
		t.Fatal("hosts not cleared")
	}
	if err := s.SetTeamMembers(ctx, 999, nil, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown team: %v", err)
	}
	if err := s.SetTeamHosts(ctx, 999, nil, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown team hosts: %v", err)
	}
}

func TestDeleteTeamRemovesGrants(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	team, _ := s.CreateTeam(ctx, "ops")
	if err := s.SetTeamMembers(ctx, team.ID, []int64{u.ID}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTeamHosts(ctx, team.ID, []string{"local"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTeam(ctx, team.ID); err != nil {
		t.Fatal(err)
	}
	if canAccess(t, s, u.ID, "local") {
		t.Fatal("access kept")
	}
	for _, table := range []string{"team_members", "host_teams"} {
		var n int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n)
		if n != 0 {
			t.Fatalf("%s rows left: %d", table, n)
		}
	}
}

func TestSetUserHosts(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	if _, err := s.CreateHost(ctx, "aaaaaaaaaaaa", "nas"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserHosts(ctx, u.ID, []string{"local", "aaaaaaaaaaaa", "local"}, ""); err != nil {
		t.Fatal(err)
	}
	if ids, _ := s.AccessibleHostIDs(ctx, u.ID); !slices.Equal(ids, []string{"aaaaaaaaaaaa", "local"}) {
		t.Fatalf("ids %v", ids)
	}
	err := s.SetUserHosts(ctx, u.ID, []string{"cccccccccccc"}, "")
	var unknown *UnknownIDError
	if !errors.As(err, &unknown) || unknown.ID != "cccccccccccc" || unknown.Error() != `unknown host "cccccccccccc"` {
		t.Fatalf("unknown host: %v", err)
	}
	if ids, _ := s.AccessibleHostIDs(ctx, u.ID); len(ids) != 2 {
		t.Fatalf("changed after failure: %v", ids)
	}
	if err := s.SetUserHosts(ctx, u.ID, []string{"aaaaaaaaaaaa"}, ""); err != nil {
		t.Fatal(err)
	}
	if canAccess(t, s, u.ID, "local") {
		t.Fatal("not replaced")
	}
	if err := s.SetUserHosts(ctx, 999, nil, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

// A deleted team's ID is never handed to a new team: grants or audit
// records that still name the old ID must not point at a different team.
func TestDeletedTeamIDNotReused(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if _, err := s.CreateTeam(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	last, err := s.CreateTeam(ctx, "last")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTeam(ctx, last.ID); err != nil {
		t.Fatal(err)
	}
	next, err := s.CreateTeam(ctx, "next")
	if err != nil {
		t.Fatal(err)
	}
	if next.ID <= last.ID {
		t.Fatalf("new team got id %d, deleted team had %d", next.ID, last.ID)
	}
}
