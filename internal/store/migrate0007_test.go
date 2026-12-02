package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// TestMigration0007From14Database opens a database that a 1.4 server
// created (0001-0006 applied, with users and sessions) and checks that 0007
// adds the profile columns (empty for existing users) and the
// password_resets table without losing anything.
func TestMigration0007From14Database(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v14.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	now := formatTime(time.Now())
	stmts := []string{`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`}
	for _, name := range []string{"0001_init.sql", "0002_multi_host_users.sql", "0003_stacks_registries.sql",
		"0004_metrics_branding.sql", "0005_updates.sql", "0006_auto_updates.sql"} {
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		stmts = append(stmts, string(body), `INSERT INTO schema_migrations VALUES ('`+name+`', '`+now+`')`)
	}
	stmts = append(stmts,
		`INSERT INTO users (id, username, password_hash, is_admin, created_at) VALUES (1, 'admin', 'h', 1, '`+now+`')`,
		`INSERT INTO users (id, username, password_hash, is_admin, must_change_password, created_at) VALUES (2, 'bob', 'h2', 0, 1, '`+now+`')`,
		`INSERT INTO settings VALUES ('server.logLevel', '"debug"')`,
	)
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := s.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	if count(`SELECT COUNT(*) FROM schema_migrations WHERE name = '0007_profiles_email.sql'`) != 1 {
		t.Fatal("0007 not recorded")
	}
	bob, err := s.UserByUsername(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if bob.ID != 2 || bob.PasswordHash != "h2" || !bob.MustChangePassword || bob.IsAdmin {
		t.Fatalf("user changed by the migration: %+v", bob)
	}
	if bob.FirstName != "" || bob.LastName != "" || bob.Email != "" || bob.FullName() != "" {
		t.Fatalf("new columns are not empty: %+v", bob)
	}
	if got, _ := s.GetSettings(ctx, "server."); got["server.logLevel"] != `"debug"` {
		t.Fatalf("settings lost: %v", got)
	}

	exec := func(q string, args ...any) error {
		_, err := s.db.ExecContext(ctx, q, args...)
		return err
	}
	if err := exec(`INSERT INTO password_resets (token_hash, user_id, expires_at, created_at) VALUES (x'01', 2, 10, 1)`); err != nil {
		t.Fatal(err)
	}
	// The token hash is the key, and unknown users are refused.
	if err := exec(`INSERT INTO password_resets (token_hash, user_id, expires_at, created_at) VALUES (x'01', 1, 10, 1)`); err == nil {
		t.Fatalf("duplicate token hash: %v", err)
	}
	if err := exec(`INSERT INTO password_resets (token_hash, user_id, expires_at, created_at) VALUES (x'02', 99, 10, 1)`); err == nil {
		t.Fatal("reset for an unknown user accepted")
	}
	// A user delete takes the user's links with it.
	if err := exec(`DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if count(`SELECT COUNT(*) FROM password_resets`) != 0 {
		t.Fatal("user delete did not cascade the reset links")
	}
}
