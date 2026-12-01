package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe/probetest"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

// The server reads the agent's host counters and facts through the tunnel
// with the same client it uses in production (hostprobe.NewRemote).
func TestAgentHostAPIOverTunnel(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	want := probetest.HostCounters()
	facts := hostprobe.Facts{ProcMounted: true, GPUs: []hostprobe.GPU{}}
	probe := probetest.New(want, facts)
	newTestAgent(t, ts, testToken, sock, func(a *Agent) { a.HostProbe = probe; a.NoStacks = true })
	sess := ts.nextSession(t)
	r := hostprobe.NewRemote(sess.AgentHTTP())
	ctx := context.Background()
	got, err := r.Counters(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Time.Equal(want.Time) {
		t.Fatalf("time %v", got.Time)
	}
	got.Time = want.Time
	want.Notes = []string{}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("counters\n got %+v\nwant %+v", got, want)
	}
	if f, err := r.Facts(ctx); err != nil || !reflect.DeepEqual(f, facts) {
		t.Fatalf("facts %+v %v", f, err)
	}
	// A failing probe passes its reason on.
	probe.SetCounters(probetest.CountersStep{Err: &hostprobe.UnavailableError{Reason: "no /proc on this host"}})
	if _, err := r.Counters(ctx); !errors.Is(err, hostprobe.ErrUnavailable) || err.Error() != "no /proc on this host" {
		t.Fatalf("err %v", err)
	}
	// Only GET, only the two paths.
	for _, req := range [][2]string{{"POST", "/counters"}, {"DELETE", "/facts"}, {"GET", "/other"}, {"GET", ""}} {
		hreq, _ := http.NewRequestWithContext(ctx, req[0], "http://agent"+hostprobe.AgentPath+req[1], nil)
		resp, err := sess.AgentHTTP().Do(hreq)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("%s %s answered 200", req[0], req[1])
		}
	}
}

// An agent older than 0.5 (no host API) gives ErrNotSupported, which the
// server shows as "update the agent".
func TestAgentWithoutHostAPIIsOld(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, func(a *Agent) { a.NoHostProbe = true; a.NoStacks = true })
	sess := ts.nextSession(t)
	if _, err := hostprobe.NewRemote(sess.AgentHTTP()).Counters(context.Background()); !errors.Is(err, hostprobe.ErrNotSupported) {
		t.Fatalf("err %v", err)
	}
}

// The default host probe reads the real proc tree; where there is none
// (macOS, Windows) the server gets a reason, not a crash.
func TestAgentDefaultHostProbe(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, func(a *Agent) { a.NoStacks = true })
	sess := ts.nextSession(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := hostprobe.NewRemote(sess.AgentHTTP()).Counters(ctx)
	if err == nil {
		if c.Check() != nil || c.CPUs < 1 {
			t.Fatalf("counters %+v", c)
		}
		return
	}
	if !errors.Is(err, hostprobe.ErrUnavailable) || err.Error() == "" {
		t.Fatalf("err %v", err)
	}
}

// The host API is only part of the agent's own mux (served on agent
// streams, never on a port): the mux routes /agent/v1/host/* to it and
// nothing else.
func TestAgentMuxRoutesHostAPI(t *testing.T) {
	var hits []string
	host := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits = append(hits, r.URL.Path) })
	mux := apiHandler(newInfoState(time.Now(), nil), nil, host)
	for _, p := range []string{hostprobe.AgentPath + "/counters", hostprobe.AgentPath + "/facts", "/agent/v1/hostx", "/agent/v1/info"} {
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
	}
	if !slices.Equal(hits, []string{hostprobe.AgentPath + "/counters", hostprobe.AgentPath + "/facts"}) {
		t.Fatalf("hits %v", hits)
	}
	rec := httptest.NewRecorder()
	apiHandler(newInfoState(time.Now(), nil), nil, nil).ServeHTTP(rec, httptest.NewRequest("GET", hostprobe.AgentPath+"/counters", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("without the host API: %d", rec.Code)
	}
}

// b1Runner is a scripted stacks.Runner recording what the agent passed on.
type b1Runner struct {
	mu      sync.Mutex
	deploys []stacks.DeployRequest
	names   []string
}

func (r *b1Runner) Info(context.Context) (stacks.Info, error) {
	return stacks.Info{Enabled: true, Dir: "/opt/boxship/stacks", ComposeVersion: "2.40.3"}, nil
}

func (r *b1Runner) Deploy(_ context.Context, name string, req stacks.DeployRequest, out stacks.LineWriter) error {
	r.mu.Lock()
	r.deploys = append(r.deploys, req)
	r.names = append(r.names, name)
	r.mu.Unlock()
	for _, l := range []string{"pull", "create", "start"} {
		_ = out.WriteLine(stacks.Output(l))
	}
	return nil
}

func (r *b1Runner) Act(_ context.Context, _ string, req stacks.ActRequest, _ stacks.LineWriter) error {
	if req.Action == stacks.ActStop {
		return stacks.ErrBusy
	}
	return errors.New("compose failed")
}

func (r *b1Runner) RemoveFiles(context.Context, string) ([]string, error) {
	return []string{"/opt/boxship/stacks/web/data"}, nil
}

func b1Info(t *testing.T, ts *testServer) Info {
	t.Helper()
	sess := ts.nextSession(t)
	resp, err := sess.AgentHTTP().Get("http://agent/agent/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var info Info
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	return info
}

func TestAgentStacksAPIOverTunnel(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	run := &b1Runner{}
	newTestAgent(t, ts, testToken, sock, func(a *Agent) { a.Stacks = run })
	sess := ts.nextSession(t)
	r := stacks.NewRemote(sess.AgentHTTP())
	ctx := context.Background()

	in, err := r.Info(ctx)
	if err != nil || !in.Enabled || in.ComposeVersion != "2.40.3" {
		t.Fatalf("info %+v %v", in, err)
	}
	var lines []string
	out := stacks.LineWriterFunc(func(l stacks.Line) error { lines = append(lines, l.Text); return nil })
	auths := stacks.Auths{"ghcr.io": {Username: "me", Password: "ghp_secret"}}
	if err := r.Deploy(ctx, "web", stacks.DeployRequest{Compose: "c", Env: "E=1", Auths: auths, Pull: true}, out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lines, []string{"pull", "create", "start"}) {
		t.Errorf("lines %q", lines)
	}
	run.mu.Lock()
	got := run.deploys[0]
	run.mu.Unlock()
	if got.Compose != "c" || got.Env != "E=1" || !got.Pull || got.Auths["ghcr.io"] != auths["ghcr.io"] || run.names[0] != "web" {
		t.Errorf("deploy request %v", got)
	}
	if err := r.Act(ctx, "web", stacks.ActRequest{Action: stacks.ActStop}, stacks.Discard); !errors.Is(err, stacks.ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	if err := r.Act(ctx, "web", stacks.ActRequest{Action: stacks.ActStart}, stacks.Discard); err == nil || err.Error() != "compose failed" {
		t.Errorf("act: %v", err)
	}
	if kept, err := r.RemoveFiles(ctx, "web"); err != nil || len(kept) != 1 {
		t.Errorf("remove %v %v", kept, err)
	}
}

func TestAgentInfoListsStacks(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, func(a *Agent) { a.Stacks = &b1Runner{} })
	if info := b1Info(t, ts); !slices.Equal(info.Features, []string{stacks.FeatureStacks, hostprobe.FeatureHost}) {
		t.Fatalf("features %v", info.Features)
	}
}

// TestInfoFeaturesIncludeHost: a 0.5 agent lists "host" and serves the host
// API under /agent/v1/host (only through the agent mux); an agent built
// without it lists only "stacks".
func TestInfoFeaturesIncludeHost(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, func(a *Agent) { a.NoStacks = true })
	if info := b1Info(t, ts); !slices.Equal(info.Features, []string{hostprobe.FeatureHost}) {
		t.Fatalf("features %v", info.Features)
	}

	sock2, _ := enginetest.Start(t)
	ts2 := startServer(t, nil)
	newTestAgent(t, ts2, testToken, sock2, func(a *Agent) { a.NoHostProbe = true; a.Stacks = &b1Runner{} })
	if info := b1Info(t, ts2); !slices.Equal(info.Features, []string{stacks.FeatureStacks}) {
		t.Fatalf("features without the host API %v", info.Features)
	}
}

func TestAgentWithoutStacksIsOld(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, func(a *Agent) { a.NoStacks = true; a.NoHostProbe = true })
	sess := ts.nextSession(t)
	if _, err := stacks.NewRemote(sess.AgentHTTP()).Info(context.Background()); !errors.Is(err, stacks.ErrNotSupported) {
		t.Fatalf("err %v", err)
	}
	resp, err := sess.AgentHTTP().Get("http://agent/agent/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	if f, ok := raw["features"].([]any); !ok || len(f) != 0 {
		t.Fatalf("features %v", raw["features"])
	}
}

// The default runner uses BOXSHIP_STACKS_DIR and the container ID the agent
// found: inside a container without the mount, stacks are off with the
// line to add.
func TestAgentDefaultStacksRunnerChecksMount(t *testing.T) {
	sock, eng := enginetest.Start(t)
	self := strings.Repeat("c3", 32)
	eng.SetContainers(enginetest.Container{ID: self, Name: "boxship-agent", State: "running"})
	dir := t.TempDir()
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, func(a *Agent) {
		a.StacksDir = dir
		a.Root = fstest.MapFS{"proc/self/mountinfo": {Data: []byte(
			"1 2 0:1 /var/lib/docker/containers/" + self + "/hostname /etc/hostname rw - ext4 /dev/sda rw\n")}}
	})
	sess := ts.nextSession(t)
	in, err := stacks.NewRemote(sess.AgentHTTP()).Info(context.Background())
	if err != nil || in.Enabled || in.Dir != dir || !strings.Contains(in.Reason, "- "+dir+":"+dir) {
		t.Fatalf("info %+v %v", in, err)
	}
}
