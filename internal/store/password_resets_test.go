package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestUserProfile(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u, err := s.CreateUserWithProfile(ctx, "carol", "hash", true, "Carol", "Jones", "carol@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !u.MustChangePassword || u.FirstName != "Carol" || u.LastName != "Jones" || u.Email != "carol@example.com" || u.FullName() != "Carol Jones" {
		t.Fatalf("created %+v", u)
	}
	plain := mustUser(t, s, "dave", true)
	if plain.FirstName != "" || plain.Email != "" || plain.FullName() != "" {
		t.Fatalf("plain user %+v", plain)
	}

	now := time.Unix(1_800_000_000, 0)
	if err := s.CreatePasswordReset(ctx, u.ID, []byte("t1"), now, now.Add(time.Hour), 3); err != nil {
		t.Fatal(err)
	}
	// A name change keeps the links; nil fields stay as they are.
	last := "Smith"
	if err := s.SetUserProfile(ctx, u.ID, Profile{LastName: &last}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.UserByID(ctx, u.ID)
	if got.FirstName != "Carol" || got.LastName != "Smith" || got.Email != "carol@example.com" {
		t.Fatalf("after name change %+v", got)
	}
	if _, err := s.PasswordResetUser(ctx, []byte("t1"), now); err != nil {
		t.Fatalf("link lost by a name change: %v", err)
	}
	// The same email again is no change.
	same := "carol@example.com"
	if err := s.SetUserProfile(ctx, u.ID, Profile{Email: &same}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PasswordResetUser(ctx, []byte("t1"), now); err != nil {
		t.Fatalf("link lost by an unchanged email: %v", err)
	}
	// A new email drops them; "" clears a field.
	email, empty := "c@example.org", ""
	if err := s.SetUserProfile(ctx, u.ID, Profile{FirstName: &empty, Email: &email}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.UserByID(ctx, u.ID)
	if got.FirstName != "" || got.Email != email || got.FullName() != "Smith" {
		t.Fatalf("after email change %+v", got)
	}
	if _, err := s.PasswordResetUser(ctx, []byte("t1"), now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link survived an email change: %v", err)
	}
	if err := s.SetUserProfile(ctx, 999, Profile{Email: &email}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}

	// The listing carries the fields; only administrators with an address
	// get notifications, each address once.
	list, err := s.ListUsers(ctx)
	if err != nil || len(list) != 2 || list[0].Email != email {
		t.Fatalf("list %+v %v", list, err)
	}
	bob := mustUser(t, s, "bob", false)
	bobMail := "bob@example.com"
	if err := s.SetUserProfile(ctx, bob.ID, Profile{Email: &bobMail}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserProfile(ctx, plain.ID, Profile{Email: &email}); err != nil {
		t.Fatal(err)
	}
	emails, err := s.AdminEmails(ctx)
	if err != nil || !slices.Equal(emails, []string{email}) {
		t.Fatalf("admin emails %v %v", emails, err)
	}
}

func TestPasswordResets(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "amy", false)
	other := mustUser(t, s, "zed", true)
	mustExec(t, s, `UPDATE users SET must_change_password = 1 WHERE id = ?`, u.ID)
	now := time.Unix(1_800_000_000, 0)
	hour := now.Add(time.Hour)

	if err := s.CreatePasswordReset(ctx, 999, []byte("x"), now, hour, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	for _, tok := range []string{"a", "b", "c"} {
		if err := s.CreatePasswordReset(ctx, u.ID, []byte(tok), now, hour, 3); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreatePasswordReset(ctx, u.ID, []byte("d"), now, hour, 3); !errors.Is(err, ErrTooManyResets) {
		t.Fatalf("fourth link: %v", err)
	}
	// Another user has their own allowance.
	if err := s.CreatePasswordReset(ctx, other.ID, []byte("o"), now, hour, 3); err != nil {
		t.Fatal(err)
	}
	// Expired links do not count and are removed on the way.
	if err := s.CreatePasswordReset(ctx, u.ID, []byte("e"), hour, hour.Add(time.Hour), 3); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM password_resets WHERE user_id = ?`, u.ID); n != 1 {
		t.Fatalf("%d links after expiry, want 1", n)
	}

	// Lookup: unknown and expired tokens are not found.
	if got, err := s.PasswordResetUser(ctx, []byte("e"), hour); err != nil || got.ID != u.ID {
		t.Fatalf("lookup %+v %v", got, err)
	}
	if _, err := s.PasswordResetUser(ctx, []byte("nope"), hour); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown token: %v", err)
	}
	if _, err := s.PasswordResetUser(ctx, []byte("e"), hour.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired token: %v", err)
	}
	if _, err := s.UsePasswordReset(ctx, []byte("e"), hour.Add(time.Hour), "new"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("use of an expired token: %v", err)
	}

	// Use: sets the password, clears must-change, ends the sessions and
	// drops every link of the user; a second use fails.
	if err := s.CreatePasswordReset(ctx, u.ID, []byte("f"), hour, hour.Add(time.Hour), 3); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, `INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, last_seen_at) VALUES (x'aa', ?, 'csrf', '2099-01-01T00:00:00Z', '2099-01-01T00:00:00Z')`, u.ID)
	mustExec(t, s, `INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, last_seen_at) VALUES (x'bb', ?, 'csrf', '2099-01-01T00:00:00Z', '2099-01-01T00:00:00Z')`, other.ID)
	got, err := s.UsePasswordReset(ctx, []byte("e"), hour, "newhash")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != u.ID || got.PasswordHash != "newhash" || got.MustChangePassword {
		t.Fatalf("after use %+v", got)
	}
	if _, err := s.UsePasswordReset(ctx, []byte("e"), hour, "again"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second use: %v", err)
	}
	if _, err := s.UsePasswordReset(ctx, []byte("f"), hour, "again"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the user's other link survived: %v", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM sessions WHERE user_id = ?`, u.ID); n != 0 {
		t.Fatalf("%d sessions left", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM sessions`); n != 1 {
		t.Fatal("another user's session ended")
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM password_resets WHERE user_id = ?`, other.ID); n != 1 {
		t.Fatal("another user's link removed")
	}

	// Every other password change drops the links too.
	for i, change := range []func() error{
		func() error { return s.SetPassword(ctx, other.ID, "p1", false) },
		func() error { return s.SetPasswordRevokeSessions(ctx, other.ID, "p2", true) },
	} {
		_ = s.CreatePasswordReset(ctx, other.ID, []byte{byte(i)}, hour, hour.Add(time.Hour), 3)
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if n := countRows(t, s, `SELECT COUNT(*) FROM password_resets WHERE user_id = ?`, other.ID); n != 0 {
			t.Fatalf("change %d left %d links", i, n)
		}
	}
	if err := s.SetPassword(ctx, 999, "p", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetPassword unknown user: %v", err)
	}

	// Sweep.
	_ = s.CreatePasswordReset(ctx, u.ID, []byte("g"), now, hour, 3)
	_ = s.CreatePasswordReset(ctx, other.ID, []byte("h"), now, hour.Add(time.Hour), 3)
	if n, err := s.DeleteExpiredPasswordResets(ctx, hour); err != nil || n != 1 {
		t.Fatalf("sweep removed %d %v", n, err)
	}
}

func countRows(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}
