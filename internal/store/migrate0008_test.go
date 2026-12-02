package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// TestMigration0008FromEarlierDatabase opens a database with 0001-0007
// applied (users, a session and a reset link in it) and checks that 0008
// adds the passkeys table and the nullable users.passkey_handle without
// losing anything.
func TestMigration0008FromEarlierDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v15.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	now := formatTime(time.Now())
	stmts := []string{`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`}
	for _, name := range []string{"0001_init.sql", "0002_multi_host_users.sql", "0003_stacks_registries.sql",
		"0004_metrics_branding.sql", "0005_updates.sql", "0006_auto_updates.sql", "0007_profiles_email.sql"} {
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		stmts = append(stmts, string(body), `INSERT INTO schema_migrations VALUES ('`+name+`', '`+now+`')`)
	}
	stmts = append(stmts,
		`INSERT INTO users (id, username, password_hash, is_admin, created_at, first_name, email) VALUES (1, 'admin', 'h', 1, '`+now+`', 'Ada', 'ada@example.com')`,
		`INSERT INTO users (id, username, password_hash, is_admin, must_change_password, created_at) VALUES (2, 'bob', 'h2', 0, 1, '`+now+`')`,
		`INSERT INTO password_resets (token_hash, user_id, expires_at, created_at) VALUES (x'01', 1, 4102444800, 1)`,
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
	exec := func(q string, args ...any) error {
		_, err := s.db.ExecContext(ctx, q, args...)
		return err
	}
	if count(`SELECT COUNT(*) FROM schema_migrations WHERE name = '0008_passkeys.sql'`) != 1 {
		t.Fatal("0008 not recorded")
	}
	admin, err := s.UserByUsername(ctx, "admin")
	if err != nil || admin.ID != 1 || admin.PasswordHash != "h" || !admin.IsAdmin || admin.FirstName != "Ada" || admin.Email != "ada@example.com" {
		t.Fatalf("user changed by the migration: %+v %v", admin, err)
	}
	if bob, err := s.UserByUsername(ctx, "bob"); err != nil || !bob.MustChangePassword {
		t.Fatalf("user changed by the migration: %+v %v", bob, err)
	}
	if count(`SELECT COUNT(*) FROM password_resets`) != 1 {
		t.Fatal("reset link lost")
	}
	// Existing users have no handle and no passkeys.
	if count(`SELECT COUNT(*) FROM users WHERE passkey_handle IS NOT NULL`) != 0 || count(`SELECT COUNT(*) FROM passkeys`) != 0 {
		t.Fatal("existing users got a handle or passkeys")
	}
	if l, err := s.UserListingByID(ctx, 1); err != nil || l.Passkeys != 0 {
		t.Fatalf("listing %+v %v", l, err)
	}

	const insert = `INSERT INTO passkeys (user_id, credential_id, public_key, aaguid, name, created_at) VALUES (?, ?, x'aa', x'00', 'k', 1)`
	if err := exec(insert, 2, []byte{1}); err != nil {
		t.Fatal(err)
	}
	// Defaults of the optional columns.
	if count(`SELECT COUNT(*) FROM passkeys WHERE sign_count = 0 AND transports = '' AND backup_eligible = 0 AND backup_state = 0 AND last_used_at IS NULL`) != 1 {
		t.Fatal("unexpected column defaults")
	}
	// The credential id is unique, and unknown users are refused.
	if err := exec(insert, 1, []byte{1}); err == nil {
		t.Fatal("duplicate credential id accepted")
	}
	if err := exec(insert, 99, []byte{2}); err == nil {
		t.Fatal("passkey for an unknown user accepted")
	}
	// Handles are unique where set.
	if err := exec(`UPDATE users SET passkey_handle = x'0102' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := exec(`UPDATE users SET passkey_handle = x'0102' WHERE id = 2`); err == nil {
		t.Fatal("two users share a passkey handle")
	}
	// A user delete takes the user's passkeys with it.
	if err := exec(`DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if count(`SELECT COUNT(*) FROM passkeys`) != 0 {
		t.Fatal("user delete did not cascade the passkeys")
	}
}
