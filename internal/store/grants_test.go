package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func b3AddSession(t *testing.T, s *Store, userID int64, hash byte) {
	t.Helper()
	if err := s.CreateSession(context.Background(), Session{TokenHash: []byte{hash}, UserID: userID, CSRFToken: "c",
		ExpiresAt: time.Now().Add(time.Hour), LastSeenAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func b3HasSession(t *testing.T, s *Store, hash byte) bool {
	t.Helper()
	_, err := s.SessionByTokenHash(context.Background(), []byte{hash})
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

func TestListVersion(t *testing.T) {
	if ListVersion([]string{}) == ListVersion([]string{"local"}) {
		t.Fatal("empty and one host share a version")
	}
	if ListVersion([]int64{1, 2}) != ListVersion([]int64{1, 2}) || ListVersion([]int64{1, 2}) == ListVersion([]int64{12}) {
		t.Fatal("version not a function of the list")
	}
}

func TestReplacementsRefuseStaleVersion(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := mustUser(t, s, "a", false)
	b := mustUser(t, s, "b", false)
	team, _ := s.CreateTeam(ctx, "ops")
	if err := s.SetTeamMembers(ctx, team.ID, []int64{a.ID, b.ID}, ListVersion([]int64{})); err != nil {
		t.Fatal(err)
	}
	seen := ListVersion([]int64{a.ID, b.ID})
	// Another admin removes b.
	if err := s.SetTeamMember(ctx, team.ID, b.ID, false); err != nil {
		t.Fatal(err)
	}
	// A stale editor re-sending the old list is refused and changes nothing.
	if err := s.SetTeamMembers(ctx, team.ID, []int64{a.ID, b.ID}, seen); !errors.Is(err, ErrStale) {
		t.Fatalf("stale members: %v", err)
	}
	if got, _ := s.TeamByID(ctx, team.ID); len(got.MemberIDs) != 1 {
		t.Fatalf("stale write applied: %v", got.MemberIDs)
	}
	if err := s.SetTeamHosts(ctx, team.ID, []string{"local"}, ListVersion([]string{"x"})); !errors.Is(err, ErrStale) {
		t.Fatalf("stale team hosts: %v", err)
	}
	if err := s.SetTeamHosts(ctx, team.ID, []string{"local"}, ListVersion([]string{})); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserHosts(ctx, a.ID, []string{"local"}, ListVersion([]string{"local"})); !errors.Is(err, ErrStale) {
		t.Fatalf("stale user hosts: %v", err)
	}
	if err := s.SetUserHosts(ctx, a.ID, []string{"local"}, ListVersion([]string{})); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.UserListingByID(ctx, a.ID); len(got.HostIDs) != 1 {
		t.Fatalf("hosts %v", got.HostIDs)
	}
}

func TestSetTeamMemberIdempotent(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := mustUser(t, s, "a", false)
	b := mustUser(t, s, "b", false)
	team, _ := s.CreateTeam(ctx, "ops")
	for range 2 {
		if err := s.SetTeamMember(ctx, team.ID, a.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetTeamMember(ctx, team.ID, b.ID, true); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.SetTeamMember(ctx, team.ID, a.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := s.TeamByID(ctx, team.ID); len(got.MemberIDs) != 1 || got.MemberIDs[0] != b.ID {
		t.Fatalf("members %v", got.MemberIDs)
	}
	if err := s.SetTeamMember(ctx, 999, a.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown team: %v", err)
	}
	var unknown *UnknownIDError
	if err := s.SetTeamMember(ctx, team.ID, 999, true); !errors.As(err, &unknown) || unknown.Kind != "user" {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestRevocationsAreAtomic(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	mustUser(t, s, "root", true)
	a := mustUser(t, s, "a", true)
	b := mustUser(t, s, "b", false)
	b3AddSession(t, s, a.ID, 1)
	b3AddSession(t, s, b.ID, 2)
	no, yes := false, true

	// "Demoting" a non-admin and promoting keep sessions.
	if err := s.UpdateUser(ctx, b.ID, nil, &no); err != nil || !b3HasSession(t, s, 2) {
		t.Fatalf("no-op demote: %v", err)
	}
	if err := s.UpdateUser(ctx, b.ID, nil, &yes); err != nil || !b3HasSession(t, s, 2) {
		t.Fatalf("promote: %v", err)
	}
	// Demoting ends the sessions in the same transaction.
	if err := s.UpdateUser(ctx, a.ID, nil, &no); err != nil || b3HasSession(t, s, 1) {
		t.Fatalf("demote: %v", err)
	}
	// A demotion rolled back by a taken name keeps them.
	taken := "root"
	if err := s.UpdateUser(ctx, b.ID, &taken, &no); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict: %v", err)
	}
	if !b3HasSession(t, s, 2) {
		t.Fatal("sessions ended by a rolled-back demotion")
	}

	b3AddSession(t, s, b.ID, 3)
	if err := s.SetPasswordRevokeSessions(ctx, b.ID, "new", true); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.UserByID(ctx, b.ID); u.PasswordHash != "new" || !u.MustChangePassword || b3HasSession(t, s, 2) || b3HasSession(t, s, 3) {
		t.Fatalf("password reset: %+v", u)
	}
	if err := s.SetPasswordRevokeSessions(ctx, 999, "x", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}

	b3AddSession(t, s, b.ID, 4)
	if err := s.DisableTOTP(ctx, b.ID, true); err != nil || b3HasSession(t, s, 4) {
		t.Fatalf("2FA reset kept the session: %v", err)
	}
}
