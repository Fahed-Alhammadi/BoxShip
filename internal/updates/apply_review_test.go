package updates

// Regression tests for the review of the update engine (b2 prefix).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/stacks/stackstest"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

var b2P = "sha256:" + strings.Repeat("f", 64) // a newer image someone pulled

// Finding 1: a rollback after the container was edited to another image
// is refused, and nothing moves.
func TestB2RollbackRefusedAfterEdit(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if _, err := e.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	x := "sha256:" + strings.Repeat("d", 64)
	e.image(x, "nginx:1.28", "nginx@"+b2D3)
	if err := e.fake.RemoveContainer(e.ctx, e.mustContainer("web").ID, true, false); err != nil {
		t.Fatal(err)
	}
	e.container("web", "nginx:1.28", x, "running", nil)
	if _, _, err := e.u.ContainerRollback(e.ctx, hosts.LocalID, "web"); !errors.Is(err, ErrChangedSinceUpdate) {
		t.Fatalf("check: %v", err)
	}
	job, err := e.rollbackWeb()
	if !errors.Is(err, ErrChangedSinceUpdate) || job.Status != JobFailed {
		t.Fatalf("%v %s", err, job.Status)
	}
	if e.tagOf("nginx:1.27") != b2N || e.tagOf("nginx:1.28") != x || e.mustContainer("web").ImageID != x {
		t.Fatal("something moved")
	}
	// Same reference, but no longer the update's image: refused too.
	e2 := b2NewEnv(t)
	e2.nginx("running", nil)
	if _, err := e2.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	if err := e2.fake.RemoveContainer(e2.ctx, e2.mustContainer("web").ID, true, false); err != nil {
		t.Fatal(err)
	}
	e2.container("web", "nginx:1.27", b2O, "running", nil)
	if _, err := e2.rollbackWeb(); !errors.Is(err, ErrChangedSinceUpdate) {
		t.Fatalf("err %v", err)
	}
}

// Finding 1: a failed update puts the tag back on what it named before
// (a newer image someone pulled), not on the container's image.
func TestB2FailedUpdateRestoresPreviousTag(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	e.image(b2P, "", "nginx@"+b2D3)
	if err := e.fake.TagImage(e.ctx, b2P, "nginx:1.27"); err != nil {
		t.Fatal(err)
	}
	e.fake.Behaviors[b2N] = dockertest.Behavior{ExitAfter: 1, ExitCode: 3}
	job, err := e.updateWeb(b2D2)
	if err == nil || job.Status != JobRolledBack {
		t.Fatalf("%v %s", err, job.Status)
	}
	if got := e.tagOf("nginx:1.27"); got != b2P {
		t.Fatalf("tag on %s, want the image it named before", got)
	}
	if e.mustContainer("web").ImageID != b2O {
		t.Fatal("container not restored")
	}
}

// Finding 1: a tag that did not exist before the update is removed again.
func TestB2FailedUpdateRemovesNewTag(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if _, err := e.fake.RemoveImage(e.ctx, "nginx:1.27", false); err == nil {
		// The only tag of an image a container uses cannot go; drop it by
		// giving the image a second name first.
		t.Fatal("unexpected")
	}
	if err := e.fake.TagImage(e.ctx, b2O, "keep:1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.fake.RemoveImage(e.ctx, "nginx:1.27", false); err != nil {
		t.Fatal(err)
	}
	e.fake.Behaviors[b2N] = dockertest.Behavior{ExitAfter: 1, ExitCode: 3}
	if job, err := e.updateWeb(b2D2); err == nil || job.Status != JobRolledBack {
		t.Fatalf("%v %s\n%s", err, job.Status, b2Steps(job))
	}
	if got := e.tagOf("nginx:1.27"); got != "" {
		t.Fatalf("tag left on %s", got)
	}
}

// Finding 1, stacks: the tag named a newer pulled image while the service
// ran the old one: after a failed update the service runs the old image
// again and the tag names the pulled one, as before.
func TestB2FailedStackUpdateRestoresPreviousTag(t *testing.T) {
	e := b2NewStackEnv(t, map[string][2]string{"app": {"app:1", b2O}})
	e.image(b2P, "", "app@"+b2D3)
	if err := e.fake.TagImage(e.ctx, b2P, "app:1"); err != nil {
		t.Fatal(err)
	}
	e.fake.Behaviors[b2N] = dockertest.Behavior{ExitAfter: 1, ExitCode: 1}
	job, err := e.update(map[string]string{"app": b2AppD2})
	if err == nil || job.Status != JobRolledBack {
		t.Fatalf("%v %s\n%s", err, job.Status, b2Steps(job))
	}
	if app := e.mustContainer("blog-app-1"); app.ImageID != b2O || app.State != "running" {
		t.Fatalf("app %+v", app)
	}
	if got := e.tagOf("app:1"); got != b2P {
		t.Fatalf("tag on %s, want the pulled image", got)
	}
}

// Finding 2: when the restore does not work either, the job says failed.
func TestB2StackRestoreFailureIsFailed(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	e.fake.Behaviors[b2N] = dockertest.Behavior{ExitAfter: 1, ExitCode: 1}
	e.fake.Behaviors[b2O] = dockertest.Behavior{ExitAfter: 1, ExitCode: 1}
	job, err := e.update(map[string]string{"app": b2AppD2})
	if err == nil || job.Status != JobFailed || !strings.Contains(job.Error, "did not fully work") {
		t.Fatalf("%v %s %q", err, job.Status, job.Error)
	}
	// A tag that cannot be put back: failed too.
	e2 := b2NewStackEnv(t, nil)
	e2.fake.Behaviors[b2N] = dockertest.Behavior{ExitAfter: 1, ExitCode: 1}
	n := 0
	e2.runner.OnDeploy = func(ctx context.Context, name string, r stacks.DeployRequest) error {
		n++
		if n == 1 {
			// Someone moves the tag while the update runs.
			x := "sha256:" + strings.Repeat("9", 64)
			e2.image(x, "", "")
			if err := e2.fake.TagImage(ctx, x, "app:1"); err != nil {
				return err
			}
		}
		return e2.compose.Deploy(ctx, name, r)
	}
	job, err = e2.update(map[string]string{"app": b2AppD2})
	if err == nil || job.Status != JobFailed || !strings.Contains(job.Error, "changed meanwhile") {
		t.Fatalf("%v %s %q", err, job.Status, job.Error)
	}
}

// b2CtxAPI is an engine that honours its callers' contexts: every call
// fails once its context ended, InspectContainer takes delay, and a slow
// pull waits for its context.
type b2CtxAPI struct {
	docker.API
	delay    time.Duration
	slowPull bool
}

func (a b2CtxAPI) TagImage(ctx context.Context, id, ref string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.API.TagImage(ctx, id, ref)
}

func (a b2CtxAPI) RemoveImage(ctx context.Context, ref string, force bool) (docker.RemoveReport, error) {
	if err := ctx.Err(); err != nil {
		return docker.RemoveReport{}, err
	}
	return a.API.RemoveImage(ctx, ref, force)
}

func (a b2CtxAPI) ImageMeta(ctx context.Context, ref string) (docker.ImageMeta, error) {
	if err := ctx.Err(); err != nil {
		return docker.ImageMeta{}, err
	}
	return a.API.ImageMeta(ctx, ref)
}

func (a b2CtxAPI) InspectContainer(ctx context.Context, id string) (docker.ContainerDetails, error) {
	if a.delay > 0 {
		time.Sleep(a.delay)
	}
	if err := ctx.Err(); err != nil {
		return docker.ContainerDetails{}, err
	}
	return a.API.InspectContainer(ctx, id)
}

func (a b2CtxAPI) ContainerAction(ctx context.Context, id string, act docker.Action) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.API.ContainerAction(ctx, id, act)
}

func (a b2CtxAPI) PullImage(ctx context.Context, ref string, o docker.PullOptions) (io.ReadCloser, error) {
	if a.slowPull {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return a.API.PullImage(ctx, ref, o)
}

// Finding 3: a pull that takes the whole budget leaves time for the undo.
func TestB2SlowPullLeavesTimeForUndo(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	e.reg.apis[hosts.LocalID] = b2CtxAPI{API: e.fake, slowPull: true}
	ctx, cancel := context.WithTimeout(e.ctx, 400*time.Millisecond)
	defer cancel()
	j := e.start(JobContainer, "web")
	err := e.u.UpdateContainer(ctx, j, e.containerReq("web", b2D2))
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	if e.tagOf("boxship-rollback:c.web") != "" || e.tagOf("nginx:1.27") != b2O {
		t.Fatal("pin left or tag moved")
	}
}

// Finding 3: the job's deadline passes during the health wait; recording
// (and, on failure, undoing) still happens.
func TestB2DeadlineDuringVerify(t *testing.T) {
	health := make([]string, 60)
	for i := range health {
		health[i] = "starting"
	}
	t.Run("healthy late", func(t *testing.T) {
		e := b2NewEnv(t)
		e.nginx("running", nil)
		e.fake.Behaviors[b2N] = dockertest.Behavior{Health: append(health, "healthy")}
		e.reg.apis[hosts.LocalID] = b2CtxAPI{API: e.fake, delay: 10 * time.Millisecond}
		ctx, cancel := context.WithTimeout(e.ctx, 300*time.Millisecond)
		defer cancel()
		j := e.start(JobContainer, "web")
		if err := e.u.UpdateContainer(ctx, j, e.containerReq("web", b2D2)); err != nil {
			t.Fatalf("%v\n%s", err, b2Steps(j.Snapshot()))
		}
		if _, err := e.st.RollbackFor(e.ctx, hosts.LocalID, store.RollbackContainer, "web", ""); err != nil {
			t.Fatalf("not recorded after the deadline: %v", err)
		}
	})
	t.Run("unhealthy late", func(t *testing.T) {
		e := b2NewEnv(t)
		e.nginx("running", nil)
		e.fake.Behaviors[b2N] = dockertest.Behavior{Health: append(health, "unhealthy")}
		e.reg.apis[hosts.LocalID] = b2CtxAPI{API: e.fake, delay: 10 * time.Millisecond}
		ctx, cancel := context.WithTimeout(e.ctx, 300*time.Millisecond)
		defer cancel()
		j := e.start(JobContainer, "web")
		err := e.u.UpdateContainer(ctx, j, e.containerReq("web", b2D2))
		if job := j.Snapshot(); err == nil || job.Status != JobRolledBack {
			t.Fatalf("%v %s\n%s", err, job.Status, b2Steps(job))
		}
		if e.tagOf("nginx:1.27") != b2O || e.tagOf("boxship-rollback:c.web") != "" {
			t.Fatal("not undone after the deadline")
		}
	})
}

// b2Interrupt builds the state a server stop leaves in the middle of a
// container update: the plan, the pin, the moved tag, the old container
// renamed and stopped, the new one created (and running when newRunning).
func b2Interrupt(t *testing.T, e *b2Env, newRunning bool) (oldCID string, j *JobHandle) {
	oldCID = e.nginx("running", nil)
	j = e.start(JobContainer, "web")
	if _, err := e.u.beginPlan(e.ctx, j); err != nil {
		t.Fatal(err)
	}
	if _, err := e.u.planPinFor(e.ctx, j, e.fake, b2O, "boxship-rollback:c.web"); err != nil {
		t.Fatal(err)
	}
	if err := pin(e.ctx, j, e.fake, b2O, "boxship-rollback:c.web"); err != nil {
		t.Fatal(err)
	}
	for _, pe := range []planEntry{
		{Kind: planTag, Ref: b2Ref, Before: b2O, After: b2N},
		{Kind: planContainer, Name: "web", OldID: oldCID, Before: b2O, After: b2N, WasRunning: true},
	} {
		if err := e.u.addPlan(e.ctx, j, pe); err != nil {
			t.Fatal(err)
		}
	}
	e.image(b2N, "", "nginx@"+b2D2)
	for _, step := range []error{
		e.fake.TagImage(e.ctx, b2N, b2Ref),
		e.fake.ContainerAction(e.ctx, oldCID, docker.Stop),
		e.fake.RenameContainer(e.ctx, oldCID, "web-bs-old-1234abcd"),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	state := "created"
	if newRunning {
		state = "running"
	}
	e.container("web", "nginx:1.27", b2N, state, nil)
	j.Finish(JobInterrupted, nil)
	return oldCID, j
}

// Finding 4: an interrupted update whose new container does not run is
// restored at start.
func TestB2RecoverRestoresInterruptedUpdate(t *testing.T) {
	e := b2NewEnv(t)
	oldCID, j := b2Interrupt(t, e, false)
	if err := e.u.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	web := e.mustContainer("web")
	if web.ID != oldCID || web.State != "running" || web.ImageID != b2O {
		t.Fatalf("web %+v", web)
	}
	e.noLeftovers()
	if e.tagOf("nginx:1.27") != b2O || e.tagOf("boxship-rollback:c.web") != "" {
		t.Fatal("tags not put back")
	}
	rec, err := e.st.Job(e.ctx, j.ID())
	if err != nil || !strings.Contains(rec.Error, "the previous container web was restored") {
		t.Fatalf("job %+v %v", rec, err)
	}
	// Handled once.
	before := len(e.fake.Recorded())
	if err := e.u.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if again, _ := e.st.Job(e.ctx, j.ID()); again.Error != rec.Error || len(e.fake.Recorded()) != before {
		t.Fatal("recovered twice")
	}
}

// Finding 4: the new container runs: nothing is changed, the job gets the
// exact steps.
func TestB2RecoverExplainsWhenNewContainerRuns(t *testing.T) {
	e := b2NewEnv(t)
	_, j := b2Interrupt(t, e, true)
	if err := e.u.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	rec, _ := e.st.Job(e.ctx, j.ID())
	for _, want := range []string{"docker rm web-bs-old-1234abcd", "docker rename web-bs-old-1234abcd web", "docker tag " + b2O + " " + b2Ref} {
		if !strings.Contains(rec.Error, want) {
			t.Fatalf("error %q lacks %q", rec.Error, want)
		}
	}
	if e.mustContainer("web").ImageID != b2N || e.tagOf("nginx:1.27") != b2N {
		t.Fatal("changed")
	}
}

// Finding 4: an interrupted stack job gets its tags back and the advice to
// deploy again; a finished update in the same job is left alone.
func TestB2RecoverStackTags(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	j := e.start(JobStack, "blog")
	// A finished segment first (must stay as it is).
	done, _ := e.u.beginPlan(e.ctx, j)
	if err := e.u.addPlan(e.ctx, j, planEntry{Kind: planTag, Ref: "docker.io/library/db:1", Before: b2D1, After: b2DB}); err != nil {
		t.Fatal(err)
	}
	done()
	if _, err := e.u.beginPlan(e.ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := e.u.addPlan(e.ctx, j, planEntry{Kind: planTag, Ref: b2AppRef, Before: b2O, After: b2N}); err != nil {
		t.Fatal(err)
	}
	e.image(b2N, "", "")
	if err := e.fake.TagImage(e.ctx, b2N, b2AppRef); err != nil {
		t.Fatal(err)
	}
	j.Finish(JobInterrupted, nil)
	if err := e.u.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.tagOf("app:1") != b2O || e.tagOf("db:1") != b2DB {
		t.Fatalf("app:1=%s db:1=%s", e.tagOf("app:1"), e.tagOf("db:1"))
	}
	rec, _ := e.st.Job(e.ctx, j.ID())
	if !strings.Contains(rec.Error, "deploy the stack again") {
		t.Fatalf("error %q", rec.Error)
	}
}

// Finding 5: Update all takes the per-container edit lock.
func TestB2UpdateAllContainerLock(t *testing.T) {
	e, _ := b2NewAllEnv(t)
	j := e.start(JobHostAll, "local")
	var locked []string
	err := e.u.UpdateAll(e.ctx, j, AllRequest{HostID: hosts.LocalID,
		Stack: func(context.Context, string) (RedeployFunc, func(), error) { return e.redeploy, func() {}, nil },
		LockContainer: func(hostID string, it AllItem) (func(), error) {
			c, _ := e.fake.Container(it.Container)
			if c.Name == "c3" {
				return nil, ErrContainerBusy
			}
			locked = append(locked, hostID+"/"+c.Name)
			return func() {}, nil
		}})
	job := j.Snapshot()
	if !errors.Is(err, ErrContainerBusy) || job.Items[2].Status != JobFailed || job.Items[3].Status != JobSkipped {
		t.Fatalf("%v %+v", err, job.Items)
	}
	if strings.Join(locked, ",") != "local/c1,local/c2" {
		t.Fatalf("locked %v", locked)
	}
}

// Findings 6 and 7: a recorded pin that names another image by now is left
// alone (the record goes); maintenance holds the host's job lock.
func TestB2ForgetLeavesForeignPin(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if _, err := e.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	x := "sha256:" + strings.Repeat("d", 64)
	e.image(x, "other:1", "")
	if err := e.fake.TagImage(e.ctx, x, "boxship-rollback:c.web"); err != nil {
		t.Fatal(err)
	}
	if err := e.u.ForgetRollback(e.ctx, hosts.LocalID, store.RollbackContainer, "web"); err != nil {
		t.Fatal(err)
	}
	if e.tagOf("boxship-rollback:c.web") != x {
		t.Fatal("a pin naming another image was removed")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatal("record kept")
	}
	release, ok := e.u.lockHost(hosts.LocalID, maintenanceLock)
	if !ok {
		t.Fatal("lock")
	}
	if _, err := e.jobs.Start(e.ctx, JobContainer, hosts.LocalID, "web", e.userID); !errors.Is(err, ErrHostBusy) {
		t.Fatalf("a job started during maintenance: %v", err)
	}
	if _, ok := e.u.lockHost(hosts.LocalID, maintenanceLock); ok {
		t.Fatal("locked twice")
	}
	release()
	j := e.start(JobContainer, "web")
	if _, ok := e.u.lockHost(hosts.LocalID, maintenanceLock); ok {
		t.Fatal("maintenance during a job")
	}
	j.Finish(JobDone, nil)
}

// Finding 8: a service the user had stopped is only checked for its image;
// a one-shot service (restart "no") that exits 0 is fine; one with a
// restart policy is not.
func TestB2StackStoppedAndOneShotServices(t *testing.T) {
	t.Run("stopped service", func(t *testing.T) {
		e := b2NewStackEnv(t, map[string][2]string{"app": {"app:1", b2O}})
		e.result(b2AppRef, b2O, StatusCurrent, b2AppD1)
		e.result("docker.io/library/db:1", b2DB, StatusAvailable, b2D2)
		e.fake.RegistryImages[b2D2] = dockertest.Image{ID: b2N3}
		e.container("blog-job-1", "db:1", b2DB, "exited", map[string]string{
			stacks.LabelProject: "blog", stacks.LabelService: "job", "com.docker.compose.image": b2DB})
		e.fake.Behaviors[b2N3] = dockertest.Behavior{ExitAfter: 1, ExitCode: 1}
		job, err := e.update(nil)
		if err != nil || job.Status != JobDone {
			t.Fatalf("%v %s\n%s", err, job.Status, b2Steps(job))
		}
		if e.mustContainer("blog-job-1").ImageID != b2N3 {
			t.Fatal("not updated")
		}
	})
	for _, tc := range []struct {
		policy string
		want   JobStatus
	}{{"", JobDone}, {"no", JobDone}, {"always", JobRolledBack}} {
		t.Run("one-shot restart="+tc.policy, func(t *testing.T) {
			e := b2NewEnv(t)
			e.image(b2O, "app:1", "app@"+b2AppD1)
			e.result(b2AppRef, b2O, StatusAvailable, b2AppD2)
			e.fake.RegistryImages[b2AppD2] = dockertest.Image{ID: b2N}
			if _, err := e.st.CreateStack(e.ctx, store.StackRow{HostID: hosts.LocalID, Name: "blog", Compose: "services: {}\n",
				SourceKind: "editor", CreatedAt: e.clock(), UpdatedAt: e.clock()}, nil); err != nil {
				t.Fatal(err)
			}
			labels := map[string]string{stacks.LabelProject: "blog", stacks.LabelService: "migrate", "com.docker.compose.image": b2O}
			e.fake.AddContainer(dockertest.Container{Name: "blog-migrate-1", Image: "app:1", ImageID: b2O, Labels: labels,
				Req: docker.CreateRequest{Config: &container.Config{Image: "app:1", Labels: labels},
					Host: &container.HostConfig{RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyMode(tc.policy)}}}})
			e.fake.Behaviors[b2N] = dockertest.Behavior{ExitAfter: 1}
			se := &b2StackEnv{b2Env: e, compose: &stackstest.Compose{API: e.fake}}
			se.runner = &stackstest.FakeRunner{OnDeploy: se.compose.Deploy}
			job, _ := se.update(nil)
			if job.Status != tc.want {
				t.Fatalf("status %s, want %s\n%s", job.Status, tc.want, b2Steps(job))
			}
		})
	}
}

// Finding 9: selecting one service updates every service on its image.
func TestB2StackSelectionAddsSameImage(t *testing.T) {
	e := b2NewStackEnv(t, map[string][2]string{"app": {"app:1", b2O}, "worker": {"app:1", b2O}, "db": {"db:1", b2DB}})
	job, err := e.update(map[string]string{"app": b2AppD2})
	if err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if !strings.Contains(b2Steps(job), "Service worker uses the same image as app") {
		t.Fatalf("steps %s", b2Steps(job))
	}
	if e.mustContainer("blog-worker-1").ImageID != b2N || e.mustContainer("blog-db-1").ImageID != b2DB {
		t.Fatal("selection")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 2 {
		t.Fatalf("records %+v", rs)
	}
}

// Finding 11: a pin planned as structured data (the job detail's "plan")
// is found by the sweep, whatever the steps say.
func TestB2SweepReadsStructuredPlan(t *testing.T) {
	e := b2NewEnv(t)
	e.image(b2N, "boxship-rollback:c.web", "")
	e.image(b2O, "x:1", "")
	ended := e.clock().Add(-48 * time.Hour)
	detail, _ := json.Marshal(map[string]any{
		"steps": []Step{},
		"plan":  []planEntry{{Kind: planBegin}, {Kind: planPin, Ref: "boxship-rollback:c.web", After: b2N}},
	})
	by := e.userID
	if err := e.st.SaveJob(e.ctx, store.JobRecord{ID: "0123456789abcdef", Kind: string(JobContainer), HostID: hosts.LocalID,
		Target: "web", Status: string(JobFailed), Detail: detail, StartedBy: &by, StartedAt: ended, EndedAt: &ended}); err != nil {
		t.Fatal(err)
	}
	if err := e.u.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.tagOf("boxship-rollback:c.web") != "" {
		t.Fatal("planned pin not swept")
	}
}
