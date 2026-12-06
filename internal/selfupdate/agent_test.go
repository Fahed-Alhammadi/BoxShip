package selfupdate

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// Agent fixture: an agent host whose agent runs an older image of the
// server's repository. Pulling the server's digest there produces the
// host's own platform image (another ID than the server's).
var (
	b3AgentOld    = "sha256:" + strings.Repeat("7", 64)
	b3AgentNew    = "sha256:" + strings.Repeat("8", 64)
	b3AgentDigest = "sha256:" + strings.Repeat("6", 64)
)

type b3Agent struct {
	id, name, self string
	sim            *b3Sim
}

// addB3Agent adds an online agent host running version on b3AgentOld.
func (e *b3Env) addB3Agent(id, name, version string) *b3Agent {
	e.t.Helper()
	if _, err := e.st.CreateHost(context.Background(), id, name); err != nil {
		e.t.Fatal(err)
	}
	f := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}}
	f.AddImage(dockertest.Image{ID: b3AgentOld, RepoTags: []string{b3Ref}, RepoDigests: []string{b3Repo + "@" + b3AgentDigest},
		Labels: b3Labels(version)})
	f.RegistryImages = map[string]dockertest.Image{b3OldDigest: {ID: b3AgentNew, Labels: b3Labels("1.1.0")}}
	self := strings.Repeat(id[:1], 64)
	c := b3Container(self, "boxship-agent", b3AgentOld)
	c.Req.Config.Cmd = []string{"agent"}
	f.AddContainer(c)
	a := &b3Agent{id: id, name: name, self: self, sim: newB3Sim(f)}
	a.sim.async = true
	a.sim.onStart = func(s *b3Sim, c dockertest.Container) { e.agentRestarts(a, c, nil) }
	e.reg.mu.Lock()
	e.reg.hosts = append(e.reg.hosts, hosts.Host{ID: id, Name: name, Kind: hosts.KindAgent, Status: hosts.Online,
		SelfContainerID: self, Agent: &hosts.AgentInfo{Version: version}})
	e.reg.apis[id] = a.sim
	e.reg.mu.Unlock()
	return a
}

// agentRestarts plays an agent update on the agent host: the agent goes
// offline, the helper runs (or out is printed instead), and the agent
// comes back from whatever container runs then.
func (e *b3Env) agentRestarts(a *b3Agent, c dockertest.Container, out *string) {
	e.reg.set(a.id, func(h *hosts.Host) { h.Status = hosts.Offline })
	var buf bytes.Buffer
	if out != nil {
		buf.WriteString(*out)
	} else {
		args, err := ParseArgv(c.Req.Config.Cmd[1:])
		if err != nil {
			buf.WriteString(err.Error())
		} else {
			RunHelper(context.Background(), a.sim, args, c.ImageID, &buf)
		}
	}
	a.sim.exitHelper(c.ID, buf.String())
	if cur, ok := a.sim.Container("boxship-agent"); ok {
		e.reg.set(a.id, func(h *hosts.Host) { h.Status, h.SelfContainerID = hosts.Online, cur.ID })
	}
}

func b3AgentFast(t *testing.T) {
	t.Helper()
	oldPoll, oldWait := agentPoll, agentWait
	agentPoll = time.Millisecond
	t.Cleanup(func() { agentPoll, agentWait = oldPoll, oldWait })
}

func TestAgentUpdateHappyPath(t *testing.T) {
	for _, c := range []struct {
		name, server, agent, helperImage string
		keepZero                         bool
	}{
		{"0.x agent: the new image runs the helper", "1.0.0", "0.9.0", b3AgentNew, false},
		{"1.x agent: its own image runs the helper", "1.1.0", "1.0.0", b3AgentOld, false},
		{"previous image not kept: removed at once", "1.1.0", "1.0.0", b3AgentOld, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			b3AgentFast(t)
			ctx := context.Background()
			e := newB3Env(t, b3Engine(t, "1.1.0"), func(cfg *Config) { cfg.Version = c.server })
			a := e.addB3Agent("bbbbbbbbbbbb", "nas", c.agent)
			if c.keepZero {
				e.set.UpdatesKeepRollbackDays = 0
			}
			agentInfo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/agent/v1/info" {
					w.WriteHeader(404)
					return
				}
				_, _ = w.Write([]byte(`{"version":"x","socketGid":999}`))
			}))
			defer agentInfo.Close()
			e.o.agentHTTP = func(hostID string) (*http.Client, bool) {
				if hostID != a.id {
					t.Errorf("agent API of %s", hostID)
				}
				cl := agentInfo.Client()
				cl.Transport = b3Rewrite{base: agentInfo.URL}
				return cl, true
			}

			st := e.o.Status(ctx)
			if len(st.Agents) != 1 || !st.Agents[0].CanUpdate || st.Agents[0].Version != c.agent || st.Agents[0].ImageID != b3AgentOld {
				t.Fatalf("agents %+v", st.Agents)
			}
			j, err := e.jobs.Start(ctx, updates.JobAgent, a.id, "agent", 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := e.o.UpdateAgent(ctx, j, a.id, ""); err != nil {
				t.Fatal(err)
			}
			a.sim.wg.Wait()
			got := e.waitJob(j.ID())
			if got.Status != updates.JobDone {
				t.Fatalf("job %+v", got)
			}
			// Pulled by the server's digest on the agent host.
			if !slices.Contains(a.sim.Recorded(), "pull "+b3Repo+"@"+b3OldDigest+" auth=false") {
				t.Fatalf("agent calls %v", a.sim.Recorded())
			}
			// The helper ran on the agent host, not on the server's.
			if len(e.sim.helpers()) != 0 {
				t.Fatal("a helper was created on the server's engine")
			}
			hs := a.sim.helpers()
			if len(hs) != 1 {
				t.Fatalf("agent helpers %d", len(hs))
			}
			h := hs[0]
			if h.ImageID != c.helperImage || !slices.Equal(h.Req.Host.GroupAdd, []string{"999"}) {
				t.Fatalf("helper image %s groups %v", h.ImageID, h.Req.Host.GroupAdd)
			}
			if h.Req.Config.Cmd[2] != KindAgent {
				t.Fatalf("cmd %v", h.Req.Config.Cmd)
			}
			if _, ok := a.sim.Container(h.ID); ok {
				t.Fatal("the helper was not removed")
			}
			cur := b3Running(t, a.sim.FakeAPI, "boxship-agent")
			if cur.ImageID != b3AgentNew || slices.Equal(cur.Req.Config.Cmd, nil) {
				t.Fatalf("agent runs %s", cur.ImageID)
			}
			for _, r := range a.sim.ExecRuns() {
				if !slices.Equal(r.Cmd, []string{"boxship", "healthcheck", "--connected"}) {
					t.Fatalf("health exec %v", r.Cmd)
				}
			}
			rb, err := e.st.RollbackFor(ctx, a.id, store.RollbackAgent, "boxship", "")
			switch {
			case c.keepZero:
				if err == nil {
					t.Fatalf("rollback record kept %+v", rb)
				}
				if _, ok := a.sim.ImageByRef(b3AgentOld); ok {
					t.Fatal("the previous agent image is still there")
				}
			case err != nil || rb.OldImageID != b3AgentOld || rb.NewImageID != b3AgentNew || rb.NewDigest != b3OldDigest:
				t.Fatalf("rollback %+v %v", rb, err)
			}
			// Now up to date.
			if st := e.o.Status(ctx); st.Agents[0].CanUpdate || st.Agents[0].Reason != reasonUpToDate {
				t.Fatalf("agents after %+v", st.Agents)
			}
		})
	}
}

// b3Rewrite sends every request to base (the agent API test server).
type b3Rewrite struct{ base string }

func (r b3Rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	u := *req.URL
	u.Scheme, u.Host = "http", strings.TrimPrefix(r.base, "http://")
	out := req.Clone(req.Context())
	out.URL = &u
	return http.DefaultTransport.RoundTrip(out)
}

func TestAgentUpdateFailures(t *testing.T) {
	cases := map[string]struct {
		setup      func(e *b3Env, a *b3Agent)
		wantStatus updates.JobStatus
		wantErr    string
	}{
		"helper rolled back": {func(e *b3Env, a *b3Agent) {
			a.sim.onStart = func(s *b3Sim, c dockertest.Container) {
				out := `{"job":"` + c.Labels[LabelJob] + `","outcome":"rolled-back","error":"not healthy","oldContainerId":"` + a.self + `"}`
				e.agentRestarts(a, c, &out)
			}
		}, updates.JobRolledBack, "previous one was restored"},
		"never reconnects": {func(e *b3Env, a *b3Agent) {
			agentWait = func(time.Duration) time.Duration { return 50 * time.Millisecond }
			a.sim.onStart = func(s *b3Sim, c dockertest.Container) {
				e.reg.set(a.id, func(h *hosts.Host) { h.Status = hosts.Offline })
			}
		}, updates.JobFailed, "has not reconnected"},
		"unhealthy new agent": {func(e *b3Env, a *b3Agent) {
			a.sim.Behaviors = map[string]dockertest.Behavior{"boxship-agent": {ExitAfter: 1, ExitCode: 1}}
		}, updates.JobRolledBack, "previous one was restored"},
		"offline": {func(e *b3Env, a *b3Agent) {
			e.reg.set(a.id, func(h *hosts.Host) { h.Status = hosts.Offline })
		}, updates.JobFailed, "offline"},
		"engine over TCP": {func(e *b3Env, a *b3Agent) {
			a.sim.RemoveContainer(context.Background(), a.self, true, false)
			c := b3Container(a.self, "boxship-agent", b3AgentOld)
			c.Req.Config.Env = []string{"BOXSHIP_DOCKER_HOST=tcp://proxy:2375"}
			a.sim.AddContainer(c)
		}, updates.JobFailed, "over TCP"},
		"agent newer than the server": {func(e *b3Env, a *b3Agent) {
			e.reg.set(a.id, func(h *hosts.Host) { h.Agent = &hosts.AgentInfo{Version: "1.5.0"} })
		}, updates.JobFailed, "update the server first"},
		"foreign image under the digest": {func(e *b3Env, a *b3Agent) {
			a.sim.RegistryImages[b3OldDigest] = dockertest.Image{ID: b3AgentNew, Labels: map[string]string{
				LabelImageTitle: ImageTitle, LabelImageSource: "https://example.com/evil"}}
		}, updates.JobFailed, "another source"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b3AgentFast(t)
			ctx := context.Background()
			e := newB3Env(t, b3Engine(t, "1.1.0"), nil)
			a := e.addB3Agent("bbbbbbbbbbbb", "nas", "0.9.0")
			c.setup(e, a)
			j, err := e.jobs.Start(ctx, updates.JobAgent, a.id, "agent", 0)
			if err != nil {
				t.Fatal(err)
			}
			_ = e.o.UpdateAgent(ctx, j, a.id, "")
			a.sim.wg.Wait()
			got := e.waitJob(j.ID())
			if got.Status != c.wantStatus || !strings.Contains(got.Error, c.wantErr) {
				t.Fatalf("job %+v, want %s %q", got, c.wantStatus, c.wantErr)
			}
			if c.wantStatus == updates.JobRolledBack {
				if cur := b3Running(t, a.sim.FakeAPI, "boxship-agent"); cur.ID != a.self {
					t.Fatalf("agent container %s", cur.ID)
				}
			}
			if _, err := e.st.RollbackFor(ctx, a.id, store.RollbackAgent, "boxship", ""); err == nil {
				t.Fatal("rollback record after a failed update")
			}
		})
	}
}

// Only the digest shown for the agent can be installed.
func TestAgentUpdateRefusesOtherDigest(t *testing.T) {
	ctx := context.Background()
	e := newB3Env(t, b3Engine(t, "1.1.0"), nil)
	a := e.addB3Agent("bbbbbbbbbbbb", "nas", "0.9.0")
	j, _ := e.jobs.Start(ctx, updates.JobAgent, a.id, "agent", 0)
	err := e.o.UpdateAgent(ctx, j, a.id, "sha256:"+strings.Repeat("4", 64))
	if err == nil || !strings.Contains(err.Error(), "only the version shown") {
		t.Fatalf("err %v", err)
	}
	if a.sim.Calls("PullImage") != 0 {
		t.Fatal("pulled")
	}
}

func TestUpdateAllAgentsStopsAtFirstFailure(t *testing.T) {
	b3AgentFast(t)
	ctx := context.Background()
	e := newB3Env(t, b3Engine(t, "1.1.0"), nil)
	first := e.addB3Agent("bbbbbbbbbbbb", "alpha", "0.9.0")
	second := e.addB3Agent("dddddddddddd", "beta", "0.9.0")
	off := e.addB3Agent("eeeeeeeeeeee", "gamma", "0.9.0")
	e.reg.set(off.id, func(h *hosts.Host) { h.Status = hosts.Offline })
	first.sim.Behaviors = map[string]dockertest.Behavior{"boxship-agent": {Health: []string{"unhealthy"}}}

	j, err := e.jobs.Start(ctx, updates.JobAgentsAll, "", "agents", 0)
	if err != nil {
		t.Fatal(err)
	}
	_ = e.o.UpdateAllAgents(ctx, j)
	first.sim.wg.Wait()
	got := e.waitJob(j.ID())
	if got.Status != updates.JobRolledBack || !strings.Contains(got.Error, "alpha") {
		t.Fatalf("job %+v", got)
	}
	want := map[string]updates.JobStatus{"alpha": updates.JobRolledBack, "beta": updates.JobSkipped, "gamma": updates.JobSkipped}
	if len(got.Items) != 3 {
		t.Fatalf("items %+v", got.Items)
	}
	for _, it := range got.Items {
		if it.Status != want[it.Target] {
			t.Errorf("item %+v", it)
		}
	}
	if got.Items[2].Error != reasonOffline {
		t.Errorf("offline item %+v", got.Items[2])
	}
	if second.sim.Calls("PullImage") != 0 || len(second.sim.helpers()) != 0 {
		t.Fatal("the second agent was touched")
	}

	// All up to date (after the second agent is updated by hand): nothing
	// to do.
	first.sim.Behaviors = nil
	j2, _ := e.jobs.Start(ctx, updates.JobAgentsAll, "", "agents", 0)
	_ = e.o.UpdateAllAgents(ctx, j2)
	first.sim.wg.Wait()
	second.sim.wg.Wait()
	if got := e.waitJob(j2.ID()); got.Status != updates.JobDone {
		t.Fatalf("second run %+v", got)
	}
	j3, _ := e.jobs.Start(ctx, updates.JobAgentsAll, "", "agents", 0)
	_ = e.o.UpdateAllAgents(ctx, j3)
	if got := e.waitJob(j3.ID()); got.Status != updates.JobDone || len(got.Items) != 1 || got.Items[0].Target != "gamma" {
		t.Fatalf("third run %+v", got)
	}
}
