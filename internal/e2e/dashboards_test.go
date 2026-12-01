package e2e

// Milestone 5 end to end, in process: the real server with the real
// metrics collector (on the wall clock, with a short interval), the local
// host's probe and each agent's probe reading temporary proc trees copied
// from internal/hostprobe/testdata, real agents over the tunnel, a raw
// (hostile) agent, GPU detection from engine-info fixtures and the
// branding API.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/agent"
	"github.com/fahed-alhammadi/boxship/internal/branding"
	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/metrics"
	"github.com/fahed-alhammadi/boxship/internal/server"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// dashTick is the collector's interval in these tests (seconds). Settings
// allow 15 s at least; the collector reads its interval from a function,
// so the tests shorten it there. Each host gets half of it per tick.
// floodTick is the interval of the hostile test, whose flooding host
// lists 2000 containers through the tunnel in every tick (-race on a slow
// runner needs the time).
const (
	dashTick  = 2
	floodTick = 4
)

// The proc-nvidia fixture's GPUs, in bus order.
const (
	gpuT4   = "GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6"
	gpu3090 = "GPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b"
)

// Expected memory of the proc-host fixture (meminfo, bytes).
const (
	procHostMemTotal = 16303428 << 10
	procHostMemUsed  = (16303428 - 9876540) << 10
)

// procTree copies fixture trees (internal/hostprobe/testdata/<name>) into
// one new temporary folder and returns it.
func procTree(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "hostprobe", "testdata", n))); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// procStepper is a real hostprobe.NewLocal on a temporary proc tree whose
// counters move before every read: CPU by 300 user + 100 system + 100 idle
// jiffies (80 % busy), and eth0 by NetStep bytes received (half as many
// sent) when the tree has 1/net/dev. Every read advances, so any two reads
// of one boot give 80 % CPU.
type procStepper struct {
	mu      sync.Mutex
	dir     string // the tree the steps are written to
	inner   hostprobe.Probe
	n       uint64
	rx      uint64
	netStep uint64
	statTop []byte // the fixture's stat without its first line
	hasNet  bool
}

// newStepper reads hostProc (the host's /proc; "" or missing: none) with
// ownProc as the fallback; the steps go to the tree that is read.
func newStepper(t *testing.T, hostProc, ownProc string) *procStepper {
	t.Helper()
	dir := ownProc
	if hostProc != "" {
		if _, err := os.Stat(hostProc); err == nil {
			dir = hostProc
		}
	}
	stat, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := bytes.Cut(stat, []byte("\n"))
	_, netErr := os.Stat(filepath.Join(dir, "1", "net", "dev"))
	p := &procStepper{dir: dir, statTop: rest, hasNet: netErr == nil, netStep: 10_000,
		inner: hostprobe.NewLocal(hostprobe.LocalConfig{HostProc: hostProc, OwnProc: ownProc})}
	return p
}

func (p *procStepper) setNetStep(n uint64) {
	p.mu.Lock()
	p.netStep = n
	p.mu.Unlock()
}

func (p *procStepper) Counters(ctx context.Context) (hostprobe.Counters, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	p.rx += p.netStep
	stat := fmt.Sprintf("cpu  %d 290696 %d %d 16683 0 25195 175 0 0\n", 10132153+300*p.n, 3084719+100*p.n, 46828483+100*p.n)
	if err := os.WriteFile(filepath.Join(p.dir, "stat"), append([]byte(stat), p.statTop...), 0o644); err != nil {
		return hostprobe.Counters{}, err
	}
	if p.hasNet {
		dev := "Inter-|   Receive                                                |  Transmit\n" +
			" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n" +
			"    lo: 92340112  381002    0    0    0     0          0         0 92340112  381002    0    0    0     0       0          0\n" +
			fmt.Sprintf("  eth0: %d 4123456 0 0 0 0 0 0 %d 2345678 0 0 0 0 0 0\n", 5368709120+p.rx, 1073741824+p.rx/2)
		if err := os.WriteFile(filepath.Join(p.dir, "1", "net", "dev"), []byte(dev), 0o644); err != nil {
			return hostprobe.Counters{}, err
		}
	}
	return p.inner.Counters(ctx)
}

func (p *procStepper) Facts(ctx context.Context) (hostprobe.Facts, error) { return p.inner.Facts(ctx) }

// dashEnv is env with the Milestone 5 dependencies: DB-backed settings,
// branding, the local probe and a running metrics collector.
type dashEnv struct {
	*env
	svc       *settings.Service
	coll      *metrics.Collector
	localProc *procStepper
}

// newDashEnv starts the server with the collector; before (may be nil)
// runs on the store before the collector's first sweep.
func newDashEnv(t *testing.T, tick int, localProbe hostprobe.Probe, before func(d *server.Deps)) *dashEnv {
	t.Helper()
	de := &dashEnv{}
	e := newEnvWith(t, func(d *server.Deps, _ docker.API) {
		ctx := context.Background()
		svc, err := settings.New(ctx, d.Store, new(slog.LevelVar))
		if err != nil {
			t.Fatal(err)
		}
		brand, err := branding.New(ctx, d.Store)
		if err != nil {
			t.Fatal(err)
		}
		d.Settings, d.Branding, d.LocalProbe = svc, brand, localProbe
		hub := d.Hub
		d.Metrics = metrics.New(metrics.Config{
			Store: d.Store, Hosts: d.Hosts, Logger: d.Logger,
			// The admin's settings, with a test interval, a 1 s live view
			// and no disk helper (the smoke test proves the helper).
			Settings: func() settings.Server {
				v := svc.Get()
				v.MetricsIntervalSeconds, v.MetricsLiveSeconds, v.MetricsDiskMinutes = tick, 1, 0
				return v
			},
			Probe: func(h hosts.Host) hostprobe.Probe { return server.SelectHostProbe(h, localProbe, hub, nil) },
		})
		de.svc, de.coll = svc, d.Metrics
		if before != nil {
			before(d)
		}
	})
	de.env = e
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		de.coll.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return de
}

// hostRows returns every stored sample of a host, one per tick.
func (e *env) hostRows(id string) []metrics.HostPoint {
	e.t.Helper()
	rows, err := e.st.HostHistory(context.Background(), id, 0, time.Now().Unix()+3600, 1)
	if err != nil {
		e.t.Fatal(err)
	}
	return metrics.HostPoints(rows)
}

// series returns a host's container series with their samples.
func (e *env) series(id string) map[string][]metrics.ContainerPoint {
	e.t.Helper()
	list, err := e.st.LatestContainers(context.Background(), id, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string][]metrics.ContainerPoint{}
	for _, s := range list {
		out[s.Name] = metrics.ContainerPoints(s.Samples)
	}
	return out
}

func approx(got *float64, want, tol float64) bool {
	return got != nil && math.Abs(*got-want) <= tol
}

func fmtP(p *float64) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprintf("%g", *p)
}

const gpuCompose = "services:\n  train:\n    image: nvidia/cuda:12.4.0-base-ubuntu22.04\n" +
	"    deploy:\n      resources:\n        reservations:\n          devices:\n" +
	"            - driver: nvidia\n              count: 1\n              capabilities: [gpu]\n"

// TestDashboardsEndToEnd: metrics from the local host and from agent hosts
// (one with the host's /proc, one without, one too old for host metrics)
// through the real collector; summary, history, container rows, live
// view, retention, access; GPU detection, a GPU request through create
// and recreate, stack GPU warnings; branding.
func TestDashboardsEndToEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Local host: the host's /proc with two NVIDIA GPUs.
	localDir := procTree(t, "proc-host", "proc-nvidia")
	local := newStepper(t, localDir, "")
	old := time.Now().Add(-48 * time.Hour).Unix()
	de := newDashEnv(t, dashTick, local, func(d *server.Deps) {
		// A day-old sample: the collector's first sweep removes it.
		cpu := 1.0
		if _, err := d.Store.WriteTick(ctx, []store.MetricHostRow{{HostID: hosts.LocalID, TS: old, CPU: &cpu}}, nil, 10); err != nil {
			t.Fatal(err)
		}
	})
	de.localProc = local
	e := de.env
	webL := hexID("d1")
	e.local.addContainers(webContainer(webL, "web"))
	e.local.Lock()
	e.local.Runtimes = []string{"runc", "nvidia"}
	e.local.Unlock()

	// Agent A: host /proc mounted, NVIDIA runtime and GPUs.
	selfA5, webA5 := hexID("e1"), hexID("e2")
	engA := startXEngine(t, "gpu-box", "ENGINE-M5A", selfContainer(selfA5), webContainer(webA5, "web"))
	engA.Lock()
	engA.Runtimes = []string{"runc", "nvidia"}
	engA.Unlock()
	engA.mu.Lock()
	engA.realNames = true
	engA.mu.Unlock()
	probeA := newStepper(t, procTree(t, "proc-host", "proc-nvidia"), "")
	idA, tokenA := e.addHost("gpu-box")
	e.startAgent("gpu-box", tokenA, engA, selfA5, "", func(a *agent.Agent) { a.HostProbe = probeA })

	// Agent B: no /host/proc mount (the container's own /proc), no GPUs.
	selfB5 := hexID("e3")
	engB := startXEngine(t, "plain", "ENGINE-M5B", selfContainer(selfB5), webContainer(hexID("e4"), "db"))
	ownB := procTree(t, "proc-container")
	probeB := newStepper(t, filepath.Join(ownB, "no-host-proc"), ownB)
	idB, tokenB := e.addHost("plain")
	e.startAgent("plain", tokenB, engB, selfB5, "", func(a *agent.Agent) { a.HostProbe = probeB })

	// Agent C: an agent from before host metrics (0.4).
	selfC5 := hexID("e5")
	engC := startXEngine(t, "old", "ENGINE-M5C", selfContainer(selfC5), webContainer(hexID("e6"), "cache"))
	idC, tokenC := e.addHost("old")
	e.startAgent("old", tokenC, engC, selfC5, "", func(a *agent.Agent) { a.NoHostProbe = true })

	for _, id := range []string{idA, idB, idC} {
		e.waitOnline(id)
	}

	// Two rows per host need three ticks (the first read is a baseline).
	for _, id := range []string{hosts.LocalID, idA, idB} {
		eventually(t, 8*dashTick*time.Second, "two host samples of "+id, func() bool { return len(e.hostRows(id)) >= 2 })
	}

	t.Run("retention: the day-old sample was swept at start", func(t *testing.T) {
		for _, p := range e.hostRows(hosts.LocalID) {
			if p.T <= old+60 {
				t.Fatalf("old sample still stored: %+v", p)
			}
		}
	})

	t.Run("host samples: CPU, memory, network from the probes", func(t *testing.T) {
		for _, id := range []string{hosts.LocalID, idA} {
			for _, p := range e.hostRows(id) {
				if !approx(p.CPU, 80, 0.01) || p.MemTotal == nil || *p.MemTotal != procHostMemTotal ||
					p.MemUsed == nil || *p.MemUsed != procHostMemUsed || p.Load1 == nil || p.Running == nil {
					t.Fatalf("%s: sample %+v (cpu %s)", id, p, fmtP(p.CPU))
				}
				// 10 000 bytes per read, one read per tick of 2 s (live
				// views read too): a rate, not a counter.
				if p.NetRx == nil || *p.NetRx < 1000 || *p.NetRx > 50_000 || p.NetTx == nil || *p.NetTx > *p.NetRx {
					t.Fatalf("%s: network rx %s tx %s", id, fmtP(p.NetRx), fmtP(p.NetTx))
				}
			}
		}
		// Without /host/proc: CPU and memory from the container's /proc, no
		// network.
		for _, p := range e.hostRows(idB) {
			if !approx(p.CPU, 80, 0.01) || p.MemTotal == nil || p.NetRx != nil || p.NetTx != nil {
				t.Fatalf("no /proc mount: sample %+v", p)
			}
		}
		// The old agent: no host samples at all.
		if rows := e.hostRows(idC); len(rows) != 0 {
			t.Fatalf("old agent has host samples: %+v", rows)
		}
	})

	t.Run("host metrics API: points, source and notes", func(t *testing.T) {
		get := func(id string) metrics.HostMetrics {
			var m metrics.HostMetrics
			if code := e.admin.json("GET", "/api/hosts/"+id+"/metrics?range=1h", nil, &m); code != 200 {
				t.Fatalf("metrics of %s: %d", id, code)
			}
			return m
		}
		m := get(hosts.LocalID)
		if m.Host.Range != "1h" || len(m.Host.Points) == 0 || m.Source != hostprobe.SourceHost || len(m.Notes) != 0 {
			t.Fatalf("local: %+v", m)
		}
		if m := get(idA); len(m.Host.Points) == 0 || m.Source != hostprobe.SourceHost {
			t.Fatalf("agent A: %+v", m)
		}
		m = get(idB)
		if len(m.Host.Points) == 0 || m.Source != hostprobe.SourceContainer || !slices.Contains(m.Notes, hostprobe.NoteNoHostProc) {
			t.Fatalf("no /proc mount: %+v", m)
		}
		if !strings.Contains(hostprobe.NoteNoHostProc, hostprobe.ComposeLine) {
			t.Fatalf("the note does not name the compose line: %q", hostprobe.NoteNoHostProc)
		}
		m = get(idC)
		if len(m.Host.Points) != 0 || !slices.ContainsFunc(m.Notes, func(n string) bool { return strings.Contains(n, "update the agent") }) {
			t.Fatalf("old agent: %+v", m)
		}
		for _, bad := range []string{"2h", "1d", "-1h", "1H", "3600"} {
			if code := e.admin.json("GET", "/api/hosts/local/metrics?range="+bad, nil, nil); code != http.StatusBadRequest {
				t.Fatalf("range %q: %d", bad, code)
			}
		}
	})

	t.Run("container rows and history by name, also from the old agent", func(t *testing.T) {
		for _, h := range []struct{ id, name string }{{hosts.LocalID, "web"}, {idA, "web"}, {idB, "db"}, {idC, "cache"}} {
			eventually(t, 6*dashTick*time.Second, "container samples of "+h.name+" on "+h.id, func() bool {
				return len(e.series(h.id)[h.name]) >= 1
			})
			for _, p := range e.series(h.id)[h.name] {
				// enginetest's generated counters: 1 ms of CPU per 100 ms of
				// the host's, 2 CPUs → 2 %.
				if !approx(p.CPU, 2, 0.01) || p.MemUsed == nil || p.MemLimit == nil || p.NetRx == nil || p.BlkRead == nil {
					t.Fatalf("%s on %s: %+v (cpu %s)", h.name, h.id, p, fmtP(p.CPU))
				}
			}
		}
		var rows []metrics.ContainerRow
		if code := e.admin.json("GET", "/api/hosts/local/metrics/containers", nil, &rows); code != 200 {
			t.Fatalf("container rows: %d", code)
		}
		i := slices.IndexFunc(rows, func(r metrics.ContainerRow) bool { return r.Name == "web" })
		if i < 0 || rows[i].ContainerID != webL || rows[i].Latest == nil || len(rows[i].CPU) == 0 {
			t.Fatalf("rows %+v", rows)
		}
		var hist metrics.History[metrics.ContainerPoint]
		if code := e.admin.json("GET", "/api/hosts/"+idA+"/metrics/containers/web?range=6h", nil, &hist); code != 200 ||
			hist.Range != "6h" || len(hist.Points) == 0 {
			t.Fatalf("history: %d %+v", code, hist)
		}
		if code := e.admin.json("GET", "/api/hosts/"+idA+"/metrics/containers/nobody-here", nil, &hist); code != 200 || len(hist.Points) != 0 {
			t.Fatalf("unknown name: %d %+v", code, hist)
		}
		if code := e.admin.json("GET", "/api/hosts/"+idA+"/metrics/containers/-bad", nil, nil); code != http.StatusNotFound {
			t.Fatalf("invalid name: %d", code)
		}
	})

	carolID := e.createUser("carol")
	grant(t, e, carolID, idA)
	carol := e.signIn("carol", testPassword)

	t.Run("summary follows host access; GPU counts", func(t *testing.T) {
		var sum metrics.Summary
		if code := e.admin.json("GET", "/api/metrics/summary", nil, &sum); code != 200 || !sum.Enabled || sum.RetentionHours != 24 {
			t.Fatalf("summary: %d %+v", code, sum)
		}
		byID := map[string]metrics.HostSummary{}
		for _, h := range sum.Hosts {
			byID[h.HostID] = h
		}
		for _, id := range []string{hosts.LocalID, idA, idB, idC} {
			if _, ok := byID[id]; !ok {
				t.Fatalf("summary misses %s: %+v", id, sum.Hosts)
			}
		}
		if l := byID[hosts.LocalID]; l.Latest == nil || len(l.CPU) == 0 || len(l.Mem) == 0 || l.Running != 1 || l.GPUs != 2 {
			t.Fatalf("local card %+v", l)
		}
		if a := byID[idA]; a.GPUs != 2 || a.Running != 2 || a.Latest == nil {
			t.Fatalf("agent A card %+v", a)
		}
		if b := byID[idB]; b.GPUs != 0 || !slices.Contains(b.Notes, hostprobe.NoteNoHostProc) {
			t.Fatalf("agent B card %+v", b)
		}
		var mine metrics.Summary
		if code := carol.json("GET", "/api/metrics/summary", nil, &mine); code != 200 || len(mine.Hosts) != 1 || mine.Hosts[0].HostID != idA {
			t.Fatalf("carol's summary: %d %+v", code, mine.Hosts)
		}
		for _, p := range []string{"/api/hosts/local/metrics", "/api/hosts/" + idB + "/metrics/containers", "/api/hosts/" + idB + "/gpus"} {
			if code := carol.json("GET", p, nil, nil); code != http.StatusNotFound {
				t.Fatalf("carol GET %s: %d, want 404", p, code)
			}
		}
		if _, code, err := carol.ws(ctx, "/api/hosts/local/metrics/live"); err == nil || code != http.StatusNotFound {
			t.Fatalf("carol's live view of the local host: %d %v", code, err)
		}
	})

	t.Run("live view of an agent host follows its counters", func(t *testing.T) {
		conn, code, err := carol.ws(ctx, "/api/hosts/"+idA+"/metrics/live")
		if err != nil {
			t.Fatalf("live: %d %v", code, err)
		}
		defer conn.CloseNow()
		var f metrics.HostLive
		read := func(what string, match func() bool) {
			t.Helper()
			readUntil(t, ctx, conn, what, func(_ websocket.MessageType, b []byte) bool {
				f = metrics.HostLive{}
				if err := json.Unmarshal(b, &f); err != nil {
					t.Fatalf("frame %s: %v", b, err)
				}
				if f.Type != metrics.FrameSample {
					t.Fatalf("frame %s", b)
				}
				return match()
			})
		}
		read("a sample with rates", func() bool { return f.CPU != nil && f.NetRx != nil })
		if f.Source != hostprobe.SourceHost || !approx(f.CPU, 80, 0.01) || f.MemTotal == nil || *f.MemTotal != procHostMemTotal || *f.NetRx > 100_000 {
			t.Fatalf("first frame %+v (rx %s)", f, fmtP(f.NetRx))
		}
		probeA.setNetStep(50_000_000)
		read("the new network rate", func() bool { return f.NetRx != nil && *f.NetRx > 5_000_000 })
		probeA.setNetStep(10_000)
	})

	t.Run("GPU: detection, a request through create and recreate, stack warnings", func(t *testing.T) {
		var g server.GPUInfo
		for _, id := range []string{hosts.LocalID, idA} {
			if code := e.admin.json("GET", "/api/hosts/"+id+"/gpus?refresh=1", nil, &g); code != 200 || !g.Available || !g.Runtime ||
				g.Source != hostprobe.SourceHost || len(g.Devices) != 2 || g.Devices[0].UUID != gpuT4 || g.Devices[1].UUID != gpu3090 ||
				g.Devices[0].Index != 0 || g.Devices[1].Model != "NVIDIA GeForce RTX 3090" {
				t.Fatalf("GPUs of %s: %d %+v", id, code, g)
			}
		}
		g = server.GPUInfo{}
		if code := e.admin.json("GET", "/api/hosts/"+idB+"/gpus", nil, &g); code != 200 || g.Available || len(g.Devices) != 0 || g.Reason == "" {
			t.Fatalf("GPUs of B: %d %+v", code, g)
		}

		A := "/api/hosts/" + idA
		spec := map[string]any{"image": "nginx:latest", "name": "cuda",
			"gpu": map[string]any{"mode": "devices", "deviceIds": []string{gpu3090}, "capabilities": []string{"gpu", "compute"}}}
		var made struct{ ID string }
		if code := carol.json("POST", A+"/containers", map[string]any{"spec": spec, "pull": "never", "start": false}, &made); code != http.StatusCreated {
			t.Fatalf("create: %d", code)
		}
		want := []container.DeviceRequest{{Driver: "nvidia", DeviceIDs: []string{gpu3090}, Capabilities: [][]string{{"gpu", "compute"}}}}
		hostConfig := func(name string) (string, container.HostConfig) {
			t.Helper()
			c, ok := engA.container(name)
			if !ok {
				t.Fatalf("no container %s on engine A", name)
			}
			var hc container.HostConfig
			if err := json.Unmarshal(c.HostConfig, &hc); err != nil {
				t.Fatalf("host config %s: %v", c.HostConfig, err)
			}
			return c.ID, hc
		}
		id1, hc := hostConfig("cuda")
		if id1 != made.ID || !reflect.DeepEqual(hc.DeviceRequests, want) {
			t.Fatalf("engine got %+v", hc.DeviceRequests)
		}

		var got docker.ContainerSpec
		if code := carol.json("GET", A+"/containers/cuda/spec", nil, &got); code != 200 || got.GPU == nil ||
			got.GPU.Mode != "devices" || !slices.Equal(got.GPU.DeviceIDs, []string{gpu3090}) || !slices.Equal(got.GPU.Capabilities, []string{"gpu", "compute"}) {
			t.Fatalf("spec: %d %+v", code, got.GPU)
		}
		got.Resources.MemoryBytes = 256 << 20
		var re struct{ ID string }
		if code := carol.json("POST", A+"/containers/cuda/recreate", map[string]any{"spec": got, "pull": "never"}, &re); code != 200 || re.ID == "" || re.ID == id1 {
			t.Fatalf("recreate: %d %+v", code, re)
		}
		id2, hc := hostConfig("cuda")
		if id2 != re.ID || !reflect.DeepEqual(hc.DeviceRequests, want) || hc.Memory != 256<<20 {
			t.Fatalf("after recreate: %s %+v memory %d", id2, hc.DeviceRequests, hc.Memory)
		}
		if _, ok := engA.container(id1); ok {
			t.Fatal("the old container is still there")
		}

		warns := func(id string) []compose.Issue {
			var res compose.Result
			if code := e.admin.json("POST", "/api/hosts/"+id+"/stacks/validate", map[string]string{"name": "train", "compose": gpuCompose}, &res); code != 200 {
				t.Fatalf("validate on %s: %d", id, code)
			}
			return res.Warnings
		}
		isGPU := func(i compose.Issue) bool { return i.Code == compose.CodeGPUUnavailable }
		if w := warns(idB); !slices.ContainsFunc(w, isGPU) {
			t.Fatalf("no gpu-unavailable warning on B: %+v", w)
		}
		if w := warns(idA); slices.ContainsFunc(w, isGPU) {
			t.Fatalf("gpu-unavailable on a GPU host: %+v", w)
		}
	})

	t.Run("branding", func(t *testing.T) {
		testBranding(t, e, carol)
	})

	t.Run("delete history: admin only", func(t *testing.T) {
		if code := carol.json("DELETE", "/api/metrics", nil, nil); code != http.StatusForbidden {
			t.Fatalf("carol: %d, want 403", code)
		}
		// Off first, so no tick refills the tables after the delete.
		if code := e.admin.json("PUT", "/api/settings/server", map[string]any{"metricsEnabled": false}, nil); code != 200 {
			t.Fatalf("history off: %d", code)
		}
		time.Sleep(dashTick * time.Second)
		if code := e.admin.json("DELETE", "/api/metrics", nil, nil); code != http.StatusNoContent {
			t.Fatalf("admin: %d", code)
		}
		time.Sleep(2 * dashTick * time.Second)
		for _, id := range []string{hosts.LocalID, idA, idB, idC} {
			if rows := e.hostRows(id); len(rows) != 0 {
				t.Fatalf("%s: rows after delete with history off: %+v", id, rows)
			}
			if s := e.series(id); len(s) != 0 {
				t.Fatalf("%s: series after delete: %v", id, s)
			}
		}
	})
}

// testBranding: public GET/HEAD of text, logo and favicon; PUT/DELETE for
// admins only; SVG refused; JPEG stored as PNG; the image headers.
func testBranding(t *testing.T, e *env, user *browser) {
	anon := func(method, path string, body []byte, ctype string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, b
	}
	text := func() map[string]any {
		t.Helper()
		res, b := anon("GET", "/api/branding", nil, "")
		var out map[string]any
		if res.StatusCode != 200 || json.Unmarshal(b, &out) != nil {
			t.Fatalf("GET /api/branding: %d %s", res.StatusCode, b)
		}
		return out
	}
	if got := text(); got["appName"] != "BoxShip" || got["logo"] != nil || got["favicon"] != nil {
		t.Fatalf("defaults %v", got)
	}
	newText := map[string]string{"appName": "Acme Ops", "loginBanner": "Authorised use only.\nCall 555-0100.", "accentColor": "#AA3300"}
	if code := user.json("PUT", "/api/branding", newText, nil); code != http.StatusForbidden {
		t.Fatalf("user PUT text: %d, want 403", code)
	}
	if res, _ := anon("PUT", "/api/branding", []byte(`{"appName":"x"}`), "application/json"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous PUT text: %d, want 401", res.StatusCode)
	}
	if code := e.admin.json("PUT", "/api/branding", newText, nil); code != 200 {
		t.Fatalf("admin PUT text: %d", code)
	}
	if code := e.admin.json("PUT", "/api/branding", map[string]string{"appName": "Acme‮Ops"}, nil); code != http.StatusBadRequest {
		t.Fatalf("bidi override in the name: %d, want 400", code)
	}
	if got := text(); got["appName"] != "Acme Ops" || got["loginBanner"] != newText["loginBanner"] || got["accentColor"] != "#aa3300" {
		t.Fatalf("after PUT %v", got)
	}

	img := func(w, h int, jpg bool) []byte {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range w * h {
			m.Set(i%w, i/w, color.NRGBA{R: uint8(i), G: 90, B: 200, A: 255})
		}
		var buf bytes.Buffer
		if jpg {
			_ = jpeg.Encode(&buf, m, nil)
		} else {
			_ = png.Encode(&buf, m)
		}
		return buf.Bytes()
	}
	upload := func(b *browser, kind string, body []byte, ctype string) int {
		t.Helper()
		code, raw := b.body("PUT", "/api/branding/"+kind, bytes.NewReader(body), "Content-Type", ctype)
		if code/100 != 2 {
			t.Logf("PUT %s → %d %s", kind, code, raw)
		}
		return code
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(2)</script></svg>`)
	if code := upload(e.admin, branding.KindLogo, svg, "image/svg+xml"); code != http.StatusUnsupportedMediaType {
		t.Fatalf("SVG upload: %d, want 415", code)
	}
	if code := upload(e.admin, branding.KindLogo, svg, "image/png"); code != http.StatusUnsupportedMediaType {
		t.Fatalf("SVG declared as PNG: %d, want 415", code)
	}
	if code := upload(user, branding.KindLogo, img(64, 32, false), "image/png"); code != http.StatusForbidden {
		t.Fatalf("user upload: %d, want 403", code)
	}
	if res, _ := anon("PUT", "/api/branding/logo", img(64, 32, false), "image/png"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous upload: %d, want 401", res.StatusCode)
	}
	if code := upload(e.admin, branding.KindLogo, img(64, 32, false), "image/png"); code != 200 {
		t.Fatalf("logo upload: %d", code)
	}
	if code := upload(e.admin, branding.KindFavicon, img(32, 32, true), "image/jpeg"); code != 200 {
		t.Fatalf("JPEG favicon upload: %d", code)
	}

	got := text()
	logo, _ := got["logo"].(map[string]any)
	if logo == nil || logo["width"] != 64.0 || logo["height"] != 32.0 || !strings.HasPrefix(fmt.Sprint(logo["url"]), "/api/branding/logo?v=") {
		t.Fatalf("logo entry %v", got["logo"])
	}
	for _, kind := range branding.Kinds {
		res, body := anon("GET", "/api/branding/"+kind, nil, "")
		h := res.Header
		if res.StatusCode != 200 || h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
			h.Get("Content-Disposition") != `inline; filename="`+kind+`.png"` || h.Get("Cache-Control") != "no-cache" || h.Get("ETag") == "" {
			t.Fatalf("GET %s: %d %v", kind, res.StatusCode, h)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(body))
		if err != nil || format != "png" {
			t.Fatalf("%s is not a PNG: %s %v", kind, format, err)
		}
		if kind == branding.KindFavicon && (cfg.Width != 32 || cfg.Height != 32) {
			t.Fatalf("favicon %dx%d", cfg.Width, cfg.Height)
		}
		head, hb := anon("HEAD", "/api/branding/"+kind, nil, "")
		if head.StatusCode != 200 || len(hb) != 0 || head.Header.Get("Content-Type") != "image/png" || head.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("HEAD %s: %d %v (%d bytes)", kind, head.StatusCode, head.Header, len(hb))
		}
	}
	if res, _ := anon("GET", fmt.Sprint(logo["url"]), nil, ""); res.StatusCode != 200 ||
		res.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("versioned logo: %d %v", res.StatusCode, res.Header)
	}
	if res, _ := anon("HEAD", "/api/branding", nil, ""); res.StatusCode != 200 {
		t.Fatalf("HEAD /api/branding: %d", res.StatusCode)
	}

	if code := user.json("DELETE", "/api/branding/logo", nil, nil); code != http.StatusForbidden {
		t.Fatalf("user DELETE: %d, want 403", code)
	}
	if res, _ := anon("DELETE", "/api/branding/logo", nil, ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous DELETE: %d, want 401", res.StatusCode)
	}
	for _, kind := range branding.Kinds {
		if code := e.admin.json("DELETE", "/api/branding/"+kind, nil, nil); code != http.StatusNoContent {
			t.Fatalf("admin DELETE %s: %d", kind, code)
		}
		if res, _ := anon("GET", "/api/branding/"+kind, nil, ""); res.StatusCode != http.StatusNotFound {
			t.Fatalf("%s after DELETE: %d", kind, res.StatusCode)
		}
	}
	if got := text(); got["logo"] != nil || got["favicon"] != nil {
		t.Fatalf("after DELETE %v", got)
	}
}

// TestDashboardsLiveEndsWithSession: signing out closes the live view at
// the next session re-check (30 s, internal/server.wsSessionRecheck), so
// this test is slow and skipped under -short.
func TestDashboardsLiveEndsWithSession(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 30 s session re-check")
	}
	t.Parallel()
	ctx := context.Background()
	de := newDashEnv(t, dashTick, newStepper(t, procTree(t, "proc-host"), ""), nil)
	b := de.signIn("admin", testPassword)
	conn, code, err := b.ws(ctx, "/api/hosts/local/metrics/live")
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer conn.CloseNow()
	readUntil(t, ctx, conn, "a frame", func(websocket.MessageType, []byte) bool { return true })
	if code := b.json("POST", "/api/auth/logout", nil, nil); code/100 != 2 {
		t.Fatalf("sign out: %d", code)
	}
	st, last, err := closeStatus(ctx, conn, 45*time.Second)
	if err != nil || st != websocket.StatusPolicyViolation {
		t.Fatalf("after sign-out: status %v, err %v, last frame %s", st, err, last)
	}
}

// dashName is the n-th container name of a flood set; every seventh is
// not a valid container name (the collector skips those).
func dashName(set string, n int) string {
	switch n % 7 {
	case 3:
		return set + " bad name " + fmt.Sprint(n)
	case 5:
		return "../" + set + strings.Repeat("x", 300) + fmt.Sprint(n)
	}
	return fmt.Sprintf("%s-%04d", set, n)
}

// floodSize is far over the per-host cap (5 here) yet light enough for -race
// on slow CI runners.
const floodSize = 2000

// floodSet is floodSize running containers named from set, IDs from base.
func floodSet(set string, base int) []enginetest.Container {
	out := make([]enginetest.Container, 0, floodSize)
	for i := range floodSize {
		out = append(out, enginetest.Container{ID: fmt.Sprintf("%064x", base+i), Name: dashName(set, i),
			Image: "busybox", State: "running", Labels: map[string]string{}})
	}
	return out
}

// TestDashboardsHostileAgent: an agent that floods the collector with
// containers (2000, odd names, new ones every few ticks), absurd stats and
// host-probe answers (1 MiB, out of range, counters going backwards, a new
// boot ID on every read, huge jumps). The stored rows stay within the
// caps and bounds, and the honest hosts keep their samples.
func TestDashboardsHostileAgent(t *testing.T) {
	// Not parallel: listing thousands of containers through the tunnel every
	// tick competes for CPU with the other e2e tests on slow CI runners.
	de := newDashEnv(t, floodTick, newStepper(t, procTree(t, "proc-host"), ""), nil)
	e := de.env
	e.local.addContainers(webContainer(hexID("f1"), "web"))
	const limit = 5
	if code := e.admin.json("PUT", "/api/settings/server", map[string]any{"metricsMaxContainersPerHost": limit}, nil); code != 200 {
		t.Fatalf("cap: %d", code)
	}

	goodEng := startXEngine(t, "good", "ENGINE-M5G", webContainer(hexID("f2"), "web"))
	goodID, goodToken := e.addHost("good")
	e.startAgent("good", goodToken, goodEng, "", "", func(a *agent.Agent) {
		a.HostProbe = newStepper(t, procTree(t, "proc-host"), "")
	})
	e.waitOnline(goodID)

	evilEng := startXEngine(t, "evil", "ENGINE-M5E", floodSet("a", 1_000_000)...)
	// The first container sampled reports absurd counters: CPU time far
	// beyond the host's, 100 000 CPUs, and a huge network jump.
	evilEng.Lock()
	evilEng.StatsOnce = map[string][]enginetest.StatsCounters{dashName("a", 0): {
		{CPUTotal: 0, SystemTotal: 1e9, OnlineCPUs: 100_000, MemUsage: 1 << 20, MemLimit: 1 << 62},
		{CPUTotal: 1 << 62, SystemTotal: 2e9, OnlineCPUs: 100_000, MemUsage: 1 << 61, MemLimit: 1 << 62, NetRx: 1 << 62, BlockRead: 1 << 62},
	}}
	evilEng.Unlock()
	evilID, evilToken := e.addHost("evil")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	ra, err := dialRaw(t, e, key, evilToken, evilEng.Sock)
	if err != nil {
		t.Fatal(err)
	}
	e.waitOnline(evilID)

	// The probe answers, by read: 1 MiB; a valid read with a new boot ID;
	// memory beyond the bounds; the same boot as the read before last with
	// counters lower than it; 100 interfaces. No two reads make a rate.
	var mu sync.Mutex
	calls, huge := 0, false
	valid := func(boot string, cpu uint64, rx uint64) []byte {
		c := hostprobe.Counters{Time: time.Now().UTC(), Source: hostprobe.SourceHost, BootID: boot, CPUs: 4,
			CPU:      hostprobe.CPUTimes{User: cpu, System: cpu / 2, Idle: cpu},
			MemTotal: 8 << 30, MemAvail: 4 << 30, Net: []hostprobe.NetIf{{Name: "eth0", Rx: rx, Tx: rx}}, Notes: []string{}}
		b, _ := json.Marshal(c)
		return b
	}
	api := func(path string) (int, []byte) {
		if path == hostprobe.AgentPath+"/facts" {
			return 200, []byte(`{"procMounted":true,"gpus":[]}`)
		}
		if path != hostprobe.AgentPath+"/counters" {
			return 404, []byte(`{"error":"not found"}`)
		}
		mu.Lock()
		defer mu.Unlock()
		calls++
		n := uint64(calls)
		if huge {
			// Same boot, counters that jump by 2^50 (CPU) and 2^56 bytes
			// (network) per read.
			return 200, valid("b0070", n<<50, n<<56)
		}
		switch calls % 5 {
		case 0:
			return 200, bytes.Repeat([]byte(" "), 1<<20)
		case 1:
			return 200, valid(fmt.Sprintf("b%07x", calls), 1000*n, 1000*n)
		case 2:
			b := valid("b0070", 1000*n, 0)
			return 200, bytes.Replace(b, []byte(`"memTotal":8589934592`), []byte(`"memTotal":1152921504606846976`), 1)
		case 3:
			return 200, valid(fmt.Sprintf("b%07x", calls-2), 10, 10)
		default:
			var many []hostprobe.NetIf
			for i := range 100 {
				many = append(many, hostprobe.NetIf{Name: fmt.Sprintf("eth%d", i)})
			}
			c := hostprobe.Counters{Source: hostprobe.SourceHost, CPUs: 4, Net: many, Notes: []string{}}
			b, _ := json.Marshal(c)
			return 200, b
		}
	}
	ra.agentAPI.Store(&api)

	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	checkCaps := func(t *testing.T) {
		t.Helper()
		series := e.series(evilID)
		if len(series) > 2*limit {
			t.Fatalf("%d series, cap %d", len(series), 2*limit)
		}
		perTS := map[int64]int{}
		for name, pts := range series {
			if strings.ContainsAny(name, " /") || len(name) > 255 {
				t.Fatalf("invalid name stored: %q", name)
			}
			for _, p := range pts {
				perTS[p.T]++
				if p.CPU != nil && (*p.CPU < 0 || *p.CPU > 1024*100) {
					t.Fatalf("%s: cpu %g", name, *p.CPU)
				}
				for _, v := range []*float64{p.NetRx, p.NetTx, p.BlkRead, p.BlkWrite} {
					if v != nil && (*v < 0 || *v > 1e12) {
						t.Fatalf("%s: rate %g", name, *v)
					}
				}
				for _, v := range []*int64{p.MemUsed, p.MemLimit} {
					if v != nil && (*v < 0 || *v > hostprobe.MaxMemBytes) {
						t.Fatalf("%s: memory %d", name, *v)
					}
				}
			}
		}
		for ts, n := range perTS {
			if n > limit {
				t.Fatalf("%d samples at %d, cap %d", n, ts, limit)
			}
		}
	}

	t.Run("2000 containers: at most the cap per tick, absurd stats clamped", func(t *testing.T) {
		eventually(t, 10*floodTick*time.Second, "samples of the first flood set", func() bool {
			return len(e.series(evilID)[dashName("a", 0)]) >= 1
		})
		checkCaps(t)
		p := e.series(evilID)[dashName("a", 0)][0]
		if !approx(p.CPU, 1024*100, 0) || p.NetRx == nil || *p.NetRx != 1e12 || p.MemUsed == nil || *p.MemUsed != hostprobe.MaxMemBytes {
			t.Fatalf("absurd stats stored as %+v (cpu %s rx %s)", p, fmtP(p.CPU), fmtP(p.NetRx))
		}
	})

	t.Run("new names every few ticks: at most twice the cap of series", func(t *testing.T) {
		evilEng.mu.Lock()
		evilEng.setLocked(func([]enginetest.Container) []enginetest.Container { return floodSet("b", 2_000_000) })
		evilEng.mu.Unlock()
		eventually(t, 10*floodTick*time.Second, "samples of the second flood set", func() bool {
			return len(e.series(evilID)[dashName("b", 0)]) >= 1
		})
		evilEng.mu.Lock()
		evilEng.setLocked(func([]enginetest.Container) []enginetest.Container { return floodSet("c", 3_000_000) })
		evilEng.mu.Unlock()
		eventually(t, 10*floodTick*time.Second, "the series limit to be reached", func() bool {
			return strings.Contains(e.logs.String(), "container series limit reached")
		})
		checkCaps(t)
		for name := range e.series(evilID) {
			if strings.HasPrefix(name, "c-") {
				t.Fatalf("a series beyond the cap was stored: %s", name)
			}
		}
	})

	t.Run("hostile probe answers store no host sample", func(t *testing.T) {
		eventually(t, 10*floodTick*time.Second, "every hostile answer kind", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return calls >= 6
		})
		if rows := e.hostRows(evilID); len(rows) != 0 {
			t.Fatalf("host samples from hostile answers: %+v", rows)
		}
		_, notes := de.coll.HostStatus(evilID)
		for _, n := range notes {
			if len(n) > hostprobe.MaxNoteBytes {
				t.Fatalf("note too long: %q", n)
			}
		}
	})

	t.Run("huge counter jumps are clamped", func(t *testing.T) {
		mu.Lock()
		huge = true
		mu.Unlock()
		eventually(t, 8*floodTick*time.Second, "host samples from the jumps", func() bool { return len(e.hostRows(evilID)) >= 1 })
		for _, p := range e.hostRows(evilID) {
			if p.CPU == nil || *p.CPU < 0 || *p.CPU > 100 || p.NetRx == nil || *p.NetRx > 1e12 || p.NetTx == nil || *p.NetTx > 1e12 {
				t.Fatalf("jump stored as %+v (cpu %s rx %s)", p, fmtP(p.CPU), fmtP(p.NetRx))
			}
		}
	})

	t.Run("the honest hosts kept their samples", func(t *testing.T) {
		for _, id := range []string{hosts.LocalID, goodID} {
			eventually(t, 4*floodTick*time.Second, "samples of "+id, func() bool { return len(e.hostRows(id)) >= 3 })
			if len(e.series(id)["web"]) == 0 {
				t.Fatalf("%s: no container samples", id)
			}
		}
		var after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&after)
		// Generous: the floods are a few MB per tick; a leak of them per
		// tick would pass this within a minute only if it were small.
		if after.HeapAlloc > before.HeapAlloc+512<<20 {
			t.Fatalf("heap grew from %d to %d bytes", before.HeapAlloc, after.HeapAlloc)
		}
	})
}
