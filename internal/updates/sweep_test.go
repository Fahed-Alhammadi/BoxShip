package updates

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// TestB2SweepExpired: records older than the retention lose their pin and
// are deleted; newer ones stay.
func TestB2SweepExpired(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if _, err := e.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	if err := e.u.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.tagOf("boxship-rollback:c.web") != b2O {
		t.Fatal("a fresh pin was removed")
	}
	e.advance(7*24*time.Hour + time.Minute)
	if err := e.u.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.tagOf("boxship-rollback:c.web") != "" {
		t.Fatal("expired pin kept")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatalf("records %+v", rs)
	}
	if !strings.Contains(strings.Join(e.fake.Recorded(), "\n"), "remove-image boxship-rollback:c.web force=false") {
		t.Fatal("not untagged without force")
	}
	if _, ok := e.fake.ImageByRef(b2O); ok {
		t.Fatal("the expired old image is still there (kept by its repo digest)")
	}
}

// TestB2SweepNeverRemovesImageInUse: the pin is the only tag of an image a
// running container uses: the untag is refused and the record kept.
func TestB2SweepNeverRemovesImageInUse(t *testing.T) {
	e := b2NewEnv(t)
	e.image(b2O, "boxship-rollback:c.web", "")
	e.container("web", b2O, b2O, "running", nil)
	if _, err := e.st.PutRollback(e.ctx, store.RollbackRow{HostID: hosts.LocalID, Kind: store.RollbackContainer, Target: "web",
		ImageRef: b2Ref, OldImageID: b2O, NewImageID: b2N, NewDigest: b2D2, RollbackTag: "boxship-rollback:c.web",
		CreatedAt: e.clock().Add(-30 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := e.u.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.fake.ImageByRef(b2O); !ok {
		t.Fatal("an image in use was removed")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 1 {
		t.Fatal("record dropped while its pin is kept")
	}
}

// TestB2SweepOrphanPins: a pin this server's job made but never recorded
// (a crash) goes a day after the job ended; pins of other servers and
// recorded pins stay.
func TestB2SweepOrphanPins(t *testing.T) {
	e := b2NewEnv(t)
	e.image(b2O, "nginx:1.27", "")
	e.image(b2N, "", "")
	e.image(b2N3, "boxship-rollback:c.foreign", "")
	// A job pinned c.web and stopped before recording it.
	j := e.start(JobContainer, "web")
	if _, err := e.u.planPinFor(e.ctx, j, e.fake, b2N, "boxship-rollback:c.web"); err != nil {
		t.Fatal(err)
	}
	if err := pin(e.ctx, j, e.fake, b2N, "boxship-rollback:c.web"); err != nil {
		t.Fatal(err)
	}
	j.Finish(JobInterrupted, nil)
	// A recorded pin.
	if err := e.fake.TagImage(e.ctx, b2O, "boxship-rollback:c.kept"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.PutRollback(e.ctx, store.RollbackRow{HostID: hosts.LocalID, Kind: store.RollbackContainer, Target: "kept",
		ImageRef: b2Ref, OldImageID: b2O, NewImageID: b2N, NewDigest: b2D2, RollbackTag: "boxship-rollback:c.kept",
		CreatedAt: e.clock()}); err != nil {
		t.Fatal(err)
	}
	if err := e.u.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.tagOf("boxship-rollback:c.web") == "" {
		t.Fatal("an orphan pin went before a day passed")
	}
	e.advance(25 * time.Hour)
	if err := e.u.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.tagOf("boxship-rollback:c.web") != "" {
		t.Fatal("orphan pin kept")
	}
	if e.tagOf("boxship-rollback:c.foreign") == "" || e.tagOf("boxship-rollback:c.kept") == "" {
		t.Fatal("a pin that is not this server's orphan was removed")
	}
}

// TestB2SweepSkipsBusyHost: a host with a running job is left alone.
func TestB2SweepSkipsBusyHost(t *testing.T) {
	e := b2NewEnv(t)
	e.image(b2O, "boxship-rollback:c.web", "")
	e.image(b2N, "x:1", "")
	if _, err := e.st.PutRollback(e.ctx, store.RollbackRow{HostID: hosts.LocalID, Kind: store.RollbackContainer, Target: "web",
		ImageRef: b2Ref, OldImageID: b2O, NewImageID: b2N, NewDigest: b2D2, RollbackTag: "boxship-rollback:c.web",
		CreatedAt: e.clock().Add(-30 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	j := e.start(JobContainer, "web")
	if err := e.u.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 1 {
		t.Fatal("swept while a job runs")
	}
	j.Finish(JobDone, nil)
	if err := e.u.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatal("not swept")
	}
}

// TestB2RunSweepsAtStart: Run sweeps once at start and stops with ctx.
func TestB2RunSweepsAtStart(t *testing.T) {
	e := b2NewEnv(t)
	e.image(b2O, "boxship-rollback:c.web", "")
	e.image(b2N, "x:1", "")
	if _, err := e.st.PutRollback(e.ctx, store.RollbackRow{HostID: hosts.LocalID, Kind: store.RollbackContainer, Target: "web",
		ImageRef: b2Ref, OldImageID: b2O, NewImageID: b2N, NewDigest: b2D2, RollbackTag: "boxship-rollback:c.web",
		CreatedAt: e.clock().Add(-30 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.u.Run(ctx); close(done) }()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no sweep at start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}
