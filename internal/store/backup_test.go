package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestBackupTo(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.PutSettings(ctx, map[string]string{"server.logLevel": `"debug"`}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "backups")
	path, err := s.BackupTo(ctx, dir, "backup-0.6.0-to-1.0.0-20261201T000000Z.db", 3)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	if d, _ := os.Stat(dir); d.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", d.Mode().Perm())
	}
	// The copy is a readable database with the data.
	c, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := c.GetSettings(ctx, "server.")
	c.Close()
	if got["server.logLevel"] != `"debug"` {
		t.Fatalf("copy settings %v", got)
	}
	// An existing name is not overwritten.
	if _, err := s.BackupTo(ctx, dir, filepath.Base(path), 3); err == nil {
		t.Fatal("existing backup overwritten")
	}
	// Names outside dir, or of another shape, are refused.
	for _, name := range []string{"../backup-x.db", "backup-x.db/../../x.db", "x.db", "backup-.db", "/tmp/backup-x.db", "backup-a/b.db"} {
		if _, err := s.BackupTo(ctx, dir, name, 3); err == nil {
			t.Errorf("name %q accepted", name)
		}
	}
	if _, err := s.BackupTo(ctx, "relative", "backup-x.db", 3); err == nil {
		t.Error("relative folder accepted")
	}
	// Only the newest 3 backups are kept; other files are left alone.
	other := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(path, old, old)
	for i, n := range []string{"backup-2.db", "backup-3.db", "backup-4.db"} {
		p, err := s.BackupTo(ctx, dir, n, 3)
		if err != nil {
			t.Fatal(err)
		}
		mt := old.Add(time.Duration(i+1) * time.Minute)
		_ = os.Chtimes(p, mt, mt)
	}
	if _, err := s.BackupTo(ctx, dir, "backup-5.db", 3); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	want := []string{"backup-3.db", "backup-4.db", "backup-5.db", "notes.txt"}
	if !slices.Equal(names, want) {
		t.Fatalf("left %v, want %v", names, want)
	}
}
