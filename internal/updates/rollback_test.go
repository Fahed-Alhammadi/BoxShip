package updates

import (
	"errors"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

func (e *b2Env) rollbackWeb() (Job, error) {
	j := e.start(JobRollbackContainer, "web")
	err := e.u.RollbackContainer(e.ctx, j, hosts.LocalID, "web")
	return j.Snapshot(), err
}

func TestB2RollbackContainer(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", map[string]string{composeImageLabelForTest: b2O})
	if _, _, err := e.u.ContainerRollback(e.ctx, hosts.LocalID, "web"); !errors.Is(err, ErrNoRollback) {
		t.Fatalf("err %v", err)
	}
	if _, err := e.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	updated := e.mustContainer("web")
	if _, rec, err := e.u.ContainerRollback(e.ctx, hosts.LocalID, "web"); err != nil || rec.OldImageID != b2O {
		t.Fatalf("%+v %v", rec, err)
	}
	job, err := e.rollbackWeb()
	if err != nil || job.Status != JobDone {
		t.Fatalf("%v %s\n%s", err, job.Status, b2Steps(job))
	}
	web := e.mustContainer("web")
	if web.ID == updated.ID || web.ImageID != b2O || web.State != "running" || web.Labels[composeImageLabelForTest] != b2O {
		t.Fatalf("web %+v", web)
	}
	if e.tagOf("nginx:1.27") != b2O || e.tagOf("boxship-rollback:c.web") != "" {
		t.Fatal("tags")
	}
	if _, err := e.st.RollbackFor(e.ctx, hosts.LocalID, store.RollbackContainer, "web", ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("record kept: %v", err)
	}
	if len(e.ignores) != 1 || e.ignores[0] != (b2Ignore{hosts.LocalID, b2Ref, b2D2, e.userID}) {
		t.Fatalf("ignores %+v", e.ignores)
	}
	e.noLeftovers()
}

// TestB2RollbackContainerFails: the old image does not start any more:
// the updated container (same ID) stays and the tag goes back to it.
func TestB2RollbackContainerFails(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if _, err := e.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	updated := e.mustContainer("web")
	e.fake.Behaviors[b2O] = dockertest.Behavior{ExitAfter: 1, ExitCode: 1}
	job, err := e.rollbackWeb()
	if err == nil || job.Status != JobRolledBack {
		t.Fatalf("%v %s", err, job.Status)
	}
	if web := e.mustContainer("web"); web.ID != updated.ID || web.ImageID != b2N || web.State != "running" {
		t.Fatalf("web %+v", web)
	}
	if e.tagOf("nginx:1.27") != b2N || e.tagOf("boxship-rollback:c.web") != b2O {
		t.Fatal("tags")
	}
	if len(e.ignores) != 0 {
		t.Fatal("ignored")
	}
}

func TestB2RollbackContainerImageGone(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if _, err := e.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	if _, err := e.fake.RemoveImage(e.ctx, b2O, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.u.ContainerRollback(e.ctx, hosts.LocalID, "web"); !errors.Is(err, ErrImageGone) {
		t.Fatalf("err %v", err)
	}
	if job, err := e.rollbackWeb(); !errors.Is(err, ErrImageGone) || job.Status != JobFailed {
		t.Fatalf("%v %s", err, job.Status)
	}
	if e.mustContainer("web").ImageID != b2N {
		t.Fatal("changed")
	}
}

func TestB2ForgetRollback(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if err := e.u.ForgetRollback(e.ctx, hosts.LocalID, store.RollbackContainer, "web"); !errors.Is(err, ErrNoRollback) {
		t.Fatalf("err %v", err)
	}
	if _, err := e.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	// Refused while a job runs on the host.
	j := e.start(JobContainer, "other")
	if err := e.u.ForgetRollback(e.ctx, hosts.LocalID, store.RollbackContainer, "web"); !errors.Is(err, ErrHostBusy) {
		t.Fatalf("err %v", err)
	}
	j.Finish(JobDone, nil)
	if err := e.u.ForgetRollback(e.ctx, hosts.LocalID, store.RollbackContainer, "web"); err != nil {
		t.Fatal(err)
	}
	if e.tagOf("boxship-rollback:c.web") != "" {
		t.Fatal("pin kept")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatal("record kept")
	}
	if !strings.Contains(strings.Join(e.fake.Recorded(), "\n"), "remove-image boxship-rollback:c.web force=false") {
		t.Fatal("untag with force")
	}
}
