package updates

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

const b2DBRef = "docker.io/library/db:1"

func (e *b2StackEnv) rollback() (Job, error) {
	j := e.start(JobRollbackStack, "blog")
	err := e.u.RollbackStack(e.ctx, j, hosts.LocalID, "blog", e.redeploy)
	return j.Snapshot(), err
}

func (e *b2StackEnv) goesBack() string {
	e.t.Helper()
	rb, err := e.u.StackRollbacks(e.ctx, hosts.LocalID, "blog")
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.Join(rb.ServiceNames(), ",")
}

// updateBoth updates app on Monday and db on Wednesday.
func (e *b2StackEnv) updateBoth() {
	e.t.Helper()
	e.fake.RegistryImages[b2D2] = dockertest.Image{ID: b2N3}
	e.result(b2DBRef, b2DB, StatusAvailable, b2D2)
	if job, err := e.update(map[string]string{"app": b2AppD2}); err != nil {
		e.t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	e.advance(48 * time.Hour)
	if job, err := e.update(map[string]string{"db": b2D2}); err != nil {
		e.t.Fatalf("%v\n%s", err, b2Steps(job))
	}
}

// Roll back undoes the last update only; the one before is offered next.
func TestStackRollbackIsTheLastUpdateOnly(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	e.updateBoth()
	if got := e.goesBack(); got != "db" {
		t.Fatalf("goes back: %s", got)
	}
	if job, err := e.rollback(); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if e.mustContainer("blog-db-1").ImageID != b2DB || e.mustContainer("blog-app-1").ImageID != b2N {
		t.Fatal("not only db went back")
	}
	if len(e.ignores) != 1 || e.ignores[0].ref != b2DBRef {
		t.Fatalf("ignores %+v", e.ignores)
	}
	if got := e.goesBack(); got != "app" {
		t.Fatalf("then: %s", got)
	}
	if _, err := e.rollback(); err != nil || e.mustContainer("blog-app-1").ImageID != b2O {
		t.Fatalf("second rollback: %v", err)
	}
}

// "Keep this version" is about the same update, and a change of a service
// of an earlier update does not stand in the way.
func TestStackRollbackScope(t *testing.T) {
	e := b2NewStackEnv(t, nil)
	e.updateBoth()
	app := e.mustContainer("blog-app-1")
	if err := e.fake.RemoveContainer(e.ctx, app.ID, true, false); err != nil {
		t.Fatal(err)
	}
	if got := e.goesBack(); got != "db" {
		t.Fatalf("goes back: %s", got)
	}
	if err := e.u.ForgetRollback(e.ctx, hosts.LocalID, store.RollbackStack, "blog"); err != nil {
		t.Fatal(err)
	}
	rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID)
	if len(rs) != 1 || rs[0].Service != "app" || e.tagOf("boxship-rollback:s.blog.app") != b2O || e.tagOf("boxship-rollback:s.blog.db") != "" {
		t.Fatalf("records %+v", rs)
	}
	if _, err := e.u.StackRollbacks(e.ctx, hosts.LocalID, "blog"); !errors.Is(err, ErrChangedSinceUpdate) {
		t.Fatalf("err %v", err)
	}
}

// Records from before the job was stored stay one group.
func TestStackRollbackOldRecords(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	rec := func(id int64, svc, job string, at time.Time) store.RollbackRow {
		return store.RollbackRow{ID: id, Kind: store.RollbackStack, Target: "blog", Service: svc, JobID: job, CreatedAt: at}
	}
	names := func(rs []store.RollbackRow) string {
		var out []string
		for _, r := range LastRollbacks(rs) {
			out = append(out, r.Service)
		}
		return strings.Join(out, ",")
	}
	old := []store.RollbackRow{rec(1, "a", "", at), rec(2, "b", "", at.Add(time.Hour))}
	if got := names(old); got != "a,b" {
		t.Fatalf("old records: %s", got)
	}
	if got := names(append(old, rec(3, "c", "j1", at.Add(2*time.Hour)))); got != "c" {
		t.Fatalf("a newer update: %s", got)
	}
}

// Finding: web was recreated on the new image by hand and sorts first; the
// update of worker must still update worker. Rolling back takes both, since
// they share the tag, and says so.
func TestStackUpdateWhenAnotherServiceIsCurrent(t *testing.T) {
	e := b2NewStackEnv(t, map[string][2]string{"worker": {"app:1", b2O}})
	e.image(b2N, "", "app@"+b2AppD2)
	if err := e.fake.TagImage(e.ctx, b2N, "app:1"); err != nil {
		t.Fatal(err)
	}
	web := e.container("blog-web-1", "app:1", b2N, "running", map[string]string{
		"com.docker.compose.project": "blog", "com.docker.compose.service": "web", "com.docker.compose.image": b2N})
	job, err := e.update(map[string]string{"worker": b2AppD2})
	if err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if w := e.mustContainer("blog-worker-1"); w.ImageID != b2N {
		t.Fatalf("worker still runs %s\n%s", w.ImageID, b2Steps(job))
	}
	if e.mustContainer("blog-web-1").ID != web {
		t.Fatal("web was recreated")
	}
	rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID)
	if len(rs) != 1 || rs[0].Service != "worker" || rs[0].OldImageID != b2O || e.tagOf("boxship-rollback:s.blog.web") != "" {
		t.Fatalf("records %+v", rs)
	}
	if got := e.goesBack(); got != "web,worker" {
		t.Fatalf("goes back: %s", got)
	}
	if job, err := e.rollback(); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	for _, c := range []string{"blog-web-1", "blog-worker-1"} {
		if e.mustContainer(c).ImageID != b2O {
			t.Fatalf("%s did not go back", c)
		}
	}
}

func TestStackRollbackOffers(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	target := func(ref, id string, services ...string) Target {
		tg := Target{Check: Check{ImageRef: ref, ImageID: id}}
		for _, s := range services {
			tg.Containers = append(tg.Containers, ContainerRef{Stack: "blog", Service: s, Managed: true})
		}
		return tg
	}
	rows := []store.RollbackRow{
		{ID: 1, Kind: store.RollbackStack, Target: "blog", Service: "app", ImageRef: b2AppRef, OldImageID: b2O, NewImageID: b2N, JobID: "1", CreatedAt: at},
		{ID: 2, Kind: store.RollbackStack, Target: "blog", Service: "db", ImageRef: b2DBRef, OldImageID: b2DB, NewImageID: b2N3, JobID: "2", CreatedAt: at.Add(time.Hour)},
	}
	got := StackRollbackOffers([]Target{target(b2AppRef, b2N, "app"), target(b2DBRef, b2N3, "db", "backup")}, rows, 24*time.Hour)
	if len(got) != 1 || got[0].Stack != "blog" || strings.Join(got[0].ServiceNames(), ",") != "backup,db" ||
		got[0].Services[0].ToImage != b2DB || !got[0].Expires.Equal(at.Add(25*time.Hour)) {
		t.Fatalf("%+v", got)
	}
	if got := StackRollbackOffers([]Target{target(b2DBRef, b2O, "db")}, rows, time.Hour); len(got) != 0 {
		t.Fatalf("offered after a change: %+v", got)
	}
}

// b1HoldAPI holds the registry answer of one reference back.
type b1HoldAPI struct {
	*dockertest.FakeAPI
	ref     string
	once    sync.Once
	asked   chan struct{}
	release chan struct{}
}

func (a *b1HoldAPI) DistributionInspect(ctx context.Context, ref string, o docker.PullOptions) (docker.DistributionInfo, error) {
	if ref == a.ref {
		first := false
		a.once.Do(func() { first = true })
		if first {
			close(a.asked)
			<-a.release
		}
	}
	return a.FakeAPI.DistributionInspect(ctx, ref, o)
}

// An update that ends while a full check of its host runs still shows the
// new version: the check looks again before it ends.
func TestRefreshDuringAFullCheck(t *testing.T) {
	e := newB1Env(t)
	ctx := context.Background()
	b1Run(e.local, "web", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	b1Run(e.local, "slow", "ghcr.io/o/b:1", b1D('2'), "ghcr.io/o/b@"+b1D('b'))
	e.local.Distribution = map[string]dockertest.DistributionResult{
		"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('c')}},
		"ghcr.io/o/b:1": {Info: docker.DistributionInfo{Digest: b1D('b')}},
	}
	hold := &b1HoldAPI{FakeAPI: e.local, ref: "ghcr.io/o/b:1", asked: make(chan struct{}), release: make(chan struct{})}
	e.reg.setAPI(hosts.LocalID, hold)
	done := make(chan error, 1)
	go func() { done <- e.c.CheckHost(ctx, hosts.LocalID) }()
	<-hold.asked

	// The update: web runs the new image now.
	e.local.AddImage(dockertest.Image{ID: b1D('3'), RepoTags: []string{"ghcr.io/o/a:1"}, RepoDigests: []string{"ghcr.io/o/a@" + b1D('c')}})
	if err := e.local.RemoveContainer(ctx, "web", true, false); err != nil {
		t.Fatal(err)
	}
	e.local.AddContainer(dockertest.Container{Name: "web", Image: "ghcr.io/o/a:1", ImageID: b1D('3')})
	u := NewUpdater(UpdaterConfig{Checker: e.c, Logger: quietLogger()})
	u.refreshChecks(hosts.LocalID)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		e.c.mu.Lock()
		again := e.c.state(hosts.LocalID).again
		e.c.mu.Unlock()
		if again {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the running check was not told")
		}
	}
	close(hold.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if c, ok := e.c.Result(hosts.LocalID, "ghcr.io/o/a:1", b1D('3')); !ok || c.Status != StatusCurrent {
		t.Fatalf("no result for the new image: %+v", e.c.Checks(hosts.LocalID))
	}
	if n := slices.IndexFunc(e.c.Checks(hosts.LocalID), func(c Check) bool { return c.ImageID == b1D('1') }); n >= 0 {
		t.Fatal("the old image's row is kept")
	}
	if e.c.Summary([]string{hosts.LocalID})[0].Running || e.c.refreshLater(hosts.LocalID) {
		t.Fatal("the check did not end")
	}
}
