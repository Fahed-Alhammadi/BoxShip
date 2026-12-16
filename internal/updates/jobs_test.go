package updates

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestJobLocks(t *testing.T) {
	js := NewJobs(JobsConfig{Logger: quietLogger()})
	ctx := context.Background()
	a, err := js.Start(ctx, JobContainer, "local", "web", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.ID()) != 16 {
		t.Fatalf("id %q", a.ID())
	}
	// One job per host, whatever the kind.
	for _, k := range []JobKind{JobContainer, JobStack, JobHostAll, JobRollbackContainer, JobRollbackStack, JobAgent} {
		if _, err := js.Start(ctx, k, "local", "x", 1); !errors.Is(err, ErrHostBusy) {
			t.Errorf("%s on a busy host: %v", k, err)
		}
	}
	// Another host is free.
	b, err := js.Start(ctx, JobAgent, "aaaaaaaaaaaa", "boxship", 1)
	if err != nil {
		t.Fatal(err)
	}
	// A global job waits for every host job.
	if _, err := js.Start(ctx, JobServer, "local", "boxship", 1); !errors.Is(err, ErrUpdatesRunning) {
		t.Fatalf("server while hosts busy: %v", err)
	}
	if _, err := js.Start(ctx, JobAgentsAll, "", "agents", 1); !errors.Is(err, ErrUpdatesRunning) {
		t.Fatalf("agents-all while hosts busy: %v", err)
	}
	a.Finish(JobDone, nil)
	b.Finish(JobFailed, errors.New("boom"))
	<-a.Done()
	g, err := js.Start(ctx, JobAgentsAll, "", "agents", 1)
	if err != nil {
		t.Fatal(err)
	}
	// The global lock blocks every host and every other global job.
	for _, c := range []struct {
		kind JobKind
		host string
	}{{JobContainer, "local"}, {JobStack, "bbbbbbbbbbbb"}, {JobServer, "local"}, {JobAgentsAll, ""}} {
		if _, err := js.Start(ctx, c.kind, c.host, "x", 1); !errors.Is(err, ErrSelfUpdateBusy) {
			t.Errorf("%s during a global job: %v", c.kind, err)
		}
	}
	if r, ok := js.Running("local"); !ok || r.ID != g.ID() {
		t.Fatalf("running %+v %v", r, ok)
	}
	g.Finish(JobDone, nil)
	if _, ok := js.Running("local"); ok {
		t.Fatal("still running")
	}
	if _, err := js.Start(ctx, JobContainer, "", "x", 1); err == nil {
		t.Fatal("job without a host accepted")
	}
	if _, err := js.Start(ctx, "nope", "local", "x", 1); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestJobPersistence(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	js := NewJobs(JobsConfig{Store: st, Logger: quietLogger(), SaveEvery: 10 * time.Millisecond})
	h, err := js.Start(ctx, JobContainer, "local", "web", 0)
	if err != nil {
		t.Fatal(err)
	}
	// Saved at start.
	rec, err := st.Job(ctx, h.ID())
	if err != nil || rec.Status != "running" || rec.StartedBy != nil {
		t.Fatalf("at start %+v %v", rec, err)
	}
	h.Log(LevelInfo, "pulling %s", "nginx@sha256:…")
	h.SetItems([]JobItem{{Kind: JobContainer, Target: "a"}, {Kind: JobStack, Target: "b"}})
	h.SetItem(0, JobDone, nil)
	// Saved while it runs.
	deadline := time.Now().Add(2 * time.Second)
	for {
		rec, _ = st.Job(ctx, h.ID())
		if strings.Contains(string(rec.Detail), "pulling") && strings.Contains(string(rec.Detail), `"pending"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not saved while running: %s", rec.Detail)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Get reads the running job from memory.
	h.Log(LevelWarn, "second")
	if j, _ := js.Get(ctx, h.ID()); len(j.Steps) != 2 || j.Steps[1].Level != LevelWarn || j.Items[0].Status != JobDone {
		t.Fatalf("running job %+v", j)
	}
	h.Finish(JobRolledBack, errors.New("verify failed: unhealthy; the old container was restored"))
	h.Finish(JobDone, nil) // ignored
	h.Log(LevelInfo, "after the end")
	j, err := js.Get(ctx, h.ID())
	if err != nil || j.Status != JobRolledBack || j.EndedAt == nil || len(j.Steps) != 2 ||
		!strings.Contains(j.Error, "restored") || len(j.Items) != 2 {
		t.Fatalf("finished job %+v %v", j, err)
	}
	list, _ := js.HostJobs(ctx, "local", 20)
	if len(list) != 1 || list[0].ID != h.ID() {
		t.Fatalf("host jobs %+v", list)
	}
	if _, err := js.Get(ctx, "0000000000000000"); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestJobInitInterruptsAndPrunes(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	old := NewJobs(JobsConfig{Store: st, Logger: quietLogger(), Keep: 3})
	running, _ := old.Start(ctx, JobContainer, "local", "web", 0)
	// A second registry (as after a restart) runs the server job.
	js := NewJobs(JobsConfig{Store: st, Logger: quietLogger(), Keep: 3})
	srv, err := js.Start(ctx, JobServer, "local", "boxship", 0)
	if err != nil {
		t.Fatal(err)
	}
	srv.Log(LevelInfo, "helper started")
	srv.Finish(JobHandedOver, nil)
	if j, _ := js.Get(ctx, srv.ID()); j.Status != JobHandedOver {
		t.Fatalf("handed over %+v", j)
	}
	// A handed-over job keeps the global lock and ignores Finish.
	if _, err := js.Start(ctx, JobContainer, "local", "x", 0); !errors.Is(err, ErrSelfUpdateBusy) {
		t.Fatalf("lock after hand-over: %v", err)
	}
	srv.Finish(JobFailed, nil)
	if j, _ := js.Get(ctx, srv.ID()); j.Status != JobHandedOver {
		t.Fatalf("Finish ended a handed-over job: %+v", j)
	}

	// "Restart": a new registry on the same store.
	next := NewJobs(JobsConfig{Store: st, Logger: quietLogger(), Keep: 3})
	if err := next.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if j, _ := next.Get(ctx, running.ID()); j.Status != JobInterrupted || j.EndedAt == nil {
		t.Fatalf("running job after restart %+v", j)
	}
	handed, _ := next.HandedOverJobs(ctx)
	if len(handed) != 1 || handed[0].ID != srv.ID() || len(handed[0].Steps) != 1 {
		t.Fatalf("handed-over jobs %+v", handed)
	}
	if err := next.Complete(ctx, running.ID(), JobDone, ""); err == nil {
		t.Fatal("Complete accepted a job that was not handed over")
	}
	if err := next.Complete(ctx, srv.ID(), JobRolledBack, "the new version was not healthy"); err != nil {
		t.Fatal(err)
	}
	if j, _ := next.Get(ctx, srv.ID()); j.Status != JobRolledBack || j.Error != "the new version was not healthy" || j.EndedAt == nil {
		t.Fatalf("completed %+v", j)
	}
	// In memory, Complete releases the lock.
	srv.mu.Lock()
	srvDone := srv.done
	srv.mu.Unlock()
	if err := js.Complete(ctx, srv.ID(), JobDone, ""); err != nil {
		t.Fatal(err)
	}
	<-srvDone
	if _, err := js.Start(ctx, JobContainer, "local", "x", 0); err != nil {
		t.Fatalf("lock not released: %v", err)
	}
}

func TestJobStepCaps(t *testing.T) {
	js := NewJobs(JobsConfig{Logger: quietLogger()})
	h, _ := js.Start(context.Background(), JobContainer, "local", "web", 1)
	defer h.Finish(JobDone, nil)
	h.Log(LevelInfo, "%s", strings.Repeat("é", MaxStepText)) // 2 bytes each
	h.Log("weird", "level")
	for i := range 1000 {
		h.Log(LevelInfo, "line %d", i)
	}
	j := h.Snapshot()
	if len(j.Steps) != MaxSteps {
		t.Fatalf("%d steps", len(j.Steps))
	}
	if first := j.Steps[0].Text; len(first) > MaxStepText || !utf8.ValidString(first) {
		t.Fatalf("first step %d bytes, valid %v", len(first), utf8.ValidString(first))
	}
	if j.Steps[1].Level != LevelInfo {
		t.Fatalf("unknown level kept: %q", j.Steps[1].Level)
	}
	if j.Steps[headSteps].Text != "… 703 lines left out" {
		t.Fatalf("marker %q", j.Steps[headSteps].Text)
	}
	if j.Steps[MaxSteps-1].Text != "line 999" || j.Steps[headSteps+1].Text != "line 721" {
		t.Fatalf("tail %q … %q", j.Steps[headSteps+1].Text, j.Steps[MaxSteps-1].Text)
	}
	if rec := recordOf(j); len(rec.Detail) > store.MaxJobDetail {
		t.Fatalf("detail %d bytes", len(rec.Detail))
	}
	items := make([]JobItem, MaxJobItems+10)
	h.SetItems(items)
	if n := len(h.Snapshot().Items); n != MaxJobItems {
		t.Fatalf("%d items", n)
	}
}

// Whoever sees a job ended can start the next one at once: its OnEnd hooks
// (a stack lock) have run and its host slot is free before the final status
// is visible. (CI once saw "done" while the host was still busy.)
func TestJobFreesLocksBeforeItShowsEnded(t *testing.T) {
	js := NewJobs(JobsConfig{Logger: quietLogger()})
	ctx := context.Background()
	h, err := js.Start(ctx, JobContainer, "local", "web", 1)
	if err != nil {
		t.Fatal(err)
	}
	var hookRan atomic.Bool
	var sawEndedEarly atomic.Bool
	h.OnEnd(func() {
		if h.Snapshot().Status.Final() {
			sawEndedEarly.Store(true)
		}
		hookRan.Store(true)
	})
	stop := make(chan struct{})
	watched := make(chan struct{})
	go func() { // a client polling the job and starting the next one as soon as it sees it ended
		defer close(watched)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if h.Snapshot().Status.Final() {
				if !hookRan.Load() {
					t.Error("job shown ended before its OnEnd hook ran")
				}
				next, err := js.Start(ctx, JobContainer, "local", "db", 1)
				if err != nil {
					t.Errorf("next job right after the end: %v", err)
					return
				}
				next.Finish(JobDone, nil)
				return
			}
		}
	}()
	h.Finish(JobDone, nil)
	select {
	case <-watched:
	case <-time.After(5 * time.Second):
		close(stop)
		t.Fatal("never saw the job end")
	}
	if sawEndedEarly.Load() {
		t.Fatal("the hook ran after the job was already shown ended")
	}
}

// TestJobStartChecked: the check runs while the host is locked; when it
// fails no job is saved or announced and the host is free again.
func TestJobStartChecked(t *testing.T) {
	st := openStore(t)
	js := NewJobs(JobsConfig{Store: st, Logger: quietLogger()})
	var events atomic.Int32
	js.Watch(func(JobEvent) { events.Add(1) })
	ctx := context.Background()
	refused := errors.New("changed")
	_, err := js.StartChecked(ctx, JobHostAll, "local", "local", 0, func(context.Context) error {
		if _, err := js.Start(ctx, JobContainer, "local", "web", 1); !errors.Is(err, ErrHostBusy) {
			t.Errorf("host not locked during the check: %v", err)
		}
		return refused
	})
	if !errors.Is(err, refused) {
		t.Fatalf("err %v", err)
	}
	if jobs, err := js.HostJobs(ctx, "local", 10); err != nil || len(jobs) != 0 || events.Load() != 0 {
		t.Fatalf("jobs %+v %v, events %d", jobs, err, events.Load())
	}
	h, err := js.StartChecked(ctx, JobHostAll, "local", "local", 0, func(context.Context) error { return nil })
	if err != nil {
		t.Fatalf("host still locked: %v", err)
	}
	h.Finish(JobDone, nil)
}
