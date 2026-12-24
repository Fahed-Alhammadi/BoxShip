package selfupdate

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// b3Sim is a fake engine that also plays the updater helper: when a
// helper container is started, onStart runs (by default the real
// RunHelper against this engine, in process), and the helper's output is
// served as its log. The helper container then has exited.
type b3Sim struct {
	*dockertest.FakeAPI
	mu      sync.Mutex
	logs    map[string]string // container ID → stdout
	onStart func(s *b3Sim, c dockertest.Container)
	started []dockertest.Container // helper containers as they were started
	async   bool                   // run the helper in a goroutine
	wg      sync.WaitGroup
}

func newB3Sim(f *dockertest.FakeAPI) *b3Sim {
	return &b3Sim{FakeAPI: f, logs: map[string]string{}, onStart: b3RunHelper}
}

// b3RunHelper runs the real helper for container c.
func b3RunHelper(s *b3Sim, c dockertest.Container) {
	a, err := ParseArgv(c.Req.Config.Cmd[1:])
	var out bytes.Buffer
	if err != nil {
		out.WriteString("bad argv: " + err.Error() + "\n")
	} else {
		RunHelper(context.Background(), s, a, c.ImageID, &out)
	}
	s.exitHelper(c.ID, out.String())
}

// exitHelper ends a helper with output.
func (s *b3Sim) exitHelper(id, out string) {
	s.mu.Lock()
	s.logs[id] = out
	s.mu.Unlock()
	_ = s.FakeAPI.ContainerAction(context.Background(), id, docker.Stop)
}

func (s *b3Sim) ContainerAction(ctx context.Context, id string, a docker.Action) error {
	if err := s.FakeAPI.ContainerAction(ctx, id, a); err != nil {
		return err
	}
	if a != docker.Start {
		return nil
	}
	c, ok := s.FakeAPI.Container(id)
	if !ok || c.Labels[docker.HelperLabel] != HelperLabelValue {
		return nil
	}
	s.mu.Lock()
	s.started = append(s.started, c)
	run := s.onStart
	s.mu.Unlock()
	if run == nil {
		return nil
	}
	if s.async {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			run(s, c)
		}()
		return nil
	}
	run(s, c)
	return nil
}

func (s *b3Sim) ContainerLogs(_ context.Context, id string, o docker.LogOptions) (io.ReadCloser, bool, error) {
	c, ok := s.FakeAPI.Container(id)
	if !ok {
		return nil, false, docker.NewError(docker.ErrNotFound, "No such container: "+id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return io.NopCloser(strings.NewReader(s.logs[c.ID])), false, nil
}

func (s *b3Sim) helpers() []dockertest.Container {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]dockertest.Container(nil), s.started...)
}

// b3Registry is a hosts.Registry over fixed hosts and engines.
type b3Registry struct {
	mu    sync.Mutex
	hosts []hosts.Host
	apis  map[string]docker.API
}

func (r *b3Registry) List(context.Context) []hosts.Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hosts.Host(nil), r.hosts...)
}

func (r *b3Registry) Get(_ context.Context, id string) (hosts.Host, docker.API, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, h := range r.hosts {
		if h.ID == id {
			return h, r.apis[id], nil
		}
	}
	return hosts.Host{}, nil, hosts.ErrUnknownHost
}

func (r *b3Registry) set(id string, fn func(h *hosts.Host)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.hosts {
		if r.hosts[i].ID == id {
			fn(&r.hosts[i])
		}
	}
}

// b3Env is an orchestrator over a local fake engine with the BoxShip
// server container, a real store and jobs.
type b3Env struct {
	t     *testing.T
	sim   *b3Sim
	reg   *b3Registry
	st    *store.Store
	jobs  *updates.Jobs
	o     *Orchestrator
	dir   string
	set   settings.Server
	setMu sync.Mutex
	now   time.Time
}

func newB3Env(t *testing.T, f *dockertest.FakeAPI, mutate func(c *Config)) *b3Env {
	t.Helper()
	b3Fast(t)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "boxship.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &b3Env{t: t, sim: newB3Sim(f), st: st, dir: dir, set: settings.Defaults(), now: time.Now()}
	e.set.SelfUpdateHealthSeconds = 30
	e.reg = &b3Registry{
		hosts: []hosts.Host{{ID: hosts.LocalID, Name: "local", Kind: hosts.KindLocal, Status: hosts.Online, SelfContainerID: b3Target}},
		apis:  map[string]docker.API{hosts.LocalID: e.sim},
	}
	e.jobs = updates.NewJobs(updates.JobsConfig{Store: st, Logger: b3Logger()})
	e.o = e.newOrch(mutate)
	return e
}

func (e *b3Env) settings() settings.Server {
	e.setMu.Lock()
	defer e.setMu.Unlock()
	return e.set
}

func (e *b3Env) newOrch(mutate func(c *Config)) *Orchestrator {
	c := Config{
		Store: e.st, Hosts: e.reg, Jobs: e.jobs, Settings: e.settings, DataDir: e.dir,
		DockerHost: "unix://" + b3Socket, Logger: b3Logger(), Version: "1.0.0",
		SocketGID: func(path string) (int, error) {
			if path != b3Socket {
				e.t.Errorf("socket group of %s", path)
			}
			return 998, nil
		},
	}
	if mutate != nil {
		mutate(&c)
	}
	return New(c)
}

func b3Logger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// check runs a check of BoxShip's own image (or joins the running one) to
// its end, download included.
func (e *b3Env) check(ctx context.Context) error {
	run := e.o.StartCheck(ctx, nil)
	<-run.done
	return run.Err()
}

// waitJob waits until job id has a final status and returns it.
func (e *b3Env) waitJob(id string) updates.Job {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		j, err := e.jobs.Get(context.Background(), id)
		if err == nil && j.Status.Final() {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	j, _ := e.jobs.Get(context.Background(), id)
	e.t.Fatalf("job %s did not end: %+v", id, j)
	return j
}
