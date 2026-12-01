package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// TestMigration0005FromM5Database opens a database that a Milestone 5
// server created (0001-0004 applied, with users, an agent host, a stack,
// metrics and settings) and checks that 0005 adds the update tables
// without losing anything, and that their constraints hold.
func TestMigration0005FromM5Database(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m5.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	now := formatTime(time.Now())
	stmts := []string{`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`}
	for _, name := range []string{"0001_init.sql", "0002_multi_host_users.sql", "0003_stacks_registries.sql", "0004_metrics_branding.sql"} {
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		stmts = append(stmts, string(body), `INSERT INTO schema_migrations VALUES ('`+name+`', '`+now+`')`)
	}
	stmts = append(stmts,
		`INSERT INTO users (id, username, password_hash, is_admin, created_at) VALUES (1, 'admin', 'h', 1, '`+now+`')`,
		`INSERT INTO users (id, username, password_hash, is_admin, created_at) VALUES (2, 'bob', 'h', 0, '`+now+`')`,
		`INSERT INTO hosts (id, name, kind, created_at) VALUES ('aaaaaaaaaaaa', 'nas', 'agent', '`+now+`')`,
		`INSERT INTO stacks (host_id, name, compose, created_at, updated_at) VALUES ('aaaaaaaaaaaa', 'web', 'services: {}', '`+now+`', '`+now+`')`,
		`INSERT INTO metric_host (host_id, ts, cpu) VALUES ('aaaaaaaaaaaa', 60, 1.5)`,
		`INSERT INTO settings VALUES ('server.metricsEnabled', 'false')`,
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
	if h, err := s.HostByID(ctx, "aaaaaaaaaaaa"); err != nil || h.Name != "nas" {
		t.Fatalf("host after migration: %+v %v", h, err)
	}
	if count(`SELECT COUNT(*) FROM stacks`) != 1 || count(`SELECT COUNT(*) FROM metric_host`) != 1 {
		t.Fatal("stacks or metrics lost")
	}
	if got, _ := s.GetSettings(ctx, "server."); got["server.metricsEnabled"] != "false" {
		t.Fatalf("settings lost: %v", got)
	}
	if count(`SELECT COUNT(*) FROM schema_migrations WHERE name = '0005_updates.sql'`) != 1 {
		t.Fatal("0005 not recorded")
	}
	for _, table := range []string{"update_checks", "update_ignores", "update_rollbacks", "update_jobs"} {
		if count(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table) != 1 {
			t.Fatalf("table %s missing", table)
		}
	}

	exec := func(q string, args ...any) error {
		_, err := s.db.ExecContext(ctx, q, args...)
		return err
	}
	mustExec := func(q string, args ...any) {
		t.Helper()
		if err := exec(q, args...); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	const remote = "aaaaaaaaaaaa"
	for _, h := range []string{"local", remote} {
		mustExec(`INSERT INTO update_checks (host_id, image_ref, image_id, status, checked_at) VALUES (?, 'nginx:1', 'sha256:a', 'available', 1)`, h)
		mustExec(`INSERT INTO update_ignores (host_id, image_ref, digest, created_by, created_at) VALUES (?, 'nginx:1', 'sha256:d', 2, 1)`, h)
		mustExec(`INSERT INTO update_rollbacks (host_id, kind, target, image_ref, old_image_id, new_image_id, new_digest, rollback_tag, created_at)
			VALUES (?, 'container', 'web', 'nginx:1', 'o', 'n', 'd', 't', 1)`, h)
		mustExec(`INSERT INTO update_jobs (id, kind, host_id, status, started_by, started_at) VALUES (?, 'container', ?, 'running', 2, 1)`, "job-"+h, h)
	}
	mustExec(`INSERT INTO update_jobs (id, kind, host_id, status, started_by, started_at) VALUES ('all', 'agents-all', NULL, 'done', 1, 1)`)

	// Status CHECKs.
	if err := exec(`INSERT INTO update_checks (host_id, image_ref, image_id, status, checked_at) VALUES ('local', 'x:1', 'sha256:b', 'nope', 1)`); err == nil {
		t.Fatal("bad check status accepted")
	}
	if err := exec(`INSERT INTO update_jobs (id, kind, status, started_at) VALUES ('j2', 'server', 'weird', 1)`); err == nil {
		t.Fatal("bad job status accepted")
	}
	if err := exec(`INSERT INTO update_rollbacks (host_id, kind, target, image_ref, old_image_id, new_image_id, new_digest, rollback_tag, created_at)
		VALUES ('local', 'volume', 'web', 'nginx:1', 'o', 'n', 'd', 't', 1)`); err == nil {
		t.Fatal("bad rollback kind accepted")
	}
	// (host, kind, target, service) is unique.
	if err := exec(`INSERT INTO update_rollbacks (host_id, kind, target, image_ref, old_image_id, new_image_id, new_digest, rollback_tag, created_at)
		VALUES ('local', 'container', 'web', 'nginx:2', 'o', 'n', 'd', 't', 2)`); !isUniqueViolation(err) {
		t.Fatalf("duplicate rollback: %v", err)
	}
	// Unknown hosts are refused.
	if err := exec(`INSERT INTO update_checks (host_id, image_ref, image_id, status, checked_at) VALUES ('zzzzzzzzzzzz', 'x:1', 'sha256:b', 'current', 1)`); err == nil {
		t.Fatal("check for an unknown host accepted")
	}

	// A user delete nulls created_by / started_by.
	mustExec(`DELETE FROM users WHERE id = 2`)
	if count(`SELECT COUNT(*) FROM update_ignores WHERE created_by IS NULL`) != 2 ||
		count(`SELECT COUNT(*) FROM update_jobs WHERE started_by IS NULL`) != 2 {
		t.Fatal("user delete did not null the references")
	}
	// A host delete cascades checks, ignores, rollbacks and jobs.
	mustExec(`DELETE FROM hosts WHERE id = ?`, remote)
	for _, table := range []string{"update_checks", "update_ignores", "update_rollbacks"} {
		if n := count(`SELECT COUNT(*) FROM `+table+` WHERE host_id = ?`, remote); n != 0 {
			t.Errorf("%s: %d rows of the deleted host left", table, n)
		}
		if n := count(`SELECT COUNT(*) FROM ` + table + ` WHERE host_id = 'local'`); n != 1 {
			t.Errorf("%s: local rows %d", table, n)
		}
	}
	if count(`SELECT COUNT(*) FROM update_jobs`) != 2 {
		t.Fatal("host delete did not cascade the jobs (or removed others)")
	}
}
