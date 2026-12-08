package selfupdate

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

func TestBackupsListOpenDelete(t *testing.T) {
	dir := t.TempDir()
	o := New(Config{DataDir: dir})

	// No folder yet: an empty list, nothing to open or delete.
	list, err := o.Backups()
	if err != nil || len(list.Backups) != 0 || list.Folder != filepath.Join(dir, "backups") {
		t.Fatalf("empty: %+v %v", list, err)
	}
	if _, _, err := o.OpenBackup("backup-a.db"); !errors.Is(err, ErrBackupNotFound) {
		t.Fatalf("open without folder: %v", err)
	}

	bdir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(bdir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string, age time.Duration) {
		p := filepath.Join(bdir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("backup-1.0.0-to-1.1.0-20261201T000000Z.db", "old", 2*time.Hour)
	write("backup-1.1.0-to-1.2.0-20261202T000000Z.db", "newer", time.Hour)
	write("notes.txt", "x", 0)
	if err := os.WriteFile(filepath.Join(dir, "boxship.db"), []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "boxship.db"), filepath.Join(bdir, "backup-link.db")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(bdir, "backup-dir.db"), 0o700); err != nil {
		t.Fatal(err)
	}

	list, err = o.Backups()
	if err != nil || len(list.Backups) != 2 || list.Backups[0].Name != "backup-1.1.0-to-1.2.0-20261202T000000Z.db" ||
		list.Backups[0].Size != 5 || list.Backups[1].Size != 3 {
		t.Fatalf("list %+v %v", list, err)
	}

	f, info, err := o.OpenBackup("backup-1.1.0-to-1.2.0-20261202T000000Z.db")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "newer" || info.Size() != 5 {
		t.Fatalf("read %q %d", b, info.Size())
	}

	for _, name := range []string{"backup-link.db", "backup-dir.db", "notes.txt", "../boxship.db", "backup-../../boxship.db",
		"/etc/passwd", "backup-x.db/../../boxship.db", "", "backup-missing.db"} {
		if _, _, err := o.OpenBackup(name); !errors.Is(err, ErrBackupNotFound) {
			t.Errorf("open %q: %v", name, err)
		}
		if err := o.DeleteBackup(name); !errors.Is(err, ErrBackupNotFound) {
			t.Errorf("delete %q: %v", name, err)
		}
	}
	// The symlink's target is untouched.
	if b, err := os.ReadFile(filepath.Join(dir, "boxship.db")); err != nil || string(b) != "live" {
		t.Fatalf("live database: %q %v", b, err)
	}

	if err := o.DeleteBackup("backup-1.0.0-to-1.1.0-20261201T000000Z.db"); err != nil {
		t.Fatal(err)
	}
	if err := o.DeleteBackup("backup-1.0.0-to-1.1.0-20261201T000000Z.db"); !errors.Is(err, ErrBackupNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if list, _ := o.Backups(); len(list.Backups) != 1 {
		t.Fatalf("after delete %+v", list)
	}
}

// SkipBackup: the update runs and hands over without writing a backup,
// and the job says so.
func TestUpdateServerWithoutBackup(t *testing.T) {
	ctx := context.Background()
	f := b3Bare(t, "1.1.0")
	e := newB3Env(t, f, nil)
	if err := e.o.Check(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := e.jobs.Start(ctx, updates.JobServer, hosts.LocalID, "boxship", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.UpdateServerWith(ctx, j, b3NewDigest, ServerUpdateOptions{SkipBackup: true}); err != nil {
		t.Fatal(err)
	}
	got, _ := e.jobs.Get(ctx, j.ID())
	if got.Status != updates.JobHandedOver {
		t.Fatalf("job %+v", got)
	}
	if files, _ := filepath.Glob(filepath.Join(e.dir, "backups", "*")); len(files) != 0 {
		t.Fatalf("backups written: %v", files)
	}
	said := false
	for _, s := range got.Steps {
		if strings.HasPrefix(s.Text, "No database backup") {
			said = true
		}
		if strings.HasPrefix(s.Text, "Database backed up") {
			t.Fatalf("step %q", s.Text)
		}
	}
	if !said {
		t.Fatalf("steps %+v", got.Steps)
	}
}

// A relative data folder (BOXSHIP_DATA_DIR=./data) is taken from the
// working folder; the list shows the folder as configured.
func TestBackupsRelativeDataDir(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(filepath.Join("data", "backups"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("data", "backups", "backup-a.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := New(Config{DataDir: "./data"})
	list, err := o.Backups()
	if err != nil || len(list.Backups) != 1 || list.Folder != "data/backups" {
		t.Fatalf("%+v %v", list, err)
	}
	if err := o.DeleteBackup("backup-a.db"); err != nil {
		t.Fatal(err)
	}
}
