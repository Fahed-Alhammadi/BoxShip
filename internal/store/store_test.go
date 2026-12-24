package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenRunsMigrationsIdempotently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer s.Close()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	files, _ := migrationsFS.ReadDir("migrations")
	if n != len(files) || n != 11 {
		t.Fatalf("schema_migrations rows = %d, want %d (one per migration file)", n, len(files))
	}
}

func TestCreateUserAndLookupCaseInsensitive(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "Admin", "hash", true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.UserByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != u.ID || got.Username != "Admin" || got.PasswordHash != "hash" || !got.IsAdmin {
		t.Fatalf("got %+v, want %+v", got, u)
	}
	byID, err := s.UserByID(ctx, u.ID)
	if err != nil || byID.Username != "Admin" {
		t.Fatalf("UserByID = %+v, %v", byID, err)
	}
	if _, err := s.UserByID(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCreateUserDuplicateIsConflict(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateUser(ctx, "admin", "h", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, "ADMIN", "h", false); !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
}

func TestCountAdmins(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	s.CreateUser(ctx, "a", "h", true)
	s.CreateUser(ctx, "b", "h", false)
	n, err := s.CountAdmins(ctx)
	if err != nil || n != 1 {
		t.Fatalf("CountAdmins = %d, %v; want 1", n, err)
	}
}

func TestSessionLifecycle(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, "a", "h", true)
	now := time.Now().UTC().Truncate(time.Second)
	sess := Session{TokenHash: []byte("hash1"), UserID: u.ID, CSRFToken: "csrf", ExpiresAt: now.Add(time.Hour), LastSeenAt: now}
	if err := s.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	got, err := s.SessionByTokenHash(ctx, sess.TokenHash)
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID != u.ID || got.CSRFToken != "csrf" || !got.ExpiresAt.Equal(sess.ExpiresAt) || got.ExpiresAt.Location() != time.UTC {
		t.Fatalf("got %+v", got)
	}
	newExp := now.Add(2 * time.Hour)
	if err := s.TouchSession(ctx, sess.TokenHash, now.Add(time.Minute), newExp); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SessionByTokenHash(ctx, sess.TokenHash)
	if !got.ExpiresAt.Equal(newExp) || !got.LastSeenAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("touch not applied: %+v", got)
	}
	if err := s.DeleteSession(ctx, sess.TokenHash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByTokenHash(ctx, sess.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestDeleteExpiredSessions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, "a", "h", true)
	now := time.Now().UTC()
	s.CreateSession(ctx, Session{TokenHash: []byte("old"), UserID: u.ID, CSRFToken: "c", ExpiresAt: now.Add(-time.Hour), LastSeenAt: now})
	s.CreateSession(ctx, Session{TokenHash: []byte("new"), UserID: u.ID, CSRFToken: "c", ExpiresAt: now.Add(time.Hour), LastSeenAt: now})
	n, err := s.DeleteExpiredSessions(ctx, now)
	if err != nil || n != 1 {
		t.Fatalf("deleted = %d, %v; want 1", n, err)
	}
	if _, err := s.SessionByTokenHash(ctx, []byte("new")); err != nil {
		t.Fatalf("valid session lost: %v", err)
	}
}

func TestOpenSetsPragmas(t *testing.T) {
	s := openTest(t)
	var mode string
	var fk, busy int
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	s.db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	s.db.QueryRow(`PRAGMA busy_timeout`).Scan(&busy)
	if mode != "wal" || fk != 1 || busy != int(busyTimeout.Milliseconds()) {
		t.Fatalf("journal_mode=%s foreign_keys=%d busy_timeout=%d", mode, fk, busy)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.PutSettings(ctx, map[string]string{"server.a": "1", "server.b": `"x"`, "serverX": "no", "other.c": "3"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSettings(ctx, "server.")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["server.a"] != "1" || got["server.b"] != `"x"` {
		t.Fatalf("prefix filter: %v", got)
	}
	if err := s.PutSettings(ctx, map[string]string{"server.a": "2"}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetSettings(ctx, "server.")
	if got["server.a"] != "2" || got["server.b"] != `"x"` {
		t.Fatalf("overwrite: %v", got)
	}
	// "_" and "%" in the prefix match literally.
	_ = s.PutSettings(ctx, map[string]string{"a_b.1": "x", "aXb.2": "y"})
	if got, _ := s.GetSettings(ctx, "a_b."); len(got) != 1 {
		t.Fatalf("LIKE wildcard not escaped: %v", got)
	}
	// One transaction: a failing write leaves nothing behind.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.PutSettings(cctx, map[string]string{"server.z": "1"}); err == nil {
		t.Fatal("put with cancelled context succeeded")
	}
	if got, _ := s.GetSettings(ctx, "server.z"); len(got) != 0 {
		t.Fatalf("partial write: %v", got)
	}
}
