package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/selfupdate"
)

func TestBackupsAPI(t *testing.T) {
	dataDir := t.TempDir()
	e := newAccessEnv(t, func(d *Deps) {
		d.SelfUpdate = selfupdate.New(selfupdate.Config{Store: d.Store, Hosts: d.Hosts, Logger: d.Logger, DataDir: dataDir, Version: "1.0.0"})
	})
	bdir := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(bdir, 0o700); err != nil {
		t.Fatal(err)
	}
	const name = "backup-1.0.0-to-1.1.0-20261201T000000Z.db"
	if err := os.WriteFile(filepath.Join(bdir, name), []byte("SQLite format 3\x00copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "boxship.db"), []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Admins only; signed out 401.
	for _, c := range [][2]string{{"GET", "/api/system/backups"}, {"GET", "/api/system/backups/" + name}, {"DELETE", "/api/system/backups/" + name}} {
		if rec := e.bob.do(e.h, c[0], c[1], ""); rec.Code != 403 {
			t.Errorf("bob %s %s: %d", c[0], c[1], rec.Code)
		}
		if rec := do(e.h, c[0], c[1], "", nil); rec.Code != 401 {
			t.Errorf("signed out %s %s: %d", c[0], c[1], rec.Code)
		}
	}

	rec := e.admin.do(e.h, "GET", "/api/system/backups", "")
	var list selfupdate.BackupList
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Backups) != 1 || list.Backups[0].Name != name ||
		list.Backups[0].Size != 20 || list.Folder != bdir {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}

	rec = e.admin.do(e.h, "GET", "/api/system/backups/"+name, "")
	if rec.Code != 200 || rec.Body.String() != "SQLite format 3\x00copy" {
		t.Fatalf("download: %d %q", rec.Code, rec.Body)
	}
	h := rec.Header()
	if h.Get("Content-Disposition") != `attachment; filename="`+name+`"` || h.Get("Cache-Control") != "no-store" ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Type") != "application/vnd.sqlite3" {
		t.Fatalf("headers %v", h)
	}

	for _, p := range []string{"boxship.db", "..%2Fboxship.db", "backup-..%2F..%2Fboxship.db", "backup-missing.db"} {
		if rec := e.admin.do(e.h, "GET", "/api/system/backups/"+p, ""); rec.Code != 404 {
			t.Errorf("download %s: %d %s", p, rec.Code, rec.Body)
		}
		if rec := e.admin.do(e.h, "DELETE", "/api/system/backups/"+p, ""); rec.Code != 404 {
			t.Errorf("delete %s: %d %s", p, rec.Code, rec.Body)
		}
	}

	if rec := e.admin.do(e.h, "DELETE", "/api/system/backups/"+name, ""); rec.Code != 204 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(bdir, name)); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dataDir, "boxship.db")); string(b) != "live" {
		t.Fatal("live database changed")
	}
	if rec := e.admin.do(e.h, "GET", "/api/system/backups", ""); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Backups) != 0 {
		t.Fatalf("after delete: %s", rec.Body)
	}
}
