package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// TestMigration0003FromM3Database opens a database that a Milestone 3
// server created (0001 and 0002 applied, with users, an agent host and
// settings) and checks that 0003 adds the stacks and registries tables
// without losing anything.
func TestMigration0003FromM3Database(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m3.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	now := formatTime(time.Now())
	stmts := []string{`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`}
	for _, name := range []string{"0001_init.sql", "0002_multi_host_users.sql"} {
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		stmts = append(stmts, string(body), `INSERT INTO schema_migrations VALUES ('`+name+`', '`+now+`')`)
	}
	stmts = append(stmts,
		`INSERT INTO users (username, password_hash, is_admin, created_at) VALUES ('admin', 'h', 1, '`+now+`')`,
		`INSERT INTO users (username, password_hash, is_admin, created_at) VALUES ('bob', 'h', 0, '`+now+`')`,
		`INSERT INTO hosts (id, name, kind, created_at) VALUES ('aaaaaaaaaaaa', 'nas', 'agent', '`+now+`')`,
		`INSERT INTO settings VALUES ('server.agentJoinTokenHours', '48')`,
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
	if u, err := s.UserByUsername(ctx, "bob"); err != nil || u.IsAdmin {
		t.Fatalf("user after migration: %+v %v", u, err)
	}
	if h, err := s.HostByID(ctx, "aaaaaaaaaaaa"); err != nil || h.Name != "nas" {
		t.Fatalf("host after migration: %+v %v", h, err)
	}
	if got, _ := s.GetSettings(ctx, "server."); got["server.agentJoinTokenHours"] != "48" {
		t.Fatalf("settings lost: %v", got)
	}
	var applied int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = '0003_stacks_registries.sql'`).Scan(&applied)
	if applied != 1 {
		t.Fatal("0003 not recorded")
	}

	exec := func(q string, args ...any) error {
		_, err := s.db.ExecContext(ctx, q, args...)
		return err
	}
	insertStack := func(host, name string, by any) error {
		return exec(`INSERT INTO stacks (host_id, name, compose, created_by, updated_by, created_at, updated_at)
			VALUES (?, ?, 'services: {}', ?, ?, ?, ?)`, host, name, by, by, now, now)
	}
	if err := insertStack("aaaaaaaaaaaa", "web", 2); err != nil {
		t.Fatal(err)
	}
	if err := insertStack("local", "web", 1); err != nil {
		t.Fatalf("same name on another host: %v", err)
	}
	if err := insertStack("aaaaaaaaaaaa", "web", 1); !isUniqueViolation(err) {
		t.Fatalf("duplicate name on one host: %v", err)
	}
	if err := insertStack("zzzzzzzzzzzz", "x", 1); err == nil {
		t.Fatal("stack for an unknown host accepted")
	}
	if err := exec(`INSERT INTO stacks (host_id, name, compose, source_kind, created_at, updated_at)
		VALUES ('local', 'bad', '', 'zip', ?, ?)`, now, now); err == nil {
		t.Fatal("unknown source_kind accepted")
	}
	var kind, lastErr string
	_ = s.db.QueryRow(`SELECT source_kind, last_error FROM stacks WHERE host_id = 'local' AND name = 'web'`).Scan(&kind, &lastErr)
	if kind != "editor" || lastErr != "" {
		t.Fatalf("defaults %q %q", kind, lastErr)
	}

	// Deleting a user keeps the stack and clears the reference.
	if err := exec(`DELETE FROM users WHERE username = 'bob'`); err != nil {
		t.Fatal(err)
	}
	var createdBy sql.NullInt64
	_ = s.db.QueryRow(`SELECT created_by FROM stacks WHERE host_id = 'aaaaaaaaaaaa'`).Scan(&createdBy)
	if createdBy.Valid {
		t.Fatalf("created_by after user delete: %v", createdBy)
	}
	// Deleting the host deletes its stack records only.
	if err := s.DeleteHost(ctx, "aaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM stacks`).Scan(&n)
	if n != 1 {
		t.Fatalf("stacks after host delete: %d", n)
	}

	// Registries: name unique case-insensitively, address unique, kind checked.
	insertReg := func(name, kind, addr string) error {
		return exec(`INSERT INTO registries (name, kind, address, username, secret, created_at, updated_at)
			VALUES (?, ?, ?, 'u', x'00', ?, ?)`, name, kind, addr, now, now)
	}
	if err := insertReg("Hub", "dockerhub", "docker.io"); err != nil {
		t.Fatal(err)
	}
	if err := insertReg("hub", "v2", "r.example.com"); !isUniqueViolation(err) {
		t.Fatalf("duplicate name: %v", err)
	}
	if err := insertReg("Other", "v2", "docker.io"); !isUniqueViolation(err) {
		t.Fatalf("duplicate address: %v", err)
	}
	if err := insertReg("Quay", "quay", "quay.io"); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestSealRow(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := formatTime(time.Now())
	insert := func(name string) func(tx *sql.Tx) (int64, error) {
		return func(tx *sql.Tx) (int64, error) {
			res, err := tx.ExecContext(ctx, `INSERT INTO registries (name, kind, address, username, secret, created_at, updated_at)
				VALUES (?, 'v2', ?, 'u', x'', ?, ?)`, name, name+".example.com", now, now)
			if isUniqueViolation(err) {
				return 0, ErrConflict
			}
			if err != nil {
				return 0, err
			}
			return res.LastInsertId()
		}
	}
	update := func(tx *sql.Tx, id int64, sealed []byte) error {
		_, err := tx.ExecContext(ctx, `UPDATE registries SET secret = ? WHERE id = ?`, sealed, id)
		return err
	}
	var sealedFor int64
	id, err := s.SealRow(ctx, insert("a"), func(id int64) ([]byte, error) {
		sealedFor = id
		return []byte{0xAA, byte(id)}, nil
	}, update)
	if err != nil {
		t.Fatal(err)
	}
	if id == 0 || sealedFor != id {
		t.Fatalf("id %d, sealed for %d", id, sealedFor)
	}
	var got []byte
	_ = s.db.QueryRow(`SELECT secret FROM registries WHERE id = ?`, id).Scan(&got)
	if len(got) != 2 || got[0] != 0xAA || got[1] != byte(id) {
		t.Fatalf("stored %x", got)
	}
	// A duplicate comes back as ErrConflict from insert.
	if _, err := s.SealRow(ctx, insert("a"), func(int64) ([]byte, error) { return nil, nil }, update); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
}

func TestSealRowRollsBackOnSealError(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := formatTime(time.Now())
	boom := errors.New("seal failed")
	for _, failAt := range []string{"seal", "update"} {
		_, err := s.SealRow(ctx,
			func(tx *sql.Tx) (int64, error) {
				res, err := tx.ExecContext(ctx, `INSERT INTO stacks (host_id, name, compose, created_at, updated_at)
					VALUES ('local', 'web', 'services: {}', ?, ?)`, now, now)
				if err != nil {
					return 0, err
				}
				return res.LastInsertId()
			},
			func(int64) ([]byte, error) {
				if failAt == "seal" {
					return nil, boom
				}
				return []byte{1}, nil
			},
			func(*sql.Tx, int64, []byte) error {
				if failAt == "update" {
					return boom
				}
				return nil
			})
		if !errors.Is(err, boom) {
			t.Fatalf("%s: got %v", failAt, err)
		}
		var n int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM stacks`).Scan(&n)
		if n != 0 {
			t.Fatalf("%s: row left behind", failAt)
		}
	}
	if _, err := s.SealRow(ctx, nil, nil, nil); err == nil {
		t.Fatal("nil callbacks accepted")
	}
}
