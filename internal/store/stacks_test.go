package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func b2OpenStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestStacksCRUD(t *testing.T) {
	ctx := context.Background()
	s := b2OpenStore(t)
	u, err := s.CreateUser(ctx, "admin", "h", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 123456789, time.UTC)
	var sealedFor int64
	row, err := s.CreateStack(ctx, StackRow{
		HostID: LocalHostID, Name: "web", Compose: "services: {}", SourceKind: "editor",
		CreatedBy: &u.ID, UpdatedBy: &u.ID, CreatedAt: now, UpdatedAt: now,
	}, func(id int64) ([]byte, error) { sealedFor = id; return []byte("sealed"), nil })
	if err != nil {
		t.Fatal(err)
	}
	if row.ID == 0 || sealedFor != row.ID || string(row.EnvSealed) != "sealed" || !row.UpdatedAt.Equal(now) || *row.CreatedBy != u.ID || row.DeployedAt != nil {
		t.Fatalf("created %+v", row)
	}
	if _, err := s.CreateStack(ctx, StackRow{HostID: LocalHostID, Name: "web", Compose: "x", SourceKind: "editor", CreatedAt: now, UpdatedAt: now}, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := s.CreateStack(ctx, StackRow{HostID: "zzzzzzzzzzzz", Name: "web", Compose: "x", SourceKind: "editor", CreatedAt: now, UpdatedAt: now}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown host: %v", err)
	}
	if _, err := s.CreateStack(ctx, StackRow{HostID: LocalHostID, Name: "bad", Compose: "x", SourceKind: "editor", CreatedAt: now, UpdatedAt: now},
		func(int64) ([]byte, error) { return nil, errors.New("seal failed") }); err == nil {
		t.Fatal("seal error ignored")
	}
	if _, err := s.StackByName(ctx, LocalHostID, "bad"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("row left after a seal error: %v", err)
	}
	empty, err := s.CreateStack(ctx, StackRow{HostID: LocalHostID, Name: "api", Compose: "services: {}", SourceKind: "git", SourceRef: "https://x", CreatedAt: now, UpdatedAt: now}, nil)
	if err != nil || empty.EnvSealed != nil || empty.CreatedBy != nil {
		t.Fatalf("no env: %+v %v", empty, err)
	}

	list, err := s.ListStacks(ctx, LocalHostID)
	if err != nil || len(list) != 2 || list[0].Name != "api" || list[1].Name != "web" {
		t.Fatalf("list %+v %v", list, err)
	}
	if n, _ := s.CountStacks(ctx, LocalHostID); n != 2 {
		t.Fatalf("count %d", n)
	}

	// Optimistic update.
	later := now.Add(time.Minute)
	upd := row
	upd.Compose, upd.UpdatedAt = "services: {a: {image: x}}", later
	if err := s.UpdateStack(ctx, upd, now, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := s.StackByName(ctx, LocalHostID, "web")
	if got.Compose != upd.Compose || got.EnvSealed != nil || !got.UpdatedAt.Equal(later) {
		t.Fatalf("after update %+v", got)
	}
	if err := s.UpdateStack(ctx, upd, now, nil); !errors.Is(err, ErrStale) {
		t.Fatalf("stale update: %v", err)
	}
	ghost := upd
	ghost.ID = 999
	if err := s.UpdateStack(ctx, ghost, later, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing row: %v", err)
	}

	// Deploy results.
	hash := bytes.Repeat([]byte{1}, 32)
	if err := s.RecordDeploy(ctx, row.ID, hash, later, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordDeploy(ctx, row.ID, nil, later.Add(time.Hour), "boom"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.StackByName(ctx, LocalHostID, "web")
	if !bytes.Equal(got.DeployedHash, hash) || got.DeployedAt == nil || !got.DeployedAt.Equal(later) || got.LastError != "boom" {
		t.Fatalf("deploy record %+v", got)
	}
	if err := s.RecordDeploy(ctx, row.ID, hash, later, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.StackByName(ctx, LocalHostID, "web"); got.LastError != "" {
		t.Fatal("success did not clear the error")
	}

	if err := s.DeleteStack(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteStack(ctx, row.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}
