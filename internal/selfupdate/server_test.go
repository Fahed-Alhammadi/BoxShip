package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// b3Bare is the fixture without the new image on the host: the registry
// serves b3NewDigest for b3Ref, and pulling it produces b3NewID.
func b3Bare(t *testing.T, newVersion string) *dockertest.FakeAPI {
	t.Helper()
	f := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}}
	f.AddImage(dockertest.Image{ID: b3OldID, RepoTags: []string{b3Ref}, RepoDigests: []string{b3Repo + "@" + b3OldDigest},
		Labels: b3Labels("1.0.0")})
	f.AddContainer(b3Container(b3Target, "boxship", b3OldID))
	f.Distribution = map[string]dockertest.DistributionResult{b3Ref: {Info: docker.DistributionInfo{Digest: b3NewDigest}}}
	f.RegistryImages = map[string]dockertest.Image{b3NewDigest: {ID: b3NewID, Labels: b3Labels(newVersion)}}
	return f
}

func TestStatusReasons(t *testing.T) {
	cases := map[string]struct {
		setup func(e *b3Env, f *dockertest.FakeAPI)
		want  string
	}{
		"supported": {func(*b3Env, *dockertest.FakeAPI) {}, ""},
		"not in a container": {func(e *b3Env, _ *dockertest.FakeAPI) {
			e.reg.set(hosts.LocalID, func(h *hosts.Host) { h.SelfContainerID = "" })
		}, "does not run in a container"},
		"TCP engine": {func(e *b3Env, _ *dockertest.FakeAPI) {
			e.o.cfg.DockerHost = "tcp://docker-proxy:2375"
		}, "over TCP"},
		"no socket mount": {func(e *b3Env, _ *dockertest.FakeAPI) {
			e.o.cfg.DockerHost = "unix:///run/other.sock"
		}, "not mounted"},
		"local build": {func(e *b3Env, f *dockertest.FakeAPI) {
			f.RemoveContainer(context.Background(), b3Target, true, false)
			local := f.AddImage(dockertest.Image{Labels: b3Labels("1.0.0")})
			f.AddContainer(b3Container(b3Target, "boxship", local))
		}, "built or loaded"},
		"pinned version": {func(e *b3Env, f *dockertest.FakeAPI) {
			f.RemoveContainer(context.Background(), b3Target, true, false)
			c := b3Container(b3Target, "boxship", b3OldID)
			c.Image = b3Repo + ":1.0.2"
			f.AddContainer(c)
		}, "pinned to 1.0.2; use :latest"},
		"pinned by digest": {func(e *b3Env, f *dockertest.FakeAPI) {
			f.RemoveContainer(context.Background(), b3Target, true, false)
			c := b3Container(b3Target, "boxship", b3OldID)
			c.Image = b3Repo + "@" + b3OldDigest
			f.AddContainer(c)
		}, "image ID or a digest"},
		"not a BoxShip image": {func(e *b3Env, f *dockertest.FakeAPI) {
			f.RemoveContainer(context.Background(), b3Target, true, false)
			other := f.AddImage(dockertest.Image{RepoDigests: []string{b3Repo + "@" + b3NewDigest}})
			f.AddContainer(b3Container(b3Target, "boxship", other))
		}, "official BoxShip image"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := b3Engine(t, "1.1.0")
			e := newB3Env(t, f, nil)
			c.setup(e, f)
			st := e.o.Status(context.Background())
			if c.want == "" {
				if !st.Supported || st.Reason != "" {
					t.Fatalf("status %+v", st)
				}
				if st.Current.Version != "1.0.0" || st.Current.ImageRef != b3Ref || st.Current.ImageID != b3OldID ||
					st.Current.Digest != b3OldDigest {
					t.Fatalf("current %+v", st.Current)
				}
				return
			}
			if st.Supported || !strings.Contains(st.Reason, c.want) {
				t.Fatalf("status %+v, want reason %q", st, c.want)
			}
			if st.Agents == nil {
				t.Fatal("agents must be a list")
			}
		})
	}
}

// StartCheck's Answered closes only once Status shows the registry's
// answer, so one click on "Check now" is enough.
func TestStartCheckAnswersWithTheResult(t *testing.T) {
	f := b3Bare(t, "1.1.0")
	e := newB3Env(t, f, nil)
	ctx := context.Background()
	finished := make(chan error, 1)
	run := e.o.StartCheck(ctx, func(err error) { finished <- err })
	select {
	case <-run.Answered():
	case <-time.After(10 * time.Second):
		t.Fatal("no answer")
	}
	if err := run.Err(); err != nil {
		t.Fatal(err)
	}
	if st := e.o.Status(ctx); st.Available == nil || st.Available.Digest != b3NewDigest {
		t.Fatalf("available %+v", st.Available)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}

	// A check that cannot run answers with the reason.
	f.Distribution[b3Ref] = dockertest.DistributionResult{Err: errors.New("registry unreachable")}
	run = e.o.StartCheck(ctx, nil)
	<-run.Answered()
	if run.Err() == nil {
		t.Fatal("want the check's error")
	}
}

func TestCheckDownloadsOncePerDigest(t *testing.T) {
	f := b3Bare(t, "1.1.0")
	e := newB3Env(t, f, nil)
	ctx := context.Background()
	if err := e.check(ctx); err != nil {
		t.Fatal(err)
	}
	st := e.o.Status(ctx)
	if st.Available == nil || st.Available.Version != "1.1.0" || st.Available.Digest != b3NewDigest || !st.Available.Downloaded ||
		st.Available.ImageID != b3NewID || st.Available.ChangelogURL != officialSource+"/releases/tag/v1.1.0" {
		t.Fatalf("available %+v", st.Available)
	}
	if err := e.check(ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.Calls("PullImage"); n != 1 {
		t.Fatalf("pulled %d times", n)
	}
	// The pull never moved the tag.
	if got := b3Tag(f, b3Ref); got != b3OldID {
		t.Fatalf("%s → %s", b3Ref, got)
	}
	calls := f.DistributionCalls()
	if len(calls) != 2 || calls[0].Ref != b3Ref {
		t.Fatalf("distribution calls %+v", calls)
	}

	// A newer digest arrives: it is downloaded and the previous download
	// (not installed) is removed by its digest reference.
	third := "sha256:" + strings.Repeat("3", 64)
	thirdID := "sha256:" + strings.Repeat("f", 64)
	f.Distribution[b3Ref] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: third}}
	f.RegistryImages[third] = dockertest.Image{ID: thirdID, Labels: b3Labels("1.2.0")}
	if err := e.check(ctx); err != nil {
		t.Fatal(err)
	}
	if st := e.o.Status(ctx); st.Available == nil || st.Available.Version != "1.2.0" || st.Available.Digest != third {
		t.Fatalf("available %+v", st.Available)
	}
	if _, ok := f.ImageByRef(b3NewID); ok {
		t.Fatal("the older download was kept")
	}
	if !slices.Contains(f.Recorded(), "remove-image "+b3Repo+"@"+b3NewDigest+" force=false") {
		t.Fatalf("calls %v", f.Recorded())
	}

	// The registry serves the running image again: nothing offered.
	f.Distribution[b3Ref] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: b3OldDigest}}
	if err := e.check(ctx); err != nil {
		t.Fatal(err)
	}
	if st := e.o.Status(ctx); st.Available != nil {
		t.Fatalf("available %+v", st.Available)
	}
}

func TestCheckOffers(t *testing.T) {
	cases := map[string]struct {
		running, newVersion string
		download            bool
		offered             bool
		version             string
	}{
		"newer":                  {"1.0.0", "1.1.0", true, true, "1.1.0"},
		"older is not offered":   {"1.0.0", "0.9.0", true, false, ""},
		"same is not offered":    {"1.0.0", "1.0.0", true, false, ""},
		"rc before release":      {"1.0.0-rc.1", "1.0.0", true, true, "1.0.0"},
		"dev offers any version": {"dev", "0.9.0", true, true, "0.9.0"},
		"invalid label":          {"1.0.0", "latest", true, false, ""},
		"download off":           {"1.0.0", "0.1.0", false, true, "unknown"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := b3Bare(t, c.newVersion)
			e := newB3Env(t, f, func(cfg *Config) { cfg.Version = c.running })
			e.set.SelfUpdateDownload = c.download
			if err := e.check(context.Background()); err != nil {
				t.Fatal(err)
			}
			st := e.o.Status(context.Background())
			if (st.Available != nil) != c.offered || (c.offered && st.Available.Version != c.version) {
				t.Fatalf("available %+v", st.Available)
			}
			if !c.download && f.Calls("PullImage") != 0 {
				t.Fatal("pulled with the download setting off")
			}
			if c.offered && !c.download && st.Available.Downloaded {
				t.Fatal("downloaded")
			}
		})
	}
}

// A foreign image under the same digest reference is never offered.
func TestCheckRefusesForeignImage(t *testing.T) {
	f := b3Bare(t, "1.1.0")
	f.RegistryImages[b3NewDigest] = dockertest.Image{ID: b3NewID, Labels: map[string]string{
		LabelImageTitle: ImageTitle, LabelImageSource: "https://example.com/evil", LabelImageVersion: "9.0.0"}}
	e := newB3Env(t, f, nil)
	_ = e.check(context.Background())
	st := e.o.Status(context.Background())
	if st.Available != nil && st.Available.Downloaded {
		t.Fatalf("available %+v", st.Available)
	}
	// UpdateServer refuses it.
	j, err := e.jobs.Start(context.Background(), updates.JobServer, hosts.LocalID, "boxship", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.UpdateServerWith(context.Background(), j, b3NewDigest, ServerUpdateOptions{}); err == nil || !strings.Contains(err.Error(), "another source") {
		t.Fatalf("err %v", err)
	}
	if got := e.waitJob(j.ID()); got.Status != updates.JobFailed {
		t.Fatalf("job %+v", got)
	}
}

func TestUpdateServerRefusals(t *testing.T) {
	ctx := context.Background()
	t.Run("digest not offered", func(t *testing.T) {
		e := newB3Env(t, b3Bare(t, "1.1.0"), nil)
		if err := e.check(ctx); err != nil {
			t.Fatal(err)
		}
		other := "sha256:" + strings.Repeat("4", 64)
		if err := e.o.CheckServerUpdate(ctx, other); !errors.Is(err, ErrNotOffered) {
			t.Fatalf("err %v", err)
		}
		if err := e.o.CheckServerUpdate(ctx, "sha256:XYZ"); !errors.Is(err, ErrNotOffered) {
			t.Fatalf("err %v", err)
		}
		j, _ := e.jobs.Start(ctx, updates.JobServer, hosts.LocalID, "boxship", 0)
		if err := e.o.UpdateServerWith(ctx, j, other, ServerUpdateOptions{}); !errors.Is(err, ErrNotOffered) {
			t.Fatalf("err %v", err)
		}
		if len(e.sim.helpers()) != 0 {
			t.Fatal("helper started")
		}
	})
	t.Run("not supported", func(t *testing.T) {
		e := newB3Env(t, b3Bare(t, "1.1.0"), func(c *Config) { c.DockerHost = "tcp://proxy:2375" })
		if err := e.o.CheckServerUpdate(ctx, b3NewDigest); !errors.Is(err, ErrNotSupported) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("backup fails", func(t *testing.T) {
		f := b3Bare(t, "1.1.0")
		e := newB3Env(t, f, nil)
		if err := e.check(ctx); err != nil {
			t.Fatal(err)
		}
		// A file where the backups folder should be.
		if err := os.WriteFile(filepath.Join(e.dir, "backups"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		j, _ := e.jobs.Start(ctx, updates.JobServer, hosts.LocalID, "boxship", 0)
		err := e.o.UpdateServerWith(ctx, j, b3NewDigest, ServerUpdateOptions{})
		if err == nil || !strings.Contains(err.Error(), "backup failed, nothing was changed") {
			t.Fatalf("err %v", err)
		}
		if len(e.sim.helpers()) != 0 || b3Tag(f, "boxship-rollback:server") != "" {
			t.Fatal("something changed")
		}
		if got := e.waitJob(j.ID()); got.Status != updates.JobFailed {
			t.Fatalf("job %+v", got)
		}
	})
}

// The whole server update: the helper is created exactly as specified,
// runs (in process, against the same engine), and a restarted server's
// Collect finishes the handed-over job.
func TestUpdateServerAndCollect(t *testing.T) {
	ctx := context.Background()
	f := b3Bare(t, "1.1.0")
	e := newB3Env(t, f, nil)
	if err := e.check(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := e.jobs.Start(ctx, updates.JobServer, hosts.LocalID, "boxship", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.UpdateServerWith(ctx, j, b3NewDigest, ServerUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.jobs.Get(ctx, j.ID()); got.Status != updates.JobHandedOver {
		t.Fatalf("job %+v", got)
	}

	// The helper's request, exactly.
	hs := e.sim.helpers()
	if len(hs) != 1 {
		t.Fatalf("helpers %d", len(hs))
	}
	h := hs[0]
	want := Args{Kind: KindServer, Target: b3Target, OldImage: b3OldID, NewImage: b3NewID, Ref: b3Ref,
		RollbackTag: "boxship-rollback:server", Job: j.ID(), Timeout: 30_000_000_000}
	if !slices.Equal(h.Req.Config.Cmd, want.Argv()) || h.Req.Config.Image != b3OldID || h.ImageID != b3OldID {
		t.Fatalf("helper cmd %v image %s", h.Req.Config.Cmd, h.Req.Config.Image)
	}
	if !slices.Equal(h.Req.Config.Entrypoint, []string{docker.HelperBinary}) || h.Req.Config.User != "0:0" {
		t.Fatalf("helper entrypoint/user %v %s", h.Req.Config.Entrypoint, h.Req.Config.User)
	}
	l := h.Req.Config.Labels
	if l[docker.HelperLabel] != HelperLabelValue || l[LabelJob] != j.ID() || l[LabelTarget] != b3Target {
		t.Fatalf("helper labels %v", l)
	}
	host := h.Req.Host
	if string(host.NetworkMode) != "none" || !host.ReadonlyRootfs || !slices.Equal(host.CapDrop, []string{"ALL"}) ||
		len(host.CapAdd) != 0 || !slices.Equal(host.GroupAdd, []string{"998"}) || host.Privileged {
		t.Fatalf("helper host config %+v", host)
	}
	binds := 0
	for _, m := range host.Mounts {
		if m.Type == "bind" {
			binds++
			if m.Source != b3HostSoc || m.Target != SocketInHelper {
				t.Fatalf("bind %+v", m)
			}
		}
	}
	if binds != 1 || len(host.Binds) != 0 {
		t.Fatalf("mounts %+v binds %v", host.Mounts, host.Binds)
	}

	// The helper ran: BoxShip runs the new image.
	if c := b3Running(t, f, "boxship"); c.ImageID != b3NewID {
		t.Fatalf("running %s", c.ImageID)
	}
	// A database backup exists.
	backups, _ := filepath.Glob(filepath.Join(e.dir, "backups", "backup-1.0.0-to-1.1.0-*.db"))
	if len(backups) != 1 {
		t.Fatalf("backups %v", backups)
	}

	// The restarted server: new jobs registry and orchestrator over the
	// same database.
	jobs2 := updates.NewJobs(updates.JobsConfig{Store: e.st, Logger: b3Logger()})
	if err := jobs2.Init(ctx); err != nil {
		t.Fatal(err)
	}
	e.jobs = jobs2
	o2 := e.newOrch(nil)
	o2.collectOnce(ctx)
	got, err := jobs2.Get(ctx, j.ID())
	if err != nil || got.Status != updates.JobDone || got.Error != "" {
		t.Fatalf("job %+v %v", got, err)
	}
	if _, ok := f.Container(h.ID); ok {
		t.Fatal("the helper was not removed")
	}
	rb, err := e.st.RollbackFor(ctx, hosts.LocalID, store.RollbackServer, "boxship", "")
	if err != nil || rb.OldImageID != b3OldID || rb.NewImageID != b3NewID || rb.NewDigest != b3NewDigest ||
		rb.RollbackTag != "boxship-rollback:server" || rb.ImageRef != b3Ref {
		t.Fatalf("rollback %+v %v", rb, err)
	}
}

const time30m = 30 * time.Minute

// Helpers this server does not own: removed only after the grace time,
// never while running or while their (agent) job runs.
func TestCollectUnknownHelpers(t *testing.T) {
	ctx := context.Background()
	f := b3Engine(t, "1.1.0")
	e := newB3Env(t, f, nil)
	img := b3OldID
	labels := func(job string) map[string]string {
		return map[string]string{docker.HelperLabel: HelperLabelValue, LabelJob: job, LabelTarget: b3Target}
	}
	agentJob, err := e.jobs.Start(ctx, updates.JobAgent, hosts.LocalID, "agent", 0)
	if err != nil {
		t.Fatal(err)
	}
	fresh := f.AddContainer(dockertest.Container{Name: "u1", ImageID: img, State: "exited", Created: e.now, Labels: labels("aaaaaaaaaaaaaaaa")})
	old := f.AddContainer(dockertest.Container{Name: "u2", ImageID: img, State: "exited", Created: e.now.Add(-time30m), Labels: labels("bbbbbbbbbbbbbbbb")})
	running := f.AddContainer(dockertest.Container{Name: "u3", ImageID: img, State: "running", Created: e.now.Add(-time30m), Labels: labels("cccccccccccccccc")})
	volumeHelper := f.AddContainer(dockertest.Container{Name: "u4", ImageID: img, State: "exited", Created: e.now.Add(-time30m),
		Labels: map[string]string{docker.HelperLabel: docker.HelperLabelValue}})
	mine := f.AddContainer(dockertest.Container{Name: "u5", ImageID: img, State: "exited", Created: e.now.Add(-time30m), Labels: labels(agentJob.ID())})

	e.o.collectOnce(ctx)
	for id, keep := range map[string]bool{fresh: true, old: false, running: true, volumeHelper: true, mine: true} {
		if _, ok := f.Container(id); ok != keep {
			t.Errorf("container %s kept=%v, want %v", id, ok, keep)
		}
	}
	agentJob.Finish(updates.JobDone, nil)
	e.o.collectOnce(ctx)
	if _, ok := f.Container(mine); ok {
		t.Error("the helper of a finished job was kept")
	}
}

// A handed-over server job whose helper left nothing fails after the
// health wait plus 15 minutes.
func TestCollectTimeout(t *testing.T) {
	ctx := context.Background()
	e := newB3Env(t, b3Engine(t, "1.1.0"), nil)
	j, _ := e.jobs.Start(ctx, updates.JobServer, hosts.LocalID, "boxship", 0)
	j.Finish(updates.JobHandedOver, nil)
	e.o.collectOnce(ctx)
	if got, _ := e.jobs.Get(ctx, j.ID()); got.Status != updates.JobHandedOver {
		t.Fatalf("job ended too early: %+v", got)
	}
	e.o.cfg.Now = func() time.Time { return time.Now().Add(time30m) }
	e.o.collectOnce(ctx)
	if got := e.waitJob(j.ID()); got.Status != updates.JobFailed || !strings.Contains(got.Error, "left no result") {
		t.Fatalf("job %+v", got)
	}
}

// With the previous image not kept (Settings → Server), a successful server
// update removes the pin and the previous image at once (its repo digest
// alone would keep it), together with the image an earlier record kept,
// and stores no record.
func TestUpdateServerKeepZeroRemovesPreviousImage(t *testing.T) {
	ctx := context.Background()
	f := b3Bare(t, "1.1.0")
	e := newB3Env(t, f, nil)
	e.set.UpdatesKeepRollbackDays = 0
	const older = "sha256:" + "4444444444444444444444444444444444444444444444444444444444444444"
	f.AddImage(dockertest.Image{ID: older, RepoDigests: []string{b3Repo + "@sha256:" + strings.Repeat("3", 64)}})
	if _, err := e.st.PutRollback(ctx, store.RollbackRow{HostID: hosts.LocalID, Kind: store.RollbackServer, Target: "boxship",
		ImageRef: b3Ref, OldImageID: older, NewImageID: b3OldID, RollbackTag: "boxship-rollback:server", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := e.check(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := e.jobs.Start(ctx, updates.JobServer, hosts.LocalID, "boxship", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.UpdateServerWith(ctx, j, b3NewDigest, ServerUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	jobs2 := updates.NewJobs(updates.JobsConfig{Store: e.st, Logger: b3Logger()})
	if err := jobs2.Init(ctx); err != nil {
		t.Fatal(err)
	}
	e.jobs = jobs2
	e.newOrch(nil).collectOnce(ctx)
	if got, err := jobs2.Get(ctx, j.ID()); err != nil || got.Status != updates.JobDone {
		t.Fatalf("job %+v %v", got, err)
	}
	if c := b3Running(t, f, "boxship"); c.ImageID != b3NewID {
		t.Fatalf("running %s", c.ImageID)
	}
	for _, id := range []string{b3OldID, older} {
		if _, ok := f.ImageByRef(id); ok {
			t.Fatalf("previous image %s is still there", id)
		}
	}
	if _, ok := f.ImageByRef(b3NewID); !ok {
		t.Fatal("the new image was removed")
	}
	if rs, _ := e.st.Rollbacks(ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatalf("records %+v", rs)
	}
}

// b3HangOnce is an engine whose first image removal never answers (until
// the caller gives up).
type b3HangOnce struct {
	docker.API
	mu   sync.Mutex
	hung bool
}

func (h *b3HangOnce) RemoveImage(ctx context.Context, ref string, force bool) (docker.RemoveReport, error) {
	h.mu.Lock()
	first := !h.hung
	h.hung = true
	h.mu.Unlock()
	if first {
		<-ctx.Done()
		return docker.RemoveReport{}, ctx.Err()
	}
	return h.API.RemoveImage(ctx, ref, force)
}

// TestUpdateServerKeepZeroEngineHangs: an image removal that never answers
// right after the update is given up and tried again, so the previous
// image still goes at once and finishing the job does not stall.
func TestUpdateServerKeepZeroEngineHangs(t *testing.T) {
	ctx := context.Background()
	f := b3Bare(t, "1.1.0")
	e := newB3Env(t, f, nil)
	e.set.UpdatesKeepRollbackDays = 0
	oldTimeout, oldWait := dropAttemptTimeout, dropRetryWait
	dropAttemptTimeout, dropRetryWait = 50*time.Millisecond, time.Millisecond
	t.Cleanup(func() { dropAttemptTimeout, dropRetryWait = oldTimeout, oldWait })
	if err := e.check(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := e.jobs.Start(ctx, updates.JobServer, hosts.LocalID, "boxship", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.UpdateServerWith(ctx, j, b3NewDigest, ServerUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	jobs2 := updates.NewJobs(updates.JobsConfig{Store: e.st, Logger: b3Logger()})
	if err := jobs2.Init(ctx); err != nil {
		t.Fatal(err)
	}
	e.jobs = jobs2
	e.reg.apis[hosts.LocalID] = &b3HangOnce{API: e.sim}
	done := make(chan struct{})
	go func() {
		e.newOrch(nil).collectOnce(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("finishing the update stalled on the engine")
	}
	if got, err := jobs2.Get(ctx, j.ID()); err != nil || got.Status != updates.JobDone {
		t.Fatalf("job %+v %v", got, err)
	}
	if _, ok := f.ImageByRef(b3OldID); ok {
		t.Fatal("the previous image is still there")
	}
	if rs, _ := e.st.Rollbacks(ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatalf("records %+v", rs)
	}
}

// A failed background download is tried again on a later check once its
// backoff passed (5 min, doubling), at most once per check; the status
// shows the failure apart from the offer, and a success clears it.
func TestCheckRetriesFailedDownload(t *testing.T) {
	f := b3Bare(t, "1.1.0")
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	advance := func(d time.Duration) { clockMu.Lock(); now = now.Add(d); clockMu.Unlock() }
	e := newB3Env(t, f, func(c *Config) { c.Now = clock })
	ctx := context.Background()
	check := func(wantPulls int) SystemUpdate {
		t.Helper()
		if err := e.check(ctx); err != nil {
			t.Fatal(err)
		}
		if n := f.Calls("PullImage"); n != wantPulls {
			t.Fatalf("pulled %d times, want %d", n, wantPulls)
		}
		return e.o.Status(ctx)
	}
	wantFailed := func(st SystemUpdate, failures int, next time.Time) {
		t.Helper()
		if st.Available == nil || st.Available.Digest != b3NewDigest || st.Available.Downloaded {
			t.Fatalf("available %+v", st.Available)
		}
		d := st.Download
		if d == nil || d.State != DownloadFailed || d.Failures != failures || !d.NextAttempt.Equal(next) ||
			!strings.Contains(d.Error, "registry timeout") {
			t.Fatalf("download %+v", d)
		}
	}

	f.Errs = map[string]error{"PullImage": errors.New("registry timeout")}
	start := clock()
	wantFailed(check(1), 1, start.Add(5*time.Minute))

	// Before the backoff passed: no new pull.
	advance(4 * time.Minute)
	wantFailed(check(1), 1, start.Add(5*time.Minute))

	// After it: one more try, failing again; the wait doubles.
	advance(time.Minute)
	wantFailed(check(2), 2, start.Add(5*time.Minute+10*time.Minute))

	// The registry works again, the next try waits for the backoff and
	// then downloads the same digest.
	delete(f.Errs, "PullImage")
	advance(9 * time.Minute)
	wantFailed(check(2), 2, start.Add(15*time.Minute))
	advance(time.Minute)
	st := check(3)
	if st.Available == nil || !st.Available.Downloaded || st.Available.Version != "1.1.0" || st.Download != nil {
		t.Fatalf("available %+v download %+v", st.Available, st.Download)
	}
}

func TestDownloadRetryWait(t *testing.T) {
	for failures, want := range map[int]time.Duration{
		1: 5 * time.Minute, 2: 10 * time.Minute, 3: 20 * time.Minute, 7: 320 * time.Minute, 8: 6 * time.Hour, 50: 6 * time.Hour,
	} {
		if got := downloadRetryWait(failures); got != want {
			t.Errorf("%d failures: %s, want %s", failures, got, want)
		}
	}
}

// The API shape of a failed download; omitted without a failure.
func TestDownloadStateJSON(t *testing.T) {
	b, err := json.Marshal(SystemUpdate{Download: &DownloadState{State: DownloadFailed, Error: "boom", Failures: 2,
		NextAttempt: time.Date(2026, 12, 16, 10, 15, 0, 0, time.UTC)}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"download":{"state":"failed","error":"boom","failures":2,"nextAttempt":"2026-12-16T10:15:00Z"}`; !strings.Contains(string(b), want) {
		t.Fatalf("json %s", b)
	}
	if b, _ := json.Marshal(SystemUpdate{}); strings.Contains(string(b), "download") {
		t.Fatalf("json %s", b)
	}
}

// While previous images are kept, only the newest one is: the image an
// earlier update kept has no record any more and goes.
func TestUpdateServerDropsTheEarlierKeptImage(t *testing.T) {
	ctx := context.Background()
	f := b3Bare(t, "1.1.0")
	e := newB3Env(t, f, nil)
	const older = "sha256:" + "4444444444444444444444444444444444444444444444444444444444444444"
	f.AddImage(dockertest.Image{ID: older, RepoDigests: []string{b3Repo + "@sha256:" + strings.Repeat("3", 64)}})
	if _, err := e.st.PutRollback(ctx, store.RollbackRow{HostID: hosts.LocalID, Kind: store.RollbackServer, Target: "boxship",
		ImageRef: b3Ref, OldImageID: older, NewImageID: b3OldID, RollbackTag: "boxship-rollback:server", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := e.check(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := e.jobs.Start(ctx, updates.JobServer, hosts.LocalID, "boxship", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.UpdateServerWith(ctx, j, b3NewDigest, ServerUpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	jobs2 := updates.NewJobs(updates.JobsConfig{Store: e.st, Logger: b3Logger()})
	if err := jobs2.Init(ctx); err != nil {
		t.Fatal(err)
	}
	e.jobs = jobs2
	e.newOrch(nil).collectOnce(ctx)
	if _, ok := f.ImageByRef(older); ok {
		t.Fatal("the image from two updates ago is still there")
	}
	if _, ok := f.ImageByRef(b3OldID); !ok {
		t.Fatal("the previous image is gone")
	}
	if rs, _ := e.st.Rollbacks(ctx, hosts.LocalID); len(rs) != 1 || rs[0].OldImageID != b3OldID {
		t.Fatalf("records %+v", rs)
	}
}
