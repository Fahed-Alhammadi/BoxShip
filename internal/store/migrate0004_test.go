package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// TestMigration0004FromM4Database opens a database that a Milestone 4
// server created (0001-0003 applied, with users, an agent host, a stack, a
// registry and settings) and checks that 0004 adds the metrics and branding
// tables without losing anything.
func TestMigration0004FromM4Database(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m4.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	now := formatTime(time.Now())
	stmts := []string{`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`}
	for _, name := range []string{"0001_init.sql", "0002_multi_host_users.sql", "0003_stacks_registries.sql"} {
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		stmts = append(stmts, string(body), `INSERT INTO schema_migrations VALUES ('`+name+`', '`+now+`')`)
	}
	stmts = append(stmts,
		`INSERT INTO users (username, password_hash, is_admin, created_at) VALUES ('admin', 'h', 1, '`+now+`')`,
		`INSERT INTO users (username, password_hash, is_admin, created_at) VALUES ('bob', 'h', 1, '`+now+`')`,
		`INSERT INTO hosts (id, name, kind, created_at) VALUES ('aaaaaaaaaaaa', 'nas', 'agent', '`+now+`')`,
		`INSERT INTO stacks (host_id, name, compose, created_at, updated_at) VALUES ('aaaaaaaaaaaa', 'web', 'services: {}', '`+now+`', '`+now+`')`,
		`INSERT INTO registries (name, kind, address, username, secret, created_at, updated_at) VALUES ('Hub', 'dockerhub', 'docker.io', 'u', x'00', '`+now+`', '`+now+`')`,
		`INSERT INTO settings VALUES ('server.stackFileLimitKb', '1024')`,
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

	// Nothing lost.
	if h, err := s.HostByID(ctx, "aaaaaaaaaaaa"); err != nil || h.Name != "nas" {
		t.Fatalf("host after migration: %+v %v", h, err)
	}
	if got, _ := s.GetSettings(ctx, "server."); got["server.stackFileLimitKb"] != "1024" {
		t.Fatalf("settings lost: %v", got)
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := s.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	if count(`SELECT COUNT(*) FROM stacks`) != 1 || count(`SELECT COUNT(*) FROM registries`) != 1 {
		t.Fatal("stacks or registries lost")
	}
	if count(`SELECT COUNT(*) FROM schema_migrations WHERE name = '0004_metrics_branding.sql'`) != 1 {
		t.Fatal("0004 not recorded")
	}
	for _, table := range []string{"metric_host", "metric_containers", "metric_container_samples", "brand_assets"} {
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
	constraint := func(err error) bool { return isUniqueViolation(err) || isPrimaryKeyViolation(err) }

	// Host samples: one row per (host, ts); unknown hosts refused.
	for _, h := range []string{"local", "aaaaaaaaaaaa"} {
		mustExec(`INSERT INTO metric_host (host_id, ts, cpu, mem_used) VALUES (?, 60, 12.5, 1024)`, h)
	}
	if err := exec(`INSERT INTO metric_host (host_id, ts) VALUES ('local', 60)`); !constraint(err) {
		t.Fatalf("duplicate (host_id, ts): %v", err)
	}
	if err := exec(`INSERT OR IGNORE INTO metric_host (host_id, ts) VALUES ('local', 60)`); err != nil {
		t.Fatalf("INSERT OR IGNORE: %v", err)
	}
	if err := exec(`INSERT INTO metric_host (host_id, ts) VALUES ('zzzzzzzzzzzz', 60)`); err == nil {
		t.Fatal("sample for an unknown host accepted")
	}
	var cpu sql.NullFloat64
	var load sql.NullFloat64
	_ = s.db.QueryRow(`SELECT cpu, load1 FROM metric_host WHERE host_id = 'local' AND ts = 60`).Scan(&cpu, &load)
	if !cpu.Valid || cpu.Float64 != 12.5 || load.Valid {
		t.Fatalf("stored cpu %v load %v (NULL must stay NULL)", cpu, load)
	}

	// Container series: unique per (host, name); samples unique per (series, ts).
	series := map[string]int64{}
	for _, h := range []string{"local", "aaaaaaaaaaaa"} {
		res, err := s.db.ExecContext(ctx, `INSERT INTO metric_containers (host_id, name, container_id, last_seen) VALUES (?, 'web', 'c1', 60)`, h)
		if err != nil {
			t.Fatal(err)
		}
		series[h], _ = res.LastInsertId()
		mustExec(`INSERT INTO metric_container_samples (series_id, ts, cpu) VALUES (?, 60, 50)`, series[h])
		mustExec(`INSERT INTO metric_container_samples (series_id, ts, cpu) VALUES (?, 120, 70)`, series[h])
	}
	if err := exec(`INSERT INTO metric_containers (host_id, name, container_id, last_seen) VALUES ('local', 'web', 'c2', 120)`); !constraint(err) {
		t.Fatalf("duplicate (host_id, name): %v", err)
	}
	if err := exec(`INSERT INTO metric_container_samples (series_id, ts) VALUES (?, 60)`, series["local"]); !constraint(err) {
		t.Fatalf("duplicate (series_id, ts): %v", err)
	}
	if err := exec(`INSERT INTO metric_container_samples (series_id, ts) VALUES (99999, 60)`); err == nil {
		t.Fatal("sample for an unknown series accepted")
	}

	// Branding images: kind checked, updated_by cleared when the user goes.
	insertAsset := func(kind string, by any) error {
		return exec(`INSERT INTO brand_assets (kind, data, sha256, width, height, updated_at, updated_by)
			VALUES (?, x'89504e47', 'abc', 16, 16, ?, ?)`, kind, now, by)
	}
	if err := insertAsset("logo", 2); err != nil {
		t.Fatal(err)
	}
	if err := insertAsset("favicon", 1); err != nil {
		t.Fatal(err)
	}
	if err := insertAsset("banner", 1); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if err := insertAsset("logo", 1); !constraint(err) {
		t.Fatalf("duplicate kind: %v", err)
	}
	if err := insertAsset("x", 99999); err == nil {
		t.Fatal("asset by an unknown user accepted")
	}
	mustExec(`DELETE FROM users WHERE username = 'bob'`)
	var by sql.NullInt64
	_ = s.db.QueryRow(`SELECT updated_by FROM brand_assets WHERE kind = 'logo'`).Scan(&by)
	if by.Valid {
		t.Fatalf("updated_by after user delete: %v", by)
	}
	if count(`SELECT COUNT(*) FROM brand_assets`) != 2 {
		t.Fatal("asset deleted with its user")
	}

	// Deleting a host deletes its metrics (host rows, series and their samples) only.
	if err := s.DeleteHost(ctx, "aaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT COUNT(*) FROM metric_host`); n != 1 {
		t.Fatalf("metric_host after host delete: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM metric_containers`); n != 1 {
		t.Fatalf("metric_containers after host delete: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM metric_container_samples WHERE series_id = ?`, series["aaaaaaaaaaaa"]); n != 0 {
		t.Fatalf("samples of the deleted host's series: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM metric_container_samples WHERE series_id = ?`, series["local"]); n != 2 {
		t.Fatalf("samples of the local series: %d", n)
	}
	// Deleting a series cascades to its samples.
	mustExec(`DELETE FROM metric_containers WHERE id = ?`, series["local"])
	if n := count(`SELECT COUNT(*) FROM metric_container_samples`); n != 0 {
		t.Fatalf("samples after series delete: %d", n)
	}
}
