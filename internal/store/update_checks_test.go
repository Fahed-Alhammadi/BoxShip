package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func b1Digest(c byte) string { return "sha256:" + strings.Repeat(string(c), 64) }

func TestPutChecksRoundTripAndComplete(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0).UTC()
	rows := []UpdateCheckRow{
		{ImageRef: "docker.io/library/nginx:1.27", ImageID: b1Digest('1'), Status: CheckAvailable,
			LocalDigest: b1Digest('a'), RemoteDigest: b1Digest('b'), Source: "hub", CheckedAt: at},
		{ImageRef: "sha256:" + strings.Repeat("2", 64), ImageID: b1Digest('2'), Status: CheckNotCheckable,
			Reason: "started from an image ID", CheckedAt: at},
	}
	if err := s.PutChecks(ctx, "local", rows, true); err != nil {
		t.Fatal(err)
	}
	got, err := s.Checks(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rows", len(got))
	}
	n := got[0]
	if n.ImageRef != "docker.io/library/nginx:1.27" || n.Status != CheckAvailable || n.RemoteDigest != b1Digest('b') ||
		n.LocalDigest != b1Digest('a') || n.Source != "hub" || !n.CheckedAt.Equal(at) || n.LastOKAt == nil || !n.LastOKAt.Equal(at) {
		t.Fatalf("nginx row %+v", n)
	}
	if got[1].LastOKAt != nil || got[1].Reason == "" {
		t.Fatalf("not-checkable row %+v", got[1])
	}

	// An incomplete run keeps rows it did not see.
	later := at.Add(time.Hour)
	if err := s.PutChecks(ctx, "local", []UpdateCheckRow{{ImageRef: "ghcr.io/o/a:1", ImageID: b1Digest('3'),
		Status: CheckCurrent, CheckedAt: later}}, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Checks(ctx, "local"); len(got) != 3 {
		t.Fatalf("incomplete run: %d rows", len(got))
	}
	// A complete run deletes them.
	if err := s.PutChecks(ctx, "local", []UpdateCheckRow{{ImageRef: "ghcr.io/o/a:1", ImageID: b1Digest('3'),
		Status: CheckCurrent, CheckedAt: later}}, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Checks(ctx, "local"); len(got) != 1 || got[0].ImageRef != "ghcr.io/o/a:1" {
		t.Fatalf("complete run: %+v", got)
	}
	// An unknown status is refused by the schema.
	if err := s.PutChecks(ctx, "local", []UpdateCheckRow{{ImageRef: "x:1", ImageID: b1Digest('4'), Status: "weird",
		CheckedAt: at}}, false); err == nil {
		t.Fatal("bad status accepted")
	}
}

func TestPutChecksErrorKeepsLastGood(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0).UTC()
	ref, id := "docker.io/library/nginx:1", b1Digest('1')
	if err := s.PutChecks(ctx, "local", []UpdateCheckRow{{ImageRef: ref, ImageID: id, Status: CheckAvailable,
		RemoteDigest: b1Digest('b'), CheckedAt: at}}, true); err != nil {
		t.Fatal(err)
	}
	e1 := at.Add(time.Hour)
	if err := s.PutChecks(ctx, "local", []UpdateCheckRow{{ImageRef: ref, ImageID: id, Status: CheckError,
		Reason: "rate limited", CheckedAt: e1}}, true); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Checks(ctx, "local")
	if got[0].Status != CheckError || got[0].RemoteDigest != b1Digest('b') || got[0].LastOKAt == nil ||
		!got[0].LastOKAt.Equal(at) || !got[0].CheckedAt.Equal(e1) {
		t.Fatalf("first error %+v", got[0])
	}
	// A second error keeps the same last good time.
	if err := s.PutChecks(ctx, "local", []UpdateCheckRow{{ImageRef: ref, ImageID: id, Status: CheckError,
		CheckedAt: e1.Add(time.Hour)}}, true); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Checks(ctx, "local")
	if got[0].LastOKAt == nil || !got[0].LastOKAt.Equal(at) || got[0].RemoteDigest != b1Digest('b') {
		t.Fatalf("second error %+v", got[0])
	}
	// An error on a new row has no last good result.
	if err := s.PutChecks(ctx, "local", []UpdateCheckRow{{ImageRef: "ghcr.io/o/a:1", ImageID: id, Status: CheckError,
		CheckedAt: e1}}, false); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Checks(ctx, "local")
	if got[0].ImageRef != "docker.io/library/nginx:1" && got[0].LastOKAt != nil {
		t.Fatalf("new error row %+v", got[0])
	}
	for _, r := range got {
		if r.ImageRef == "ghcr.io/o/a:1" && (r.LastOKAt != nil || r.RemoteDigest != "") {
			t.Fatalf("new error row %+v", r)
		}
	}
}

func TestPutRefChecks(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0).UTC()
	ref := "docker.io/library/nginx:1"
	if err := s.PutChecks(ctx, "local", []UpdateCheckRow{
		{ImageRef: ref, ImageID: b1Digest('1'), Status: CheckAvailable, CheckedAt: at},
		{ImageRef: "ghcr.io/o/a:1", ImageID: b1Digest('2'), Status: CheckCurrent, CheckedAt: at},
	}, true); err != nil {
		t.Fatal(err)
	}
	// The container was updated: the ref now runs another image ID.
	if err := s.PutRefChecks(ctx, "local", ref, []UpdateCheckRow{{ImageRef: ref, ImageID: b1Digest('3'),
		Status: CheckCurrent, CheckedAt: at}}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Checks(ctx, "local")
	if len(got) != 2 || got[0].ImageRef != ref || got[0].ImageID != b1Digest('3') || got[1].ImageRef != "ghcr.io/o/a:1" {
		t.Fatalf("got %+v", got)
	}
	if err := s.PutRefChecks(ctx, "local", ref, []UpdateCheckRow{{ImageRef: "other:1", ImageID: b1Digest('3')}}); err == nil {
		t.Fatal("foreign ref accepted")
	}
}

func TestIgnoresAndCascade(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0).UTC()
	if _, err := s.CreateHost(ctx, "aaaaaaaaaaaa", "nas"); err != nil {
		t.Fatal(err)
	}
	ref := "docker.io/library/nginx:1"
	if err := s.Ignore(ctx, "aaaaaaaaaaaa", ref, b1Digest('b'), 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Ignore(ctx, "aaaaaaaaaaaa", ref, b1Digest('b'), 0); err != nil {
		t.Fatalf("second ignore: %v", err)
	}
	ig, err := s.Ignored(ctx, "aaaaaaaaaaaa")
	if err != nil || len(ig) != 1 || !ig[[2]string{ref, b1Digest('b')}] {
		t.Fatalf("ignored %v %v", ig, err)
	}
	if ig, _ := s.Ignored(ctx, "local"); len(ig) != 0 {
		t.Fatalf("other host sees %v", ig)
	}
	if err := s.Unignore(ctx, "aaaaaaaaaaaa", ref, b1Digest('b')); err != nil {
		t.Fatal(err)
	}
	if err := s.Unignore(ctx, "aaaaaaaaaaaa", ref, b1Digest('b')); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second unignore: %v", err)
	}
	// Host delete cascades both tables.
	_ = s.Ignore(ctx, "aaaaaaaaaaaa", ref, b1Digest('c'), 0)
	if err := s.PutChecks(ctx, "aaaaaaaaaaaa", []UpdateCheckRow{{ImageRef: ref, ImageID: b1Digest('1'),
		Status: CheckCurrent, CheckedAt: at}}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHost(ctx, "aaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Checks(ctx, "aaaaaaaaaaaa"); len(got) != 0 {
		t.Fatalf("checks left %+v", got)
	}
	if ig, _ := s.Ignored(ctx, "aaaaaaaaaaaa"); len(ig) != 0 {
		t.Fatalf("ignores left %v", ig)
	}
}

func TestIgnoreCap(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range MaxIgnoresPerHost {
		if _, err := tx.ExecContext(ctx, `INSERT INTO update_ignores (host_id, image_ref, digest, created_at) VALUES ('local', 'x:1', ?, 0)`,
			fmt.Sprintf("sha256:%064x", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := s.Ignore(ctx, "local", "x:1", b1Digest('f'), 0); !errors.Is(err, ErrTooManyIgnores) {
		t.Fatalf("over the cap: %v", err)
	}
}

// Ignore runs next to other writers (the checker, a job's log) without
// failing: a transaction that reads first and then writes is refused at
// once by SQLite while another writer is active, whatever the busy timeout.
func TestIgnoreWaitsForAnotherWriter(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	whileWriting(t, s, func() error { return s.Ignore(ctx, "local", "x:1", b1Digest('a'), 0) })
	if ig, err := s.Ignored(ctx, "local"); err != nil || len(ig) != 1 {
		t.Fatalf("%v %v", ig, err)
	}
}

// Every one of many writes at the same time is stored once. The number of
// commits is small on purpose: each waits for the disk, and SQLite may let
// one writer wait until all the others are done, which a slow disk makes
// longer than the busy timeout.
func TestIgnoreConcurrentWriters(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	const n, each = 4, 5
	var wg sync.WaitGroup
	errs := make(chan error, 2*n*each)
	for w := range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := range each {
				if err := s.Ignore(ctx, "local", fmt.Sprintf("x:%d", w), fmt.Sprintf("sha256:%064x", i), 0); err != nil {
					errs <- err
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := range each {
				if _, err := s.db.ExecContext(ctx, `INSERT INTO update_ignores (host_id, image_ref, digest, created_at) VALUES ('local', ?, ?, 0)`,
					fmt.Sprintf("y:%d", w), fmt.Sprintf("sha256:%064x", i)); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent write: %v", err)
	}
	ig, err := s.Ignored(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	if len(ig) != 2*n*each {
		t.Fatalf("%d ignores, want %d", len(ig), 2*n*each)
	}
	// Ignoring twice is still not an error.
	if err := s.Ignore(ctx, "local", "x:0", fmt.Sprintf("sha256:%064x", 0), 0); err != nil {
		t.Fatal(err)
	}
}

func TestPutCheckRunPrunesUnseenAndKeepsUnfinished(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0).UTC()
	k := func(i int) [2]string {
		return [2]string{fmt.Sprintf("ghcr.io/o/r%d:1", i), fmt.Sprintf("sha256:%064x", i)}
	}
	row := func(i int, status string) UpdateCheckRow {
		return UpdateCheckRow{ImageRef: k(i)[0], ImageID: k(i)[1], Status: status, RemoteDigest: b1Digest('b'), CheckedAt: at}
	}
	if err := s.PutChecks(ctx, "local", []UpdateCheckRow{row(1, CheckAvailable), row(2, CheckCurrent), row(3, CheckCurrent)}, true); err != nil {
		t.Fatal(err)
	}
	// A run that saw 1, 2 and 4 but finished only 4: 3 is gone, 1 and 2
	// keep their last result.
	if err := s.PutCheckRun(ctx, "local", []UpdateCheckRow{row(4, CheckCurrent)}, [][2]string{k(1), k(2), k(4)}, at); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Checks(ctx, "local")
	if len(got) != 3 || got[0].ImageRef != k(1)[0] || got[0].Status != CheckAvailable || got[2].ImageRef != k(4)[0] {
		t.Fatalf("got %+v", got)
	}
	// Nothing seen: everything goes.
	if err := s.PutCheckRun(ctx, "local", nil, nil, at); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Checks(ctx, "local"); len(got) != 0 {
		t.Fatalf("left %d", len(got))
	}
}

func TestCheckRowsCappedPerHost(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateHost(ctx, "aaaaaaaaaaaa", "nas"); err != nil {
		t.Fatal(err)
	}
	base := time.Unix(1_800_000_000, 0).UTC()
	rows := make([]UpdateCheckRow, 0, MaxCheckRowsPerHost+10)
	for i := range MaxCheckRowsPerHost + 10 {
		rows = append(rows, UpdateCheckRow{ImageRef: fmt.Sprintf("ghcr.io/o/r%d:1", i), ImageID: fmt.Sprintf("sha256:%064x", i),
			Status: CheckCurrent, CheckedAt: base.Add(time.Duration(i) * time.Second)})
	}
	if err := s.PutChecks(ctx, "aaaaaaaaaaaa", rows[:5], false); err != nil {
		t.Fatal(err)
	}
	// Not pruned (an incomplete run), yet capped: the 10 oldest go.
	if err := s.PutChecks(ctx, "local", rows, false); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Checks(ctx, "local")
	if len(got) != MaxCheckRowsPerHost {
		t.Fatalf("%d rows", len(got))
	}
	for _, r := range got {
		if r.CheckedAt.Before(base.Add(10 * time.Second)) {
			t.Fatalf("an old row was kept: %+v", r)
		}
	}
	// Another host is not affected by this host's cap.
	if other, _ := s.Checks(ctx, "aaaaaaaaaaaa"); len(other) != 5 {
		t.Fatalf("other host has %d rows", len(other))
	}
}
