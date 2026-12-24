package updates

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// cutAPI is an agent's engine whose connection can drop: from then on no
// call reaches it.
type cutAPI struct {
	*dockertest.FakeAPI
	mu   sync.Mutex
	down bool
	// after drops the connection once this call was made ("stop", "rename",
	// "create", "tag <reference>"); its answer is lost.
	after string
}

var errCut = errors.New("the agent is not connected")

func (a *cutAPI) set(down bool, after string) {
	a.mu.Lock()
	a.down, a.after = down, after
	a.mu.Unlock()
}

// call runs fn unless the connection is down.
func (a *cutAPI) call(name string, fn func() error) error {
	a.mu.Lock()
	if a.down {
		a.mu.Unlock()
		return errCut
	}
	last := a.after == name
	a.down = last
	a.mu.Unlock()
	err := fn()
	if last {
		return errCut
	}
	return err
}

func (a *cutAPI) Ping(ctx context.Context) (out docker.EngineInfo, err error) {
	err = a.call("ping", func() (err error) { out, err = a.FakeAPI.Ping(ctx); return })
	return
}
func (a *cutAPI) ListContainers(ctx context.Context, all bool) (out []docker.ContainerSummary, err error) {
	err = a.call("list", func() (err error) { out, err = a.FakeAPI.ListContainers(ctx, all); return })
	return
}
func (a *cutAPI) InspectContainer(ctx context.Context, id string) (out docker.ContainerDetails, err error) {
	err = a.call("inspect", func() (err error) { out, err = a.FakeAPI.InspectContainer(ctx, id); return })
	return
}
func (a *cutAPI) ContainerAction(ctx context.Context, id string, act docker.Action) error {
	return a.call(string(act), func() error { return a.FakeAPI.ContainerAction(ctx, id, act) })
}
func (a *cutAPI) RenameContainer(ctx context.Context, id, name string) error {
	return a.call("rename", func() error { return a.FakeAPI.RenameContainer(ctx, id, name) })
}
func (a *cutAPI) RemoveContainer(ctx context.Context, id string, force, volumes bool) error {
	return a.call("remove", func() error { return a.FakeAPI.RemoveContainer(ctx, id, force, volumes) })
}
func (a *cutAPI) CreateContainer(ctx context.Context, r docker.CreateRequest) (id string, w []string, err error) {
	err = a.call("create", func() (err error) { id, w, err = a.FakeAPI.CreateContainer(ctx, r); return })
	return
}
func (a *cutAPI) ImageMeta(ctx context.Context, ref string) (out docker.ImageMeta, err error) {
	err = a.call("image", func() (err error) { out, err = a.FakeAPI.ImageMeta(ctx, ref); return })
	return
}
func (a *cutAPI) TagImage(ctx context.Context, id, ref string) error {
	return a.call("tag "+ref, func() error { return a.FakeAPI.TagImage(ctx, id, ref) })
}
func (a *cutAPI) RemoveImage(ctx context.Context, ref string, force bool) (out docker.RemoveReport, err error) {
	err = a.call("untag", func() (err error) { out, err = a.FakeAPI.RemoveImage(ctx, ref, force); return })
	return
}

// cut puts the env's engine behind a connection that can drop.
func (e *b2Env) cut() *cutAPI {
	a := &cutAPI{FakeAPI: e.fake}
	e.reg.apis[hosts.LocalID] = a
	return a
}

func (e *b2Env) recover() {
	e.t.Helper()
	if err := e.u.Recover(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

func (e *b2Env) job(id string) store.JobRecord {
	e.t.Helper()
	rec, err := e.st.Job(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return rec
}

// planned starts a job with an open container plan of "web" and moves the
// tag: the server stops while docker.Recreate stops the old container.
func (e *b2Env) planned(wasRunning bool) (id string, j *JobHandle) {
	e.t.Helper()
	state := "running"
	if !wasRunning {
		state = "exited"
	}
	id = e.nginx(state, nil)
	e.image(b2N, "", "nginx@"+b2D2)
	j = e.start(JobContainer, "web")
	if _, err := e.u.beginPlan(e.ctx, j); err != nil {
		e.t.Fatal(err)
	}
	for _, pe := range []planEntry{
		{Kind: planTag, Ref: b2Ref, Before: b2O, After: b2N},
		{Kind: planContainer, Name: "web", OldID: id, Before: b2O, After: b2N, WasRunning: wasRunning},
	} {
		if err := e.u.addPlan(e.ctx, j, pe); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := e.fake.TagImage(e.ctx, b2N, b2Ref); err != nil {
		e.t.Fatal(err)
	}
	return id, j
}

func TestRecoverStartsContainerStoppedUnderItsOwnName(t *testing.T) {
	e := b2NewEnv(t)
	id, j := e.planned(true)
	if err := e.fake.ContainerAction(e.ctx, id, docker.Stop); err != nil {
		t.Fatal(err)
	}
	j.Finish(JobInterrupted, nil)
	e.recover()
	if web := e.mustContainer("web"); web.ID != id || web.State != "running" {
		t.Fatalf("web %+v", web)
	}
	if e.tagOf("nginx:1.27") != b2O {
		t.Fatal("tag not put back")
	}
	if rec := e.job(j.ID()); !strings.Contains(rec.Error, "started again") {
		t.Fatalf("error %q", rec.Error)
	}
	if !e.u.recovery.isIdle() {
		t.Fatal("still looking for work")
	}
}

func TestRecoverWaitsForAStopInProgress(t *testing.T) {
	e := b2NewEnv(t)
	id, j := e.planned(true)
	j.Finish(JobInterrupted, nil)
	e.recover() // the engine still lists it as running
	if rec := e.job(j.ID()); !needsRecovery(rec) || strings.Contains(string(rec.Detail), recoveryPrefix) {
		t.Fatalf("handled too early: %s", rec.Detail)
	}
	if e.u.recovery.isIdle() {
		t.Fatal("not tried again")
	}
	if err := e.fake.ContainerAction(e.ctx, id, docker.Stop); err != nil { // the stop ends
		t.Fatal(err)
	}
	e.recover()
	if web := e.mustContainer("web"); web.State != "running" {
		t.Fatalf("web %+v", web)
	}

	// Another one whose stop never reached the engine.
	e = b2NewEnv(t)
	id, j = e.planned(true)
	j.Finish(JobInterrupted, nil)
	e.recover()
	e.advance(defaultStopTimeout + stopMargin + time.Second)
	e.recover()
	rec := e.job(j.ID())
	if needsRecovery(rec) || !strings.Contains(rec.Error, "is running") || e.mustContainer("web").ID != id || e.tagOf("nginx:1.27") != b2O {
		t.Fatalf("after the grace: %q", rec.Error)
	}
}

func TestRecoverLeavesStoppedContainerStopped(t *testing.T) {
	e := b2NewEnv(t)
	_, j := e.planned(false)
	j.Finish(JobInterrupted, nil)
	e.recover()
	if web := e.mustContainer("web"); web.State != "exited" {
		t.Fatalf("web %+v", web)
	}
}

// A container the user created or started since under the same name is
// never removed.
func TestRecoverNeverRemovesAForeignContainer(t *testing.T) {
	for _, state := range []string{"running", "exited"} {
		t.Run(state, func(t *testing.T) {
			e := b2NewEnv(t)
			_, j := b2Interrupt(t, e, false)
			created := e.mustContainer("web")
			if err := e.fake.RemoveContainer(e.ctx, created.ID, true, false); err != nil {
				t.Fatal(err)
			}
			e.image(b2N3, "other:1", "")
			mine := e.container("web", "other:1", b2N3, state, nil)
			e.recover()
			if web := e.mustContainer("web"); web.ID != mine || web.State != state {
				t.Fatalf("web %+v", web)
			}
			if rec := e.job(j.ID()); needsRecovery(rec) || !strings.Contains(rec.Error, "To go back: docker rm -f web && docker rename web-bs-old-1234abcd web") {
				t.Fatalf("error %q", rec.Error)
			}
		})
	}
}

// The connection drops during an update: the job fails, and the container
// is put back as soon as the host answers, at every point it can happen.
func TestRecoverAfterLostConnection(t *testing.T) {
	for _, at := range []string{"stop", "rename", "create", "tag " + b2Ref} {
		t.Run(at, func(t *testing.T) {
			e := b2NewEnv(t)
			id := e.nginx("running", nil)
			a := e.cut()
			a.set(false, at)
			job, err := e.updateWeb(b2D2)
			if err == nil || job.Status != JobFailed {
				t.Fatalf("%v %s", err, job.Status)
			}
			if !needsRecovery(e.job(job.ID)) || e.u.recovery.isIdle() {
				t.Fatal("nothing left to recover")
			}
			if err := e.u.Recover(e.ctx); err == nil {
				t.Fatal("recovered without a connection")
			}
			a.set(false, "")
			e.advance(time.Minute) // past any stop still in progress
			e.recover()
			if web := e.mustContainer("web"); web.ID != id || web.State != "running" || web.ImageID != b2O {
				t.Fatalf("web %+v", web)
			}
			e.noLeftovers()
			if e.tagOf("nginx:1.27") != b2O || e.tagOf("boxship-rollback:c.web") != "" {
				t.Fatal("tags not put back")
			}
			rec := e.job(job.ID)
			if rec.Status != string(JobFailed) || needsRecovery(rec) || strings.Contains(rec.Error, "the server stopped") ||
				!strings.Contains(string(rec.Detail), recoveryPrefix) {
				t.Fatalf("job %q\n%s", rec.Error, rec.Detail)
			}
			if !e.u.recovery.isIdle() {
				t.Fatal("still looking for work")
			}
		})
	}
}

// Run tries again on its own once the host is back.
func TestRunRecoversWhenTheHostReturns(t *testing.T) {
	e := b2NewEnv(t)
	e.u.cfg.RecoverEvery = 5 * time.Millisecond
	id := e.nginx("running", nil)
	a := e.cut()
	a.set(false, "rename")
	if _, err := e.updateWeb(b2D2); err == nil {
		t.Fatal("updated")
	}
	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.u.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	time.Sleep(30 * time.Millisecond)
	a.set(false, "")
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if c, ok := e.fake.Container("web"); ok && c.ID == id && c.State == "running" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("not recovered")
		}
	}
}

// An open update that a later one of the same references has passed is not
// undone; one of other references does not count.
func TestRecoverKeepsANewerStackUpdate(t *testing.T) {
	open := func(e *b2StackEnv) *JobHandle {
		j := e.start(JobStack, "blog")
		if _, err := e.u.beginPlan(e.ctx, j); err != nil {
			t.Fatal(err)
		}
		if err := e.u.addPlan(e.ctx, j, planEntry{Kind: planTag, Ref: b2AppRef, Before: b2O, After: b2N}); err != nil {
			t.Fatal(err)
		}
		e.image(b2N, "", "app@"+b2AppD2)
		if err := e.fake.TagImage(e.ctx, b2N, b2AppRef); err != nil {
			t.Fatal(err)
		}
		j.Finish(JobInterrupted, nil)
		return j
	}
	later := func(e *b2StackEnv, ref string) {
		e.advance(time.Minute)
		j := e.start(JobStack, "blog")
		done, _ := e.u.beginPlan(e.ctx, j)
		if err := e.u.addPlan(e.ctx, j, planEntry{Kind: planTag, Ref: ref, Before: b2N, After: b2N}); err != nil {
			t.Fatal(err)
		}
		done()
		j.Finish(JobDone, nil)
	}
	e := b2NewStackEnv(t, nil)
	j := open(e)
	later(e, b2AppRef)
	e.recover()
	if rec := e.job(j.ID()); e.tagOf("app:1") != b2N || !strings.Contains(rec.Error, "a later update used "+b2AppRef) {
		t.Fatalf("app:1 = %s, %q", e.tagOf("app:1"), rec.Error)
	}

	e = b2NewStackEnv(t, nil)
	open(e)
	later(e, "docker.io/library/db:1")
	e.recover()
	if e.tagOf("app:1") != b2O {
		t.Fatal("an update of another image kept the tag")
	}

	// Deployed by hand since: the container runs the new image.
	e = b2NewStackEnv(t, map[string][2]string{"db": {"db:1", b2DB}})
	e.image(b2N, "", "")
	j = open(e)
	e.container("blog-app-1", "app:1", b2N, "running", map[string]string{stacks.LabelProject: "blog", stacks.LabelService: "app"})
	e.recover()
	if rec := e.job(j.ID()); e.tagOf("app:1") != b2N || !strings.Contains(rec.Error, "blog-app-1 already uses the image") {
		t.Fatalf("app:1 = %s, %q", e.tagOf("app:1"), rec.Error)
	}
}

// A new update of a host recovers what an earlier one left first.
func TestUpdateRecoversFirst(t *testing.T) {
	e := b2NewEnv(t)
	oldCID, j := b2Interrupt(t, e, false)
	e.advance(time.Minute)
	e.fake.RegistryImages[b2D2] = dockertest.Image{ID: b2N}
	job, err := e.updateWeb(b2D2)
	if err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if web := e.mustContainer("web"); web.ID == oldCID || web.ImageID != b2N || web.State != "running" {
		t.Fatalf("web %+v", web)
	}
	e.noLeftovers()
	if needsRecovery(e.job(j.ID())) {
		t.Fatal("the interrupted job is still open")
	}
	e.recover()
	if e.tagOf("nginx:1.27") != b2N || e.tagOf("boxship-rollback:c.web") != b2O {
		t.Fatal("the newer update was undone")
	}
}

// Several open updates in one job are all handled, and an item that could
// not be put back ends an Update all that would otherwise go on.
func TestUpdateAllStopsAtAnUnrestoredItem(t *testing.T) {
	e, _ := b2NewAllEnv(t)
	a := e.cut()
	a.set(false, "rename")
	j := e.start(JobHostAll, "local")
	err := e.u.UpdateAll(e.ctx, j, AllRequest{HostID: hosts.LocalID, KeepGoing: true,
		Stack: func(context.Context, string) (RedeployFunc, func(), error) { return e.redeploy, func() {}, nil }})
	job := j.Snapshot()
	if err == nil || job.Items[0].Status != JobFailed || job.Items[1].Status != JobSkipped {
		t.Fatalf("%v %+v", err, job.Items)
	}
	a.set(false, "")
	e.advance(time.Minute)
	e.recover()
	if c := e.mustContainer(job.Items[0].Target); c.State != "running" {
		t.Fatalf("%+v", c)
	}
	e.noLeftovers()
}

func TestRecoverSeveralOpenUpdatesOfOneJob(t *testing.T) {
	e := b2NewEnv(t)
	e.image(b2O, "", "")
	j := e.start(JobHostAll, "local")
	ids := map[string]string{}
	for i, name := range []string{"a", "b", "c"} {
		id := e.container(name, "x:1", b2O, "running", nil)
		ids[name] = id
		done, err := e.u.beginPlan(e.ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.u.addPlan(e.ctx, j, planEntry{Kind: planContainer, Name: name, OldID: id, Before: b2O, After: b2N, WasRunning: true}); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			done()
			continue
		}
		if err := e.fake.ContainerAction(e.ctx, id, docker.Stop); err != nil {
			t.Fatal(err)
		}
		if err := e.fake.RenameContainer(e.ctx, id, name+"-bs-old-12345678"); err != nil {
			t.Fatal(err)
		}
	}
	j.Finish(JobFailed, errors.New("the agent is not connected"))
	e.recover()
	for name, id := range ids {
		if c := e.mustContainer(name); c.ID != id || c.State != "running" {
			t.Fatalf("%s: %+v", name, c)
		}
	}
	rec := e.job(j.ID())
	if needsRecovery(rec) || strings.Count(string(rec.Detail), `"recovered":true`) != 2 {
		t.Fatalf("plan %s", rec.Detail)
	}
}

// An edit of a container is recovered like an update; one that ended leaves
// no trace.
func TestEditRecovery(t *testing.T) {
	recreate := func(e *b2Env) (bool, error) {
		ed, err := e.u.BeginEdit(e.ctx, hosts.LocalID, "web", "web", e.userID)
		if err != nil {
			t.Fatal(err)
		}
		defer ed.Close()
		req, _, err := docker.CurrentRequest(e.ctx, e.fake, "web")
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = docker.Recreate(e.ctx, ed.API(), ed.Container.Summary.ID, docker.SpecOf(req), docker.RecreateOptions{})
		return ed.End(e.ctx, err), err
	}
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if left, err := recreate(e); left || err != nil {
		t.Fatalf("%v %v", left, err)
	}
	if jobs, _ := e.st.HostJobs(e.ctx, hosts.LocalID, 10); len(jobs) != 0 {
		t.Fatalf("jobs %+v", jobs)
	}

	e = b2NewEnv(t)
	id := e.nginx("running", nil)
	a := e.cut()
	a.set(false, "create")
	if left, err := recreate(e); !left || err == nil {
		t.Fatalf("%v %v", left, err)
	}
	jobs, _ := e.jobs.HostJobs(e.ctx, hosts.LocalID, 10)
	if len(jobs) != 1 || jobs[0].Kind != JobEditContainer || jobs[0].Status != JobFailed {
		t.Fatalf("jobs %+v", jobs)
	}
	a.set(false, "")
	e.recover()
	if web := e.mustContainer("web"); web.ID != id || web.State != "running" {
		t.Fatalf("web %+v", web)
	}
	e.noLeftovers()

	// The server stops in the middle.
	e = b2NewEnv(t)
	id = e.nginx("running", nil)
	if _, err := e.u.BeginEdit(e.ctx, hosts.LocalID, "web", "", e.userID); err != nil {
		t.Fatal(err)
	}
	if err := e.fake.ContainerAction(e.ctx, id, docker.Stop); err != nil {
		t.Fatal(err)
	}
	next := NewJobs(JobsConfig{Store: e.st, Logger: quietLogger(), Now: e.clock})
	if err := next.Init(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.u.cfg.Jobs = next
	e.recover()
	if web := e.mustContainer("web"); web.ID != id || web.State != "running" {
		t.Fatalf("web %+v", web)
	}
}

func TestEditLocks(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	ed, err := e.u.BeginEdit(e.ctx, hosts.LocalID, "web", "", e.userID)
	if err != nil {
		t.Fatal(err)
	}
	// A BoxShip update waits; an update of something else does not.
	for _, kind := range []JobKind{JobServer, JobAgent, JobAgentsAll} {
		if _, err := e.jobs.Start(e.ctx, kind, hosts.LocalID, "boxship", 0); !errors.Is(err, ErrUpdatesRunning) {
			t.Fatalf("%s: %v", kind, err)
		}
	}
	j := e.start(JobContainer, "other")
	if list, _ := e.jobs.HostJobs(e.ctx, hosts.LocalID, 10); len(list) != 1 || list[0].ID != j.ID() {
		t.Fatalf("a running edit is listed: %+v", list)
	}
	j.Finish(JobDone, nil)
	if _, ok := e.u.lockHost(hosts.LocalID, recoveryLock); ok {
		t.Fatal("recovery during an edit")
	}
	ed.End(e.ctx, nil)
	srv := e.start(JobServer, "boxship")
	if _, err := e.u.BeginEdit(e.ctx, hosts.LocalID, "web", "", e.userID); !errors.Is(err, ErrSelfUpdateBusy) {
		t.Fatalf("edit during a BoxShip update: %v", err)
	}
	srv.Finish(JobDone, nil)
	release, _ := e.u.lockHost(hosts.LocalID, recoveryLock)
	if _, err := e.jobs.Start(e.ctx, JobContainer, hosts.LocalID, "web", 0); !errors.Is(err, ErrRecovering) || !errors.Is(err, ErrHostBusy) {
		t.Fatalf("job during recovery: %v", err)
	}
	release()
	// An edit that never says how it ended (a panic) stays open.
	ed, _ = e.u.BeginEdit(e.ctx, hosts.LocalID, "web", "", e.userID)
	ed.Close()
	if recs, _ := e.st.HostJobs(e.ctx, hosts.LocalID, 1); !needsRecovery(recs[0]) {
		t.Fatalf("%+v", recs)
	}
}

// The history is trimmed while the server runs, but never a job that still
// has something to recover.
func TestPruneKeepsJobsToRecover(t *testing.T) {
	e := b2NewEnv(t)
	e.jobs.cfg.Keep = 2
	_, open := e.planned(true)
	open.Finish(JobInterrupted, nil)
	for range 5 {
		e.advance(time.Second)
		e.start(JobStack, "x").Finish(JobDone, nil)
	}
	if err := e.jobs.Prune(e.ctx); err != nil {
		t.Fatal(err)
	}
	list, _ := e.st.HostJobs(e.ctx, hosts.LocalID, 100)
	if len(list) != 3 || list[2].ID != open.ID() {
		t.Fatalf("%d jobs left", len(list))
	}
}

func TestRunPrunesJobs(t *testing.T) {
	e := b2NewEnv(t)
	e.jobs.cfg.Keep = 2
	for range 5 {
		e.start(JobStack, "x").Finish(JobDone, nil)
	}
	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.u.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if list, _ := e.st.HostJobs(e.ctx, hosts.LocalID, 100); len(list) == 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("not trimmed")
		}
	}
}

// Deleting the user who started a job must not stop it from being saved.
func TestJobSurvivesItsUser(t *testing.T) {
	e := b2NewEnv(t)
	other, err := e.st.CreateUser(e.ctx, "gone", "x", true)
	if err != nil {
		t.Fatal(err)
	}
	j, err := e.jobs.Start(e.ctx, JobStack, hosts.LocalID, "blog", other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.DeleteUser(e.ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.u.addPlan(e.ctx, j, planEntry{Kind: planBegin}); err != nil {
		t.Fatal(err)
	}
	j.Finish(JobDone, nil)
	if rec := e.job(j.ID()); rec.Status != string(JobDone) || rec.StartedBy != nil {
		t.Fatalf("%+v", rec)
	}
}

// Saves of one job happen one after the other, in the order of their
// snapshots.
func TestJobSavesDoNotOverlap(t *testing.T) {
	e := b2NewEnv(t)
	j := e.start(JobStack, "blog")
	j.saveMu.Lock() // a periodic save took its snapshot and waits for the database
	ended := make(chan struct{})
	go func() { j.Finish(JobDone, nil); close(ended) }()
	select {
	case <-ended:
		t.Fatal("the final save went past an older one")
	case <-time.After(50 * time.Millisecond):
	}
	j.saveMu.Unlock()
	<-ended
	if rec := e.job(j.ID()); rec.Status != string(JobDone) {
		t.Fatalf("status %s", rec.Status)
	}
}

// startHook runs before the first container start that reaches the engine.
type startHook struct {
	docker.API
	before func()
}

func (a *startHook) ContainerAction(ctx context.Context, id string, act docker.Action) error {
	if act == docker.Start && a.before != nil {
		before := a.before
		a.before = nil
		before()
	}
	return a.API.ContainerAction(ctx, id, act)
}

// An update job that recovers what is open on its host leaves an edit that
// is still running alone: its half-replaced container is no leftover.
func TestJobRecoveryWaitsForRunningEdit(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	a := e.cut()
	all := e.start(JobHostAll, "local")

	// The first try loses the connection after its stop and stays open.
	ed, err := e.u.BeginEdit(e.ctx, hosts.LocalID, "web", "", e.userID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.fake.ContainerAction(e.ctx, "web", docker.Stop); err != nil {
		t.Fatal(err)
	}
	a.set(true, "")
	if left := ed.End(e.ctx, &docker.RecreateError{Step: "stop", Err: errCut}); !left {
		t.Fatal("the first edit is not left open")
	}
	a.set(false, "")
	if err := e.fake.ContainerAction(e.ctx, "web", docker.Start); err != nil {
		t.Fatal(err)
	}
	if e.u.recovery.isIdle() {
		t.Fatal("nothing left to recover")
	}
	// The second one is about to start its new container when the next item
	// of the Update all begins.
	hooked := false
	if ed, err = e.u.BeginEdit(e.ctx, hosts.LocalID, "web", "", e.userID); err != nil {
		t.Fatal(err)
	}
	req, _, err := docker.CurrentRequest(e.ctx, e.fake, "web")
	if err != nil {
		t.Fatal(err)
	}
	api := &startHook{API: ed.API(), before: func() {
		hooked = true
		e.u.recoverFirst(e.ctx, hosts.LocalID, "other")
	}}
	_, _, err = docker.Recreate(e.ctx, api, ed.Container.Summary.ID, docker.SpecOf(req), docker.RecreateOptions{})
	left := ed.End(e.ctx, err)
	if !hooked || left || err != nil {
		t.Fatalf("second edit: hooked %v, left %v, %v", hooked, left, err)
	}
	e.noLeftovers()

	// And the other way round: no edit starts while a job recovers.
	end, ok := e.jobs.beginRecovery(hosts.LocalID)
	if !ok {
		t.Fatal("recovery refused")
	}
	if _, err := e.u.BeginEdit(e.ctx, hosts.LocalID, "web", "", e.userID); !errors.Is(err, ErrRecovering) {
		t.Fatalf("edit during a job's recovery: %v", err)
	}
	end()
	if ed, err = e.u.BeginEdit(e.ctx, hosts.LocalID, "web", "", e.userID); err != nil {
		t.Fatal(err)
	}
	ed.End(e.ctx, nil)
	all.Finish(JobDone, nil)
}
