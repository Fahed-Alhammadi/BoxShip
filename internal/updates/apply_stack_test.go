package updates

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/stacks/stackstest"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

const b2AppRef = "docker.io/library/app:1"

var (
	b2DB    = "sha256:" + strings.Repeat("e", 64)
	b2AppD1 = "sha256:" + strings.Repeat("5", 64)
	b2AppD2 = "sha256:" + strings.Repeat("6", 64)
)

// b2StackEnv is stack "blog" with services app (app:1, update available)
// and db (db:1), deployed by a fake runner that recreates changed services
// like compose.
type b2StackEnv struct {
	*b2Env
	ids     map[string]string
	runner  *stackstest.FakeRunner
	compose *stackstest.Compose
}

func b2NewStackEnv(t *testing.T, services map[string][2]string) *b2StackEnv {
	e := b2NewEnv(t)
	e.image(b2O, "app:1", "app@"+b2AppD1)
	e.image(b2DB, "db:1", "db@"+b2D1)
	e.fake.Distribution["app:1"] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: b2AppD2}}
	e.fake.RegistryImages[b2AppD2] = dockertest.Image{ID: b2N}
	if services == nil {
		services = map[string][2]string{"app": {"app:1", b2O}, "db": {"db:1", b2DB}}
	}
	e.result(b2AppRef, b2O, StatusAvailable, b2AppD2)
	ids := e.stack(services)
	c := &stackstest.Compose{API: e.fake}
	return &b2StackEnv{b2Env: e, ids: ids, runner: &stackstest.FakeRunner{OnDeploy: c.Deploy}, compose: c}
}

func (e *b2StackEnv) redeploy(ctx context.Context, out stacks.LineWriter) error {
	return e.runner.Deploy(ctx, "blog", stacks.DeployRequest{}, out)
}

func (e *b2StackEnv) update(services map[string]string) (Job, error) {
	j := e.start(JobStack, "blog")
	err := e.u.UpdateStack(e.ctx, j, StackRequest{HostID: hosts.LocalID, Stack: "blog", Services: services,
		RegistryAuth: func(context.Context, string) (string, error) { return b2Auth, nil }}, e.redeploy)
	return j.Snapshot(), err
}

func TestB2UpdateStackOneService(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	e.result(b2AppRef, b2O, StatusAvailable, b2AppD2)
	e.result("docker.io/library/db:1", b2DB, StatusCurrent, b2D1)

	job, err := e.update(nil) // every service with an update
	if err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if job.Status != JobDone {
		t.Fatalf("status %s", job.Status)
	}
	if got := e.compose.Recreated(); len(got) != 1 || got[0] != "blog-app-1" {
		t.Fatalf("recreated %v, want only the app", got)
	}
	deploys := e.runner.CallsOf("deploy")
	if len(deploys) != 1 || deploys[0].Deploy.Pull {
		t.Fatalf("deploys %+v", deploys)
	}
	if app := e.mustContainer("blog-app-1"); app.ImageID != b2N {
		t.Fatalf("app runs %s", app.ImageID)
	}
	if db := e.mustContainer("blog-db-1"); db.ID != e.ids["db"] {
		t.Fatal("db recreated")
	}
	if e.tagOf("app:1") != b2N || e.tagOf("boxship-rollback:s.blog.app") != b2O {
		t.Fatalf("tags app:1=%s pin=%s", e.tagOf("app:1"), e.tagOf("boxship-rollback:s.blog.app"))
	}
	if e.tagOf("boxship-rollback:s.blog.db") != "" {
		t.Fatal("db pinned")
	}
	rec, err := e.st.RollbackFor(e.ctx, hosts.LocalID, store.RollbackStack, "blog", "app")
	if err != nil || rec.OldImageID != b2O || rec.NewImageID != b2N || rec.NewDigest != b2AppD2 || rec.ImageRef != b2AppRef {
		t.Fatalf("record %+v %v", rec, err)
	}
	if strings.Contains(b2Steps(job), b2Auth) {
		t.Fatal("auth in steps")
	}
	if i := b2Index(e.fake.Recorded(), 0, "pull docker.io/library/app@"+b2AppD2); i < 0 {
		t.Fatal("not pulled by digest")
	}
}

func TestB2UpdateStackHealthFails(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	e.fake.Behaviors[b2N] = dockertest.Behavior{Health: []string{"starting", "unhealthy"}}
	job, err := e.update(map[string]string{"app": b2AppD2})
	if err == nil || job.Status != JobRolledBack || !strings.Contains(job.Error, "previous images were deployed again") {
		t.Fatalf("%v %s %q\n%s", err, job.Status, job.Error, b2Steps(job))
	}
	if n := len(e.runner.CallsOf("deploy")); n != 2 {
		t.Fatalf("%d deploys, want 2", n)
	}
	if e.tagOf("app:1") != b2O {
		t.Fatal("tag not moved back")
	}
	if app := e.mustContainer("blog-app-1"); app.ImageID != b2O || app.State != "running" {
		t.Fatalf("app %+v", app)
	}
	if db := e.mustContainer("blog-db-1"); db.ID != e.ids["db"] {
		t.Fatal("db recreated")
	}
	if e.tagOf("boxship-rollback:s.blog.app") != "" {
		t.Fatal("pin left")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatalf("records %+v", rs)
	}
}

func TestB2UpdateStackDeployError(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	var n atomic.Int32
	e.runner.OnDeploy = func(ctx context.Context, name string, r stacks.DeployRequest) error {
		if n.Add(1) == 1 {
			return errors.New("compose: exit status 1")
		}
		return e.compose.Deploy(ctx, name, r)
	}
	job, err := e.update(map[string]string{"app": b2AppD2})
	if err == nil || job.Status != JobRolledBack || !strings.Contains(err.Error(), "exit status 1") {
		t.Fatalf("%v %s\n%s", err, job.Status, b2Steps(job))
	}
	if e.tagOf("app:1") != b2O || e.mustContainer("blog-app-1").ImageID != b2O {
		t.Fatal("not restored")
	}

	// Both deploys failing: failed, said so.
	e.runner.OnDeploy = func(context.Context, string, stacks.DeployRequest) error { return errors.New("engine gone") }
	job, err = e.update(map[string]string{"app": b2AppD2})
	if err == nil || job.Status != JobFailed || !strings.Contains(job.Error, "did not fully work") {
		t.Fatalf("%v %s %q", err, job.Status, job.Error)
	}
	if e.tagOf("app:1") != b2O {
		t.Fatal("tag not moved back")
	}
}

// TestB2UpdateStackSharedImage: two services on one image reference: one
// pull, one tag move, both recreated, one record each.
func TestB2UpdateStackSharedImage(t *testing.T) {
	e := b2NewStackEnv(t, map[string][2]string{"app": {"app:1", b2O}, "worker": {"app:1", b2O}})
	e.result(b2AppRef, b2O, StatusAvailable, b2AppD2)
	job, err := e.update(nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	calls := e.fake.Recorded()
	count := func(prefix string) int {
		n := 0
		for _, c := range calls {
			if strings.HasPrefix(c, prefix) {
				n++
			}
		}
		return n
	}
	if count("pull ") != 1 || count("tag "+b2N+" "+b2AppRef) != 1 {
		t.Fatalf("pulls %d, tag moves %d", count("pull "), count("tag "+b2N+" "+b2AppRef))
	}
	if len(e.compose.Recreated()) != 2 {
		t.Fatalf("recreated %v", e.compose.Recreated())
	}
	rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID)
	if len(rs) != 2 {
		t.Fatalf("records %+v", rs)
	}
	// Different digests for one reference are refused.
	e2 := b2NewStackEnv(t, map[string][2]string{"app": {"app:1", b2O}, "worker": {"app:1", b2O}})
	if _, err := e2.update(map[string]string{"app": b2AppD2, "worker": b2D3}); err == nil || !strings.Contains(err.Error(), "same image") {
		t.Fatalf("err %v", err)
	}
}

// TestB2UpdateStackKeepZero: with rollback images not kept, the old image
// two services shared goes once both pins are removed.
func TestB2UpdateStackKeepZero(t *testing.T) {
	e := b2NewStackEnv(t, map[string][2]string{"app": {"app:1", b2O}, "worker": {"app:1", b2O}})
	e.settings(func(s *settingsServer) { s.UpdatesKeepRollbackDays = 0 })
	if job, err := e.update(nil); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if _, ok := e.fake.ImageByRef(b2O); ok {
		t.Fatal("the unused old image is still there")
	}
	if e.tagOf("app:1") != b2N {
		t.Fatal("tag not on the new image")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatalf("records %+v", rs)
	}
}

func TestB2UpdateStackRefusals(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	if _, err := e.update(map[string]string{"nope": b2AppD2}); !errors.Is(err, ErrUnknownService) {
		t.Fatalf("err %v", err)
	}
	if _, err := e.update(map[string]string{"app": "sha256:x"}); err == nil {
		t.Fatal("bad digest accepted")
	}
	e.results = map[string]Check{}
	job, err := e.update(nil) // no check results: nothing to do
	if err != nil || job.Status != JobDone || !strings.Contains(b2Steps(job), "No service") {
		t.Fatalf("%v %s", err, b2Steps(job))
	}
	e.reg.hosts[0].SelfContainerID = e.ids["db"]
	if _, err := e.update(map[string]string{"app": b2AppD2}); !errors.Is(err, ErrProtected) {
		t.Fatalf("own project: %v", err)
	}
	if len(e.runner.CallsOf("deploy")) != 0 {
		t.Fatal("deployed")
	}
}

func TestB2RollbackStack(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	if _, err := e.u.StackRollbacks(e.ctx, hosts.LocalID, "blog"); !errors.Is(err, ErrNoRollback) {
		t.Fatalf("err %v", err)
	}
	if job, err := e.update(map[string]string{"app": b2AppD2}); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if _, err := e.u.StackRollbacks(e.ctx, hosts.LocalID, "blog"); err != nil {
		t.Fatal(err)
	}
	j := e.start(JobRollbackStack, "blog")
	if err := e.u.RollbackStack(e.ctx, j, hosts.LocalID, "blog", e.redeploy); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(j.Snapshot()))
	}
	if e.tagOf("app:1") != b2O || e.mustContainer("blog-app-1").ImageID != b2O {
		t.Fatal("not rolled back")
	}
	if e.tagOf("boxship-rollback:s.blog.app") != "" {
		t.Fatal("pin left")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatalf("records %+v", rs)
	}
	if len(e.ignores) != 1 || e.ignores[0] != (b2Ignore{hosts.LocalID, b2AppRef, b2AppD2, e.userID}) {
		t.Fatalf("ignores %+v", e.ignores)
	}
}

// TestB2RollbackStackFails: the old image does not run any more: the
// updated images are deployed again.
func TestB2RollbackStackFails(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	if _, err := e.update(map[string]string{"app": b2AppD2}); err != nil {
		t.Fatal(err)
	}
	e.fake.Behaviors[b2O] = dockertest.Behavior{ExitAfter: 1, ExitCode: 1}
	j := e.start(JobRollbackStack, "blog")
	err := e.u.RollbackStack(e.ctx, j, hosts.LocalID, "blog", e.redeploy)
	if job := j.Snapshot(); err == nil || job.Status != JobRolledBack {
		t.Fatalf("%v %s", err, job.Status)
	}
	if e.tagOf("app:1") != b2N || e.mustContainer("blog-app-1").ImageID != b2N {
		t.Fatal("the updated version was not restored")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 1 {
		t.Fatal("record lost")
	}
	if len(e.ignores) != 0 {
		t.Fatal("ignored after a failed rollback")
	}
}

func TestB2RollbackStackImageGone(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	if _, err := e.update(map[string]string{"app": b2AppD2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.fake.RemoveImage(e.ctx, b2O, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.u.StackRollbacks(e.ctx, hosts.LocalID, "blog"); !errors.Is(err, ErrImageGone) {
		t.Fatalf("err %v", err)
	}
}

// A deploy that is refused before it starts is not tried again: only the
// tags go back, and the error is the refusal.
func TestStackUpdateRefusedDeploy(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	refused := fmt.Errorf("the compose file has errors: line 4 (%w)", ErrDeployRefused)
	calls := 0
	j := e.start(JobStack, "blog")
	err := e.u.UpdateStack(e.ctx, j, StackRequest{HostID: hosts.LocalID, Stack: "blog",
		RegistryAuth: func(context.Context, string) (string, error) { return b2Auth, nil }},
		func(context.Context, stacks.LineWriter) error { calls++; return refused })
	if !errors.Is(err, ErrDeployRefused) || strings.Contains(err.Error(), "restoring") {
		t.Fatalf("error %v", err)
	}
	if job := j.Snapshot(); job.Status != JobFailed || calls != 1 {
		t.Fatalf("%s after %d deploys", job.Status, calls)
	}
	if m, err := e.fake.ImageMeta(e.ctx, "app:1"); err != nil || m.ID != b2O {
		t.Fatalf("app:1 is %+v (%v)", m, err)
	}
	if rec, err := e.st.Job(e.ctx, j.ID()); err != nil || needsRecovery(rec) {
		t.Fatalf("left open: %v", err)
	}
}
