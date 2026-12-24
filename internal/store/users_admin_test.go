package store

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestCreateUserWithProfileMustChange(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u, err := s.CreateUserWithProfile(ctx, "Carol", "hash", false, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !u.MustChangePassword || u.IsAdmin {
		t.Fatalf("returned %+v", u)
	}
	got, err := s.UserByID(ctx, u.ID)
	if err != nil || !got.MustChangePassword || got.Username != "Carol" {
		t.Fatalf("stored %+v %v", got, err)
	}
	if _, err := s.CreateUserWithProfile(ctx, "carol", "hash", true, "", "", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate (case-insensitive): %v", err)
	}
}

func TestListUsersWithTeamsAndHosts(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	admin := mustUser(t, s, "zed", true)
	u := mustUser(t, s, "Amy", false)
	if _, err := s.CreateHost(ctx, "aaaaaaaaaaaa", "nas"); err != nil {
		t.Fatal(err)
	}
	t1 := addTeam(t, s, "ops")
	t2 := addTeam(t, s, "dev")
	mustExec(t, s, `INSERT INTO team_members VALUES (?, ?), (?, ?)`, t1, u.ID, t2, u.ID)
	mustExec(t, s, `INSERT INTO host_users VALUES ('local', ?), ('aaaaaaaaaaaa', ?)`, u.ID, u.ID)
	mustExec(t, s, `UPDATE users SET totp_secret = x'01' WHERE id = ?`, u.ID)

	list, err := s.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Username != "Amy" || list[1].ID != admin.ID {
		t.Fatalf("order by name: %+v", list)
	}
	amy := list[0]
	if !slices.Equal(amy.TeamIDs, []int64{t1, t2}) || !slices.Equal(amy.HostIDs, []string{"aaaaaaaaaaaa", "local"}) {
		t.Fatalf("amy teams %v hosts %v", amy.TeamIDs, amy.HostIDs)
	}
	if !amy.TwoFactorEnabled || amy.CreatedAt.IsZero() {
		t.Fatalf("amy flags %+v", amy)
	}
	if list[1].TeamIDs == nil || list[1].HostIDs == nil || len(list[1].TeamIDs) != 0 {
		t.Fatalf("empty lists must be non-nil: %+v", list[1])
	}

	one, err := s.UserListingByID(ctx, u.ID)
	if err != nil || one.Username != "Amy" || len(one.TeamIDs) != 2 {
		t.Fatalf("by id %+v %v", one, err)
	}
	if _, err := s.UserListingByID(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestUpdateUserRenames(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	rename := func(id int64, name string) error { return s.UpdateUser(ctx, id, &name, nil) }
	a := mustUser(t, s, "a", true)
	mustUser(t, s, "b", false)
	if err := rename(a.ID, "A2"); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.UserByID(ctx, a.ID); u.Username != "A2" {
		t.Fatalf("name %q", u.Username)
	}
	if err := rename(a.ID, "B"); !errors.Is(err, ErrConflict) {
		t.Fatalf("taken: %v", err)
	}
	// Changing only the case of one's own name is fine.
	if err := rename(a.ID, "a2"); err != nil {
		t.Fatalf("case change: %v", err)
	}
	if err := rename(999, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestUpdateUserIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := mustUser(t, s, "a", true)
	b := mustUser(t, s, "b", false)
	name, no, yes := "renamed", false, true

	// Last admin: the role change is refused and the rename is not applied.
	if err := s.UpdateUser(ctx, a.ID, &name, &no); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last admin: %v", err)
	}
	if u, _ := s.UserByID(ctx, a.ID); u.Username != "a" || !u.IsAdmin {
		t.Fatalf("partial update: %+v", u)
	}
	// A taken name: the role change is not applied either.
	taken := "B"
	if err := s.UpdateUser(ctx, a.ID, &taken, &yes); !errors.Is(err, ErrConflict) {
		t.Fatalf("taken: %v", err)
	}
	if err := s.UpdateUser(ctx, b.ID, &name, &yes); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.UserByID(ctx, b.ID); u.Username != "renamed" || !u.IsAdmin {
		t.Fatalf("b %+v", u)
	}
	if err := s.UpdateUser(ctx, a.ID, nil, &no); err != nil {
		t.Fatalf("second admin may be demoted: %v", err)
	}
	if err := s.UpdateUser(ctx, 999, nil, &yes); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if err := s.UpdateUser(ctx, a.ID, nil, nil); err != nil {
		t.Fatalf("no-op: %v", err)
	}
}

// TestDisableTOTPAdminReset covers DisableTOTP as the admin reset uses it
// (endSessions true); TestTOTPLifecycle covers the self-service path.
func TestDisableTOTPAdminReset(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	other := mustUser(t, s, "o", false)
	for _, id := range []int64{u.ID, other.ID} {
		mustExec(t, s, `UPDATE users SET totp_secret = x'01', totp_pending = x'02', totp_last_step = 7 WHERE id = ?`, id)
		mustExec(t, s, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, x'01'), (?, x'02')`, id, id)
	}
	b3AddSession(t, s, u.ID, 1)
	b3AddSession(t, s, other.ID, 2)
	if err := s.DisableTOTP(ctx, u.ID, true); err != nil {
		t.Fatal(err)
	}
	if b3HasSession(t, s, 1) || !b3HasSession(t, s, 2) {
		t.Fatal("sessions: the user's must end, the other user's must stay")
	}
	got, _ := s.UserByID(ctx, u.ID)
	if got.TwoFactorEnabled {
		t.Fatal("still enabled")
	}
	var pending, step, codes int
	_ = s.db.QueryRow(`SELECT totp_pending IS NOT NULL, totp_last_step FROM users WHERE id = ?`, u.ID).Scan(&pending, &step)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM recovery_codes WHERE user_id = ?`, u.ID).Scan(&codes)
	if pending != 0 || step != 0 || codes != 0 {
		t.Fatalf("pending %d step %d codes %d", pending, step, codes)
	}
	if o, _ := s.UserByID(ctx, other.ID); !o.TwoFactorEnabled {
		t.Fatal("other user's 2FA changed")
	}
	if n, _ := s.RecoveryCodesLeft(ctx, other.ID); n != 2 {
		t.Fatalf("other codes %d", n)
	}
	if err := s.DisableTOTP(ctx, 999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}
