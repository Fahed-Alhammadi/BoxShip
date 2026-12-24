package store

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
	"time"
)

// A database of 1.21 (migrations up to 0010) keeps its rollback records:
// they get an empty job_id, and the insert of an older server still works.
func TestMigration0011FromEarlierDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v121.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	now := formatTime(time.Now())
	stmts := []string{`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() >= "0011" {
			continue
		}
		body, err := migrationsFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		stmts = append(stmts, string(body), `INSERT INTO schema_migrations VALUES ('`+e.Name()+`', '`+now+`')`)
	}
	oldInsert := func(service string) string {
		return `INSERT INTO update_rollbacks (host_id, kind, target, service, image_ref, old_image_id, new_image_id, new_digest, rollback_tag, created_at)
			VALUES ('local', 'stack', 'blog', '` + service + `', 'x:1', 'o', 'n', 'd', 't', 1800000000)`
	}
	for _, q := range append(stmts, oldInsert("web")) {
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
	if _, err := s.db.ExecContext(ctx, oldInsert("db")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutRollback(ctx, RollbackRow{HostID: "local", Kind: RollbackStack, Target: "blog", Service: "app", CreatedAt: time.Now(), JobID: "0123"}); err != nil {
		t.Fatal(err)
	}
	rs, err := s.Rollbacks(ctx, "local")
	if err != nil || len(rs) != 3 || rs[0].JobID != "0123" || rs[1].JobID != "" || rs[2].Service != "web" || rs[2].JobID != "" {
		t.Fatalf("%+v %v", rs, err)
	}
}
