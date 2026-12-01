package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestJobRoundTrip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	by := int64(1)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, is_admin, created_at) VALUES (1, 'admin', 'h', 1, ?)`, formatTime(time.Now())); err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1_800_000_000, 0).UTC()
	j := JobRecord{ID: "0123456789abcdef", Kind: "container", HostID: "local", Target: "web", Status: JobRunning,
		Detail: []byte(`{"steps":[]}`), StartedBy: &by, StartedAt: start}
	if err := s.SaveJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	got, err := s.Job(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "container" || got.HostID != "local" || got.Target != "web" || got.Status != JobRunning ||
		string(got.Detail) != `{"steps":[]}` || got.StartedBy == nil || *got.StartedBy != 1 || !got.StartedAt.Equal(start) || got.EndedAt != nil {
		t.Fatalf("got %+v", got)
	}
	// Upsert: the end replaces the row.
	end := start.Add(time.Minute)
	j.Status, j.Error, j.EndedAt = JobFailed, "boom", &end
	if err := s.SaveJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Job(ctx, j.ID)
	if got.Status != JobFailed || got.Error != "boom" || got.EndedAt == nil || !got.EndedAt.Equal(end) {
		t.Fatalf("after end %+v", got)
	}
	// agents-all has no host; nil detail stores {}.
	if err := s.SaveJob(ctx, JobRecord{ID: "fedcba9876543210", Kind: "agents-all", Status: JobDone, StartedAt: start}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Job(ctx, "fedcba9876543210")
	if got.HostID != "" || string(got.Detail) != "{}" || got.StartedBy != nil {
		t.Fatalf("agents-all %+v", got)
	}
	if _, err := s.Job(ctx, "0000000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing job: %v", err)
	}
	// The detail is capped.
	j.Detail = []byte(`{"x":"` + strings.Repeat("a", MaxJobDetail) + `"}`)
	if err := s.SaveJob(ctx, j); !errors.Is(err, ErrJobTooLarge) {
		t.Fatalf("oversized detail: %v", err)
	}
	// An unknown status is refused by the schema.
	if err := s.SaveJob(ctx, JobRecord{ID: "1111111111111111", Kind: "x", Status: "weird", StartedAt: start}); err == nil {
		t.Fatal("bad status accepted")
	}
}

func TestHostJobsInterruptAndPrune(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	base := time.Unix(1_800_000_000, 0).UTC()
	save := func(i int, host, status string) {
		t.Helper()
		if err := s.SaveJob(ctx, JobRecord{ID: fmt.Sprintf("%016x", i), Kind: "container", HostID: host,
			Status: status, StartedAt: base.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 6; i++ {
		save(i, "local", JobDone)
	}
	save(7, "local", JobRunning)
	save(8, "", JobHandedOver)

	jobs, err := s.HostJobs(ctx, "local", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || jobs[0].ID != fmt.Sprintf("%016x", 7) || jobs[2].ID != fmt.Sprintf("%016x", 5) {
		t.Fatalf("host jobs %+v", jobs)
	}
	recent, _ := s.RecentJobs(ctx, 10, "agents-all", "container")
	if len(recent) != 8 {
		t.Fatalf("recent %d", len(recent))
	}

	now := base.Add(time.Hour)
	n, err := s.InterruptRunningJobs(ctx, now)
	if err != nil || n != 1 {
		t.Fatalf("interrupt: %d %v", n, err)
	}
	j7, _ := s.Job(ctx, fmt.Sprintf("%016x", 7))
	if j7.Status != JobInterrupted || j7.EndedAt == nil || !j7.EndedAt.Equal(now) || j7.Error != InterruptedJobError {
		t.Fatalf("interrupted %+v", j7)
	}
	j8, _ := s.Job(ctx, fmt.Sprintf("%016x", 8))
	if j8.Status != JobHandedOver {
		t.Fatalf("handed-over job touched: %+v", j8)
	}
	handed, _ := s.JobsWithStatus(ctx, JobHandedOver)
	if len(handed) != 1 {
		t.Fatalf("handed-over %v", handed)
	}

	// Prune keeps the newest 3, and never a handed-over job.
	save(9, "local", JobRunning)
	if err := s.PruneJobs(ctx, 3); err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, _ := s.db.QueryContext(ctx, `SELECT id FROM update_jobs ORDER BY started_at`)
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		left = append(left, id)
	}
	rows.Close()
	want := []string{fmt.Sprintf("%016x", 7), fmt.Sprintf("%016x", 8), fmt.Sprintf("%016x", 9)}
	if strings.Join(left, ",") != strings.Join(want, ",") {
		t.Fatalf("after prune %v, want %v", left, want)
	}
}
