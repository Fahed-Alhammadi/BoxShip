package store

import (
	"context"
	"testing"
	"time"
)

// whileWriting runs fn while another connection holds the write lock and
// commits a moment later: a transaction that began with a read is refused
// at once then ("database is locked"), one that began with a write waits.
func whileWriting(t *testing.T, s *Store, fn func() error) {
	t.Helper()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('test.lock', '1')`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- fn() }()
	time.Sleep(200 * time.Millisecond) // fn is at its first write now
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("beside another writer: %v", err)
	}
}

func TestPutChecksWaitsForAnotherWriter(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	row := UpdateCheckRow{ImageRef: "ghcr.io/o/a:1", ImageID: "sha256:1", Status: CheckError, CheckedAt: time.Unix(1_800_000_000, 0)}
	whileWriting(t, s, func() error { return s.PutChecks(ctx, "local", []UpdateCheckRow{row}, true) })
	if got, _ := s.Checks(ctx, "local"); len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	// A host removed during its check is not an error, and stores nothing.
	if err := s.PutChecks(ctx, "aaaaaaaaaaaa", []UpdateCheckRow{row}, true); err != nil {
		t.Fatal(err)
	}
}

func TestWriteTickWaitsForAnotherWriter(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	whileWriting(t, s, func() error {
		_, err := s.WriteTick(ctx, nil, []MetricContainerRow{{HostID: "local", Name: "web", ContainerID: "c1", TS: 1_800_000_000}}, 10)
		return err
	})
	if names, _ := s.ContainerSeriesNames(ctx, "local"); len(names) != 1 {
		t.Fatalf("%v", names)
	}
}

// A full run keeps what a check of one image stored after it started.
func TestPutCheckRunKeepsNewerRows(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	started := time.Unix(1_800_000_000, 0)
	put := func(id string, at time.Time) {
		t.Helper()
		if err := s.PutChecks(ctx, "local", []UpdateCheckRow{{ImageRef: "ghcr.io/o/a:1", ImageID: id, Status: CheckCurrent, CheckedAt: at}}, false); err != nil {
			t.Fatal(err)
		}
	}
	put("sha256:old", started.Add(-time.Hour))
	put("sha256:new", started.Add(time.Minute))
	if err := s.PutCheckRun(ctx, "local", nil, nil, started); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Checks(ctx, "local"); len(got) != 1 || got[0].ImageID != "sha256:new" {
		t.Fatalf("%+v", got)
	}
}
