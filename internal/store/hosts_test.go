package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestMigration0002FromM2Database opens a database that a Milestone 2 server
// created (only 0001 applied, with a user, a session and settings) and
// checks that 0002 migrates it without losing anything.
func TestMigration0002FromM2Database(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m2.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	body, err := migrationsFS.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	now := formatTime(time.Now())
	for _, q := range []string{
		`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`,
		string(body),
		`INSERT INTO schema_migrations VALUES ('0001_init.sql', '` + now + `')`,
		`INSERT INTO users (username, password_hash, is_admin, created_at) VALUES ('admin', 'h', 1, '` + now + `')`,
		`INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, last_seen_at) VALUES (x'01', 1, 'csrf', '` + formatTime(time.Now().Add(time.Hour)) + `', '` + now + `')`,
		`INSERT INTO settings VALUES ('server.uploadLimitMb', '10')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	u, err := s.UserByUsername(ctx, "admin")
	if err != nil || !u.IsAdmin || u.MustChangePassword || u.TwoFactorEnabled {
		t.Fatalf("user after migration: %+v %v", u, err)
	}
	if _, err := s.SessionByTokenHash(ctx, []byte{1}); err != nil {
		t.Fatalf("session lost: %v", err)
	}
	if got, _ := s.GetSettings(ctx, "server."); got["server.uploadLimitMb"] != "10" {
		t.Fatalf("settings lost: %v", got)
	}
	h, err := s.HostByID(ctx, LocalHostID)
	if err != nil {
		t.Fatal(err)
	}
	if h.Name != "local" || h.Kind != HostKindLocal || h.HasKey || h.JoinTokenExpiresAt != nil {
		t.Fatalf("local host row %+v", h)
	}
	// created_at uses the store's fixed-width layout.
	var raw string
	_ = s.db.QueryRow(`SELECT created_at FROM hosts WHERE id = 'local'`).Scan(&raw)
	if len(raw) != len(timeLayout) {
		t.Fatalf("created_at %q is not fixed width (%d)", raw, len(timeLayout))
	}
	if time.Since(h.CreatedAt) > time.Minute || time.Since(h.CreatedAt) < -time.Minute {
		t.Fatalf("created_at %v", h.CreatedAt)
	}
}

func TestHostsCRUD(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if _, err := s.CreateHost(ctx, "abcdefghijk2", "nas"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateHost(ctx, "bbcdefghijk2", "NAS"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := s.CreateHost(ctx, "abcdefghijk2", "other"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate id: %v", err)
	}
	if _, err := s.CreateHost(ctx, "cbcdefghijk2", "Alpha"); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, h := range list {
		names = append(names, h.Name)
	}
	if len(names) != 3 || names[0] != "local" || names[1] != "Alpha" || names[2] != "nas" {
		t.Fatalf("order %v", names)
	}
	if err := s.RenameHost(ctx, "abcdefghijk2", "alpha"); !errors.Is(err, ErrConflict) {
		t.Fatalf("rename to taken name: %v", err)
	}
	if err := s.RenameHost(ctx, LocalHostID, "server"); err != nil {
		t.Fatalf("rename local: %v", err)
	}
	if err := s.RenameHost(ctx, "zzzzzzzzzzzz", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rename unknown: %v", err)
	}
	if err := s.DeleteHost(ctx, "abcdefghijk2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HostByID(ctx, "abcdefghijk2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted host still there: %v", err)
	}
	if err := s.DeleteHost(ctx, "abcdefghijk2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestDeleteLocalHostRefused(t *testing.T) {
	s := openTest(t)
	if err := s.DeleteHost(context.Background(), LocalHostID); !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.HostByID(context.Background(), LocalHostID); err != nil {
		t.Fatal(err)
	}
}

func mustUser(t *testing.T, s *Store, name string, admin bool) User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), name, "hash", admin)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestLastAdminGuards(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := mustUser(t, s, "a", true)
	if err := s.SetUserAdmin(ctx, a.ID, false); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demote only admin: %v", err)
	}
	if err := s.DeleteUser(ctx, a.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("delete only admin: %v", err)
	}
	if err := s.SetUserAdmin(ctx, 999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if err := s.DeleteUser(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete unknown: %v", err)
	}
	b := mustUser(t, s, "b", false)
	if err := s.SetUserAdmin(ctx, b.ID, true); err != nil {
		t.Fatal(err)
	}
	// With two admins one may go.
	if err := s.SetUserAdmin(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, b.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("b is now the last admin: %v", err)
	}
	// A regular user can always be deleted.
	if err := s.DeleteUser(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountAdmins(ctx); n != 1 {
		t.Fatalf("admins %d", n)
	}
}

func TestLastAdminConcurrentDeletes(t *testing.T) {
	ctx := context.Background()
	for round := 0; round < 10; round++ {
		s := openTest(t)
		a := mustUser(t, s, "a", true)
		b := mustUser(t, s, "b", true)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i, id := range []int64{a.ID, b.ID} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if i == 0 {
					errs[i] = s.DeleteUser(ctx, id)
				} else {
					errs[i] = s.SetUserAdmin(ctx, id, false)
				}
			}()
		}
		close(start)
		wg.Wait()
		last := 0
		for _, err := range errs {
			switch {
			case errors.Is(err, ErrLastAdmin):
				last++
			case err != nil:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if last != 1 {
			t.Fatalf("round %d: %d ErrLastAdmin, want exactly 1 (%v)", round, last, errs)
		}
		if n, _ := s.CountAdmins(ctx); n != 1 {
			t.Fatalf("round %d: admins %d", round, n)
		}
	}
}

func TestSetPasswordAndMustChange(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	if err := s.SetPassword(ctx, u.ID, "new", true); err != nil {
		t.Fatal(err)
	}
	got, _ := s.UserByID(ctx, u.ID)
	if got.PasswordHash != "new" || !got.MustChangePassword {
		t.Fatalf("%+v", got)
	}
	if err := s.SetPassword(ctx, u.ID, "newer", false); err != nil {
		t.Fatal(err)
	}
	got, _ = s.UserByID(ctx, u.ID)
	if got.MustChangePassword {
		t.Fatal("must-change not cleared")
	}
	if err := s.SetPassword(ctx, 999, "x", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestTwoFactorEnabledAndRecoveryCodesLeft(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	if got, _ := s.UserByID(ctx, u.ID); got.TwoFactorEnabled {
		t.Fatal("2FA on for a new user")
	}
	mustExec(t, s, `UPDATE users SET totp_secret = x'01' WHERE id = ?`, u.ID)
	mustExec(t, s, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, x'01'), (?, x'02')`, u.ID, u.ID)
	mustExec(t, s, `INSERT INTO recovery_codes (user_id, code_hash, used_at) VALUES (?, x'03', 'x')`, u.ID)
	if got, _ := s.UserByID(ctx, u.ID); !got.TwoFactorEnabled {
		t.Fatal("2FA flag not read")
	}
	if n, err := s.RecoveryCodesLeft(ctx, u.ID); err != nil || n != 2 {
		t.Fatalf("left %d %v", n, err)
	}
}

func mustExec(t *testing.T, s *Store, q string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
