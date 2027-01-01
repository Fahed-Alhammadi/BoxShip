package metrics

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe/probetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

func TestMain(m *testing.M) {
	minLive = 20 * time.Millisecond
	os.Exit(m.Run())
}

// b1Clock is a settable clock.
type b1Clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *b1Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *b1Clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// b1Reg is a hosts.Registry over fixed hosts.
type b1Reg struct {
	mu    sync.Mutex
	hosts []hosts.Host
	apis  map[string]docker.API
}

func (r *b1Reg) List(context.Context) []hosts.Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hosts.Host(nil), r.hosts...)
}

func (r *b1Reg) Get(_ context.Context, id string) (hosts.Host, docker.API, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, h := range r.hosts {
		if h.ID == id {
			return h, r.apis[id], nil
		}
	}
	return hosts.Host{}, nil, hosts.ErrUnknownHost
}

func (r *b1Reg) add(h hosts.Host, api docker.API) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if h.Status == "" {
		h.Status = hosts.Online
	}
	if h.Kind == "" {
		h.Kind = hosts.KindAgent
	}
	r.hosts = append(r.hosts, h)
	if r.apis == nil {
		r.apis = map[string]docker.API{}
	}
	r.apis[h.ID] = api
}

// b1Env is a collector over a temp store, a fake clock and fake hosts.
type b1Env struct {
	t      *testing.T
	st     *store.Store
	clock  *b1Clock
	reg    *b1Reg
	probes map[string]hostprobe.Probe
	setMu  sync.Mutex
	set    settings.Server
	c      *Collector
	logs   *bytes.Buffer
	logMu  *sync.Mutex
}

type b1SyncWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w b1SyncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func b1NewEnv(t *testing.T) *b1Env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &b1Env{
		t: t, st: st, clock: &b1Clock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)},
		reg: &b1Reg{}, probes: map[string]hostprobe.Probe{}, set: settings.Defaults(),
		logs: &bytes.Buffer{}, logMu: &sync.Mutex{},
	}
	e.set.MetricsDiskMinutes = 0 // disk tests turn it on
	e.c = New(Config{
		Store: st, Hosts: e.reg, Now: e.clock.Now,
		Logger: slog.New(slog.NewTextHandler(b1SyncWriter{e.logMu, e.logs}, nil)),
		Settings: func() settings.Server {
			e.setMu.Lock()
			defer e.setMu.Unlock()
			return e.set
		},
		Probe: func(h hosts.Host) hostprobe.Probe {
			e.setMu.Lock()
			defer e.setMu.Unlock()
			if p, ok := e.probes[h.ID]; ok {
				return p
			}
			return hostprobe.Unsupported("no probe")
		},
	})
	t.Cleanup(func() {
		e.c.stopBase()
		e.c.live.closeAll()
		e.c.wg.Wait()
	})
	return e
}

func (e *b1Env) settings(fn func(*settings.Server)) {
	e.setMu.Lock()
	fn(&e.set)
	e.setMu.Unlock()
}

// addHost registers an agent host (row in the store) with a probe and a
// fake engine.
func (e *b1Env) addHost(id string, p hostprobe.Probe, api docker.API) {
	e.t.Helper()
	if id != hosts.LocalID {
		if _, err := e.st.CreateHost(context.Background(), id, "h-"+id); err != nil {
			e.t.Fatal(err)
		}
	}
	kind := hosts.KindAgent
	if id == hosts.LocalID {
		kind = hosts.KindLocal
	}
	e.reg.add(hosts.Host{ID: id, Kind: kind}, api)
	e.setMu.Lock()
	e.probes[id] = p
	e.setMu.Unlock()
}

func (e *b1Env) tick() {
	e.c.tick(context.Background())
	e.c.wg.Wait() // disk helpers
}

func (e *b1Env) hostRows(id string) []store.MetricHostRow {
	e.t.Helper()
	rows, err := e.st.HostHistory(context.Background(), id, 0, math.MaxInt32*4, 1)
	if err != nil {
		e.t.Fatal(err)
	}
	return rows
}

func (e *b1Env) ctrRows(id, name string) []store.MetricContainerRow {
	e.t.Helper()
	rows, err := e.st.ContainerHistory(context.Background(), id, name, 0, math.MaxInt32*4, 1)
	if err != nil {
		e.t.Fatal(err)
	}
	return rows
}

// b1Rising is a probe whose CPU and network counters grow on every read.
type b1Rising struct {
	mu sync.Mutex
	n  uint64
}

func (p *b1Rising) Counters(context.Context) (hostprobe.Counters, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	return b1Counters(1000+300*p.n, 500+100*p.n, 8000+500*p.n, 1000*p.n, 100*p.n), nil
}

func (p *b1Rising) Facts(context.Context) (hostprobe.Facts, error) { return hostprobe.Facts{}, nil }

func b1Counters(user, system, idle uint64, rx, tx uint64) hostprobe.Counters {
	c := probetest.HostCounters()
	c.CPU = hostprobe.CPUTimes{User: user, System: system, Idle: idle, IOWait: 100}
	c.Net = []hostprobe.NetIf{{Name: "eth0", Rx: rx, Tx: tx}}
	return c
}

func b1Steps(cs ...hostprobe.Counters) []probetest.CountersStep {
	out := make([]probetest.CountersStep, len(cs))
	for i, c := range cs {
		out[i] = probetest.CountersStep{Counters: c}
	}
	return out
}

func b1Approx(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-6 {
		if got == nil {
			t.Fatalf("%s: nil, want %v", what, want)
		}
		t.Fatalf("%s: %v, want %v", what, *got, want)
	}
}

func TestTickBaselineThenWrites(t *testing.T) {
	e := b1NewEnv(t)
	probe := &probetest.FakeProbe{}
	probe.SetCounters(b1Steps(
		b1Counters(1000, 500, 8000, 1<<20, 1<<19),
		b1Counters(1300, 600, 8500, 1<<20+6000, 1<<19+1200),
	)...)
	api := &dockertest.FakeAPI{}
	web := api.AddContainer(dockertest.Container{Name: "web"})
	api.AddContainer(dockertest.Container{Name: "stopped", State: "exited"})
	api.StatsOnce = map[string][]docker.StatsCounters{"web": {
		{CPUTotal: 1e9, SystemTotal: 100e9, OnlineCPUs: 2, MemUsage: 100, MemLimit: 1000, NetRx: 0, NetTx: 0, BlockRead: 0, BlockWrite: 0},
		{CPUTotal: 2e9, SystemTotal: 110e9, OnlineCPUs: 2, MemUsage: 150, MemLimit: 1000, NetRx: 600, NetTx: 60, BlockRead: 6000, BlockWrite: 0},
	}}
	e.addHost(hosts.LocalID, probe, api)

	e.tick()
	if rows := e.hostRows(hosts.LocalID); len(rows) != 0 {
		t.Fatalf("baseline wrote %d rows", len(rows))
	}
	if rows := e.ctrRows(hosts.LocalID, "web"); len(rows) != 0 {
		t.Fatalf("baseline wrote container rows %d", len(rows))
	}
	e.clock.Add(60 * time.Second)
	e.tick()
	rows := e.hostRows(hosts.LocalID)
	if len(rows) != 1 {
		t.Fatalf("rows %d", len(rows))
	}
	r := rows[0]
	if r.TS != e.clock.Now().Unix() {
		t.Fatalf("ts %d want %d", r.TS, e.clock.Now().Unix())
	}
	b1Approx(t, "cpu", r.CPU, 400.0/900*100)
	b1Approx(t, "rx", r.NetRx, 100)
	b1Approx(t, "tx", r.NetTx, 20)
	if *r.MemUsed != 4<<30 || *r.MemTotal != 8<<30 || *r.SwapUsed != 0 || *r.Running != 1 || *r.Load1 != 0.5 {
		t.Fatalf("row %+v", r)
	}
	crows := e.ctrRows(hosts.LocalID, "web")
	if len(crows) != 1 {
		t.Fatalf("container rows %d", len(crows))
	}
	cr := crows[0]
	b1Approx(t, "container cpu", cr.CPU, 20)
	b1Approx(t, "container rx", cr.NetRx, 10)
	b1Approx(t, "container blk read", cr.BlkRead, 100)
	if *cr.MemUsed != 150 || *cr.MemLimit != 1000 || *cr.BlkWrite != 0 {
		t.Fatalf("container row %+v", cr)
	}
	latest, _ := e.st.LatestContainers(context.Background(), hosts.LocalID, 0)
	if len(latest) != 1 || latest[0].ContainerID != web {
		t.Fatalf("series %+v", latest)
	}
	if src, notes := e.c.HostStatus(hosts.LocalID); src != hostprobe.SourceHost || len(notes) != 0 {
		t.Fatalf("status %q %v", src, notes)
	}
}

func TestHostRatesTable(t *testing.T) {
	t0 := time.Unix(6000, 0)
	base := hostSample{at: t0, c: b1Counters(1000, 500, 8000, 1000, 1000)}
	at := func(d time.Duration, c hostprobe.Counters) hostSample { return hostSample{at: t0.Add(d), c: c} }
	ok := b1Counters(1300, 600, 8500, 7000, 2200)
	cases := []struct {
		name   string
		prev   *hostSample
		cur    hostSample
		ok     bool
		cpu    float64
		rx, tx float64 // -1 = nil
	}{
		{"normal", &base, at(60*time.Second, ok), true, 400.0 / 900 * 100, 100, 20},
		{"no previous", nil, at(60*time.Second, ok), false, 0, -1, -1},
		{"gap too small", &base, at(20*time.Second, ok), false, 0, -1, -1},
		{"gap too large", &base, at(181*time.Second, ok), false, 0, -1, -1},
		{"gap at 3 intervals", &base, at(180*time.Second, ok), true, 400.0 / 900 * 100, 6000.0 / 180, 1200.0 / 180},
		{"cpu reset", &base, at(60*time.Second, b1Counters(10, 10, 10, 7000, 2200)), false, 0, -1, -1},
		{"boot id changed", &base, at(60*time.Second, func() hostprobe.Counters { c := ok; c.BootID = "ffff"; return c }()), false, 0, -1, -1},
		{"no cpu time passed", &base, at(60*time.Second, b1Counters(1000, 500, 8000, 7000, 2200)), false, 0, -1, -1},
		{"net wrap skipped", &base, at(60*time.Second, b1Counters(1300, 600, 8500, 10, 2200)), true, 400.0 / 900 * 100, -1, -1},
		{"interface gone", &base, at(60*time.Second, func() hostprobe.Counters {
			c := ok
			c.Net = []hostprobe.NetIf{{Name: "wlan0", Rx: 5, Tx: 5}}
			return c
		}()), true, 400.0 / 900 * 100, -1, -1},
		{"net unavailable", &base, at(60*time.Second, func() hostprobe.Counters { c := ok; c.Net = nil; return c }()), true, 400.0 / 900 * 100, -1, -1},
	}
	for _, c := range cases {
		cpu, rx, tx, gotOK := hostRates(c.prev, c.cur, 60*time.Second)
		if gotOK != c.ok {
			t.Errorf("%s: ok %v", c.name, gotOK)
			continue
		}
		if !c.ok {
			if cpu != nil || rx != nil || tx != nil {
				t.Errorf("%s: values without a baseline", c.name)
			}
			continue
		}
		if cpu == nil || math.Abs(*cpu-c.cpu) > 1e-9 {
			t.Errorf("%s: cpu %v", c.name, cpu)
		}
		for _, v := range []struct {
			got  *float64
			want float64
		}{{rx, c.rx}, {tx, c.tx}} {
			if (v.want < 0) != (v.got == nil) || (v.got != nil && math.Abs(*v.got-v.want) > 1e-9) {
				t.Errorf("%s: net %v want %v", c.name, v.got, v.want)
			}
		}
	}
	// A wrap on one interface does not hide the other's traffic.
	two := func(rx1, rx2 uint64) hostprobe.Counters {
		c := ok
		c.Net = []hostprobe.NetIf{{Name: "eth0", Rx: rx1}, {Name: "eth1", Rx: rx2}}
		return c
	}
	p := hostSample{at: t0, c: two(1000, 1000)}
	p.c.CPU = base.c.CPU
	_, rx, _, _ := hostRates(&p, at(10*time.Second, two(10, 2000)), 10*time.Second)
	b1Approx(t, "partial", rx, 100)
}

func TestContainerRatesClamped(t *testing.T) {
	t0 := time.Unix(6000, 0)
	prev := ctrSample{at: t0, c: docker.StatsCounters{CPUTotal: 0, SystemTotal: 0, OnlineCPUs: 2}}
	cases := []struct {
		name string
		cur  docker.StatsCounters
		ok   bool
		cpu  float64
	}{
		{"normal", docker.StatsCounters{CPUTotal: 1e9, SystemTotal: 10e9, OnlineCPUs: 2}, true, 20},
		{"more than all cpus", docker.StatsCounters{CPUTotal: 100e9, SystemTotal: 10e9, OnlineCPUs: 2}, true, 200},
		{"absurd cpu count", docker.StatsCounters{CPUTotal: 10e9, SystemTotal: 10e9, OnlineCPUs: 1 << 30}, true, 1024 * 100},
		{"zero cpus counts as one", docker.StatsCounters{CPUTotal: 1e9, SystemTotal: 10e9}, true, 10},
		{"system went back", docker.StatsCounters{CPUTotal: 1e9, SystemTotal: 0, OnlineCPUs: 2}, false, 0},
	}
	for _, c := range cases {
		p, ok := containerRates(&prev, ctrSample{at: t0.Add(time.Minute), c: c.cur}, time.Minute)
		if ok != c.ok || (ok && math.Abs(*p.CPU-c.cpu) > 1e-9) {
			t.Errorf("%s: %v %+v", c.name, ok, p.CPU)
		}
	}
	p, ok := containerRates(&ctrSample{at: t0, c: docker.StatsCounters{NetRx: 100, MemUsage: 5, SystemTotal: 1}},
		ctrSample{at: t0.Add(time.Minute), c: docker.StatsCounters{NetRx: 50, MemUsage: math.MaxInt64, MemLimit: math.MaxInt64, SystemTotal: 2, NetTx: math.MaxInt64}}, time.Minute)
	if !ok || p.NetRx != nil || *p.MemUsed != hostprobe.MaxMemBytes || *p.MemLimit != hostprobe.MaxMemBytes || *p.NetTx != maxRate {
		t.Fatalf("clamps %+v", p)
	}
	if _, ok := containerRates(nil, ctrSample{at: t0}, time.Minute); ok {
		t.Fatal("no baseline")
	}
}

func TestRecreateStartsNewBaselineSameSeries(t *testing.T) {
	e := b1NewEnv(t)
	api := &dockertest.FakeAPI{}
	id1 := api.AddContainer(dockertest.Container{Name: "web"})
	stats := func(cpu, sys uint64) docker.StatsCounters {
		return docker.StatsCounters{CPUTotal: cpu, SystemTotal: sys, OnlineCPUs: 1, MemUsage: 1}
	}
	api.StatsOnce = map[string][]docker.StatsCounters{"web": {stats(1e9, 10e9), stats(2e9, 20e9), stats(1e8, 30e9), stats(2e8, 40e9)}}
	e.addHost(hosts.LocalID, probetest.New(probetest.HostCounters(), hostprobe.Facts{}), api)
	e.tick()
	e.clock.Add(time.Minute)
	e.tick() // row 1 (container id1)
	// Recreate: same name, new ID, counters start again.
	if err := api.RemoveContainer(context.Background(), id1, true, false); err != nil {
		t.Fatal(err)
	}
	id2 := api.AddContainer(dockertest.Container{Name: "web"})
	e.clock.Add(time.Minute)
	e.tick() // baseline for id2
	if rows := e.ctrRows(hosts.LocalID, "web"); len(rows) != 1 {
		t.Fatalf("after recreate %d rows", len(rows))
	}
	e.clock.Add(time.Minute)
	e.tick()
	rows := e.ctrRows(hosts.LocalID, "web")
	if len(rows) != 2 {
		t.Fatalf("rows %d", len(rows))
	}
	b1Approx(t, "cpu after recreate", rows[1].CPU, 1)
	latest, _ := e.st.LatestContainers(context.Background(), hosts.LocalID, 0)
	if len(latest) != 1 || latest[0].ContainerID != id2 {
		t.Fatalf("series %+v", latest)
	}
}

func TestContainerCapAndNames(t *testing.T) {
	e := b1NewEnv(t)
	api := &dockertest.FakeAPI{}
	api.StatsOnce = map[string][]docker.StatsCounters{}
	for i := range 600 {
		name := fmt.Sprintf("c%03d", i)
		api.AddContainer(dockertest.Container{Name: name})
		api.StatsOnce[name] = []docker.StatsCounters{
			{CPUTotal: 1e9, SystemTotal: 10e9, OnlineCPUs: 1}, {CPUTotal: 2e9, SystemTotal: 20e9, OnlineCPUs: 1},
			{CPUTotal: 3e9, SystemTotal: 30e9, OnlineCPUs: 1}, {CPUTotal: 4e9, SystemTotal: 40e9, OnlineCPUs: 1},
		}
	}
	// Invalid names and helper containers are never sampled.
	api.AddContainer(dockertest.Container{Name: "bad name"})
	api.AddContainer(dockertest.Container{Name: "-dash"})
	api.AddContainer(dockertest.Container{Name: "boxship-helper-1", Labels: map[string]string{docker.HelperLabel: docker.HelperLabelValue}})
	e.addHost(hosts.LocalID, &b1Rising{}, api)
	e.settings(func(s *settings.Server) { s.MetricsMaxContainersPerHost = 100 })

	e.tick()
	if n := api.Calls("ContainerStatsOnce"); n != 100 {
		t.Fatalf("stats calls %d", n)
	}
	e.clock.Add(time.Minute)
	e.tick()
	names, _ := e.st.ContainerSeriesNames(context.Background(), hosts.LocalID)
	if len(names) != 100 || names[0] != "c000" || names[99] != "c099" {
		t.Fatalf("series %d %v", len(names), names[:3])
	}
	// The cap applies on the next tick; known series come first.
	e.settings(func(s *settings.Server) { s.MetricsMaxContainersPerHost = 1 })
	e.clock.Add(time.Minute)
	e.tick()
	var at int
	for _, n := range []string{"c000", "c001"} {
		at += len(e.ctrRows(hosts.LocalID, n))
	}
	if at != 2+1 {
		t.Fatalf("rows after cap change %d", at)
	}
	e.settings(func(s *settings.Server) { s.MetricsMaxContainersPerHost = 0 })
	before := api.Calls("ContainerStatsOnce")
	e.clock.Add(time.Minute)
	e.tick()
	if api.Calls("ContainerStatsOnce") != before {
		t.Fatal("cap 0 still samples containers")
	}
	if rows := e.hostRows(hosts.LocalID); len(rows) != 3 || *rows[2].Running != 603 {
		t.Fatalf("host rows %d", len(rows))
	}
}

// The store keeps at most 2× the cap of series per host, even when the
// containers change names every tick.
func TestSeriesCapAcrossTicks(t *testing.T) {
	e := b1NewEnv(t)
	api := &dockertest.FakeAPI{}
	api.StatsOnce = map[string][]docker.StatsCounters{}
	e.addHost(hosts.LocalID, probetest.New(probetest.HostCounters(), hostprobe.Facts{}), api)
	e.settings(func(s *settings.Server) { s.MetricsMaxContainersPerHost = 3 })
	stats := []docker.StatsCounters{{CPUTotal: 1, SystemTotal: 10, OnlineCPUs: 1}, {CPUTotal: 2, SystemTotal: 20, OnlineCPUs: 1}}
	for round := range 5 {
		var ids []string
		for i := range 3 {
			name := fmt.Sprintf("r%d-%d", round, i)
			ids = append(ids, api.AddContainer(dockertest.Container{Name: name}))
			api.StatsOnce[name] = stats
		}
		e.tick()
		e.clock.Add(time.Minute)
		e.tick()
		e.clock.Add(time.Minute)
		for _, id := range ids {
			_ = api.RemoveContainer(context.Background(), id, true, false)
		}
	}
	if names, _ := e.st.ContainerSeriesNames(context.Background(), hosts.LocalID); len(names) != 6 {
		t.Fatalf("series %d", len(names))
	}
	e.logMu.Lock()
	defer e.logMu.Unlock()
	if !strings.Contains(e.logs.String(), "container series limit reached") {
		t.Fatal("drop not logged")
	}
}

func TestSlowAndHostileHostsAreSkipped(t *testing.T) {
	e := b1NewEnv(t)
	e.settings(func(s *settings.Server) { s.MetricsIntervalSeconds = 1 }) // host deadline 500 ms
	good := &probetest.FakeProbe{}
	good.SetCounters(b1Steps(b1Counters(1000, 500, 8000, 0, 0), b1Counters(1300, 600, 8500, 0, 0))...)
	e.addHost(hosts.LocalID, good, &dockertest.FakeAPI{})

	slow := &probetest.FakeProbe{}
	slow.SetCounters(b1Steps(b1Counters(1000, 500, 8000, 0, 0), b1Counters(1300, 600, 8500, 0, 0))...)
	slowAPI := &dockertest.FakeAPI{}
	slowAPI.AddContainer(dockertest.Container{Name: "s"})
	e.addHost("aaaaaaaaaaaa", slow, slowAPI)

	// Hostile agents, through the real remote client: 1 MiB, NaN, unknown
	// fields.
	bodies := map[string]string{
		"bbbbbbbbbbbb": `{"notes":["` + strings.Repeat("x", 1<<20) + `"]}`,
		"cccccccccccc": `{"source":"host","cpus":1,"load1":NaN}`,
		"dddddddddddd": `{"source":"host","cpus":1,"memTotal":1,"evil":true}`,
	}
	for id, body := range bodies {
		h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) })
		client := &http.Client{Transport: b1RT(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			return rec.Result(), nil
		})}
		e.addHost(id, hostprobe.NewRemote(client), &dockertest.FakeAPI{})
	}

	e.tick()
	slow.Lock()
	slow.Delay = 2 * time.Second
	slow.Unlock()
	e.clock.Add(time.Second)
	start := time.Now()
	e.tick()
	if time.Since(start) > 1900*time.Millisecond { // under the slow host's 2 s, with CI slack
		t.Fatalf("tick waited for the slow host: %v", time.Since(start))
	}
	if n := len(e.hostRows(hosts.LocalID)); n != 1 {
		t.Fatalf("good host rows %d", n)
	}
	for _, id := range []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc", "dddddddddddd"} {
		if n := len(e.hostRows(id)); n != 0 {
			t.Fatalf("%s rows %d", id, n)
		}
	}
	if _, notes := e.c.HostStatus("bbbbbbbbbbbb"); len(notes) != 1 || len(notes[0]) > hostprobe.MaxNoteBytes {
		t.Fatalf("hostile note %v", notes)
	}
	e.logMu.Lock()
	defer e.logMu.Unlock()
	if !strings.Contains(e.logs.String(), "missed its deadline") {
		t.Fatal("slow host not logged")
	}
}

type b1RT func(*http.Request) (*http.Response, error)

func (f b1RT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTicksAlignAndNeverDuplicate(t *testing.T) {
	e := b1NewEnv(t)
	probe := &probetest.FakeProbe{}
	probe.SetCounters(b1Steps(b1Counters(1000, 500, 8000, 0, 0), b1Counters(1300, 600, 8500, 0, 0), b1Counters(1600, 700, 9000, 0, 0))...)
	e.addHost(hosts.LocalID, probe, &dockertest.FakeAPI{})
	e.clock.Add(25 * time.Second) // 10:00:25
	e.tick()
	e.clock.Add(31 * time.Second) // 10:00:56
	e.tick()
	rows := e.hostRows(hosts.LocalID)
	if len(rows) != 1 || rows[0].TS != time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).Unix() {
		t.Fatalf("rows %+v", rows)
	}
	// A restarted collector in the same minute cannot add a second row.
	e2 := New(Config{Store: e.st, Hosts: e.reg, Now: e.clock.Now, Settings: e.c.cfg.Settings, Probe: e.c.cfg.Probe, Logger: e.c.cfg.Logger})
	e2.hostPrev = e.c.hostPrev
	e2.tick(context.Background())
	e2.stopBase()
	if rows := e.hostRows(hosts.LocalID); len(rows) != 1 {
		t.Fatalf("duplicate ts rows %d", len(rows))
	}
}

func TestOfflineHostsAndUnsupportedProbe(t *testing.T) {
	e := b1NewEnv(t)
	api := &dockertest.FakeAPI{}
	api.AddContainer(dockertest.Container{Name: "web"})
	api.StatsOnce = map[string][]docker.StatsCounters{"web": {{CPUTotal: 1, SystemTotal: 10, OnlineCPUs: 1}, {CPUTotal: 2, SystemTotal: 20, OnlineCPUs: 1}}}
	e.addHost("aaaaaaaaaaaa", hostprobe.Unsupported(hostprobe.ErrNotSupported.Error()), api)
	e.reg.add(hosts.Host{ID: "bbbbbbbbbbbb", Status: hosts.Offline}, &dockertest.FakeAPI{})
	e.tick()
	e.clock.Add(time.Minute)
	e.tick()
	if n := len(e.hostRows("aaaaaaaaaaaa")); n != 0 {
		t.Fatalf("host rows without a probe %d", n)
	}
	if n := len(e.ctrRows("aaaaaaaaaaaa", "web")); n != 1 {
		t.Fatalf("container rows of an old agent %d", n)
	}
	if src, notes := e.c.HostStatus("aaaaaaaaaaaa"); src != "" || len(notes) != 1 || !strings.Contains(notes[0], "update the agent") {
		t.Fatalf("status %q %v", src, notes)
	}
	if src, notes := e.c.HostStatus("bbbbbbbbbbbb"); src != "" || len(notes) != 0 {
		t.Fatalf("offline status %q %v", src, notes)
	}
}

func TestDiskCadence(t *testing.T) {
	e := b1NewEnv(t)
	const image = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	api := &dockertest.FakeAPI{}
	api.AddImage(dockertest.Image{ID: image})
	self := api.AddContainer(dockertest.Container{Name: "boxship", ImageID: image})
	api.InfoResult.DockerRootDir = "/var/lib/docker"
	api.HelperOutput = map[string][]byte{"statfs /v/0": []byte(`[{"total":1000,"free":250,"avail":200},{"total":500,"free":100,"avail":100}]`)}
	probe := &probetest.FakeProbe{}
	probe.SetCounters(b1Steps(b1Counters(1000, 500, 8000, 0, 0), b1Counters(1300, 600, 8500, 0, 0))...)
	e.reg.add(hosts.Host{ID: hosts.LocalID, Kind: hosts.KindLocal, SelfContainerID: self}, api)
	e.probes[hosts.LocalID] = probe
	e.settings(func(s *settings.Server) { s.MetricsDiskMinutes = 10 })

	helpers := func() int { return api.Calls("CreateContainer") }
	e.tick()
	if got := e.c.Disk(hosts.LocalID); len(got) != 2 || got[0].Path != "/var/lib/docker" || got[0].Used != 750 || got[1].Path != "/" || got[1].Total != 500 {
		t.Fatalf("disk %+v", got)
	}
	first := helpers()
	if first != 1 {
		t.Fatalf("helpers %d", first)
	}
	e.clock.Add(time.Minute)
	e.tick()
	if helpers() != 1 {
		t.Fatal("helper ran again before metricsDiskMinutes")
	}
	rows := e.hostRows(hosts.LocalID)
	if len(rows) != 1 || *rows[0].DiskUsed != 750 || *rows[0].DiskTotal != 1000 {
		t.Fatalf("row disk %+v", rows)
	}
	e.clock.Add(10 * time.Minute)
	e.tick()
	if helpers() != 2 {
		t.Fatalf("helper not run after 10 minutes: %d", helpers())
	}
	// 0 = off.
	e.settings(func(s *settings.Server) { s.MetricsDiskMinutes = 0 })
	e.clock.Add(time.Hour)
	e.tick()
	if helpers() != 2 {
		t.Fatal("helper ran with metricsDiskMinutes 0")
	}
	if ids := api.ContainerIDs(); len(ids) != 1 {
		t.Fatalf("helper containers left: %v", ids)
	}

	// Not in a container: a note, no helper.
	e2 := b1NewEnv(t)
	api2 := &dockertest.FakeAPI{}
	e2.addHost(hosts.LocalID, probetest.New(probetest.HostCounters(), hostprobe.Facts{}), api2)
	e2.settings(func(s *settings.Server) { s.MetricsDiskMinutes = 1 })
	e2.tick()
	if _, notes := e2.c.HostStatus(hosts.LocalID); len(notes) != 1 || notes[0] != NoteDiskNoContainer {
		t.Fatalf("notes %v", notes)
	}
	// An agent image without "statfs": update the agent.
	e3 := b1NewEnv(t)
	api3 := &dockertest.FakeAPI{}
	api3.AddImage(dockertest.Image{ID: image})
	self3 := api3.AddContainer(dockertest.Container{Name: "agent", ImageID: image})
	api3.HelperExit, api3.HelperStderr = 2, "invalid path"
	e3.reg.add(hosts.Host{ID: hosts.LocalID, Kind: hosts.KindAgent, SelfContainerID: self3}, api3)
	e3.settings(func(s *settings.Server) { s.MetricsDiskMinutes = 1 })
	e3.tick()
	if _, notes := e3.c.HostStatus(hosts.LocalID); len(notes) != 2 || notes[1] != NoteDiskOldAgent {
		t.Fatalf("notes %v", notes)
	}
}

func TestHistoryWindowMaths(t *testing.T) {
	cases := []struct {
		iv, rng time.Duration
		step    int
	}{
		{time.Minute, time.Hour, 60},
		{time.Minute, 24 * time.Hour, 240},
		{time.Minute, 168 * time.Hour, 1680},
		{45 * time.Second, 24 * time.Hour, 270},
		{35 * time.Second, time.Hour, 35},
		{600 * time.Second, time.Hour, 600},
		{15 * time.Second, 6 * time.Hour, 60},
	}
	now := time.Date(2026, 12, 1, 10, 0, 7, 0, time.UTC)
	for _, c := range cases {
		step := HistoryStep(c.iv, c.rng)
		if step != c.step {
			t.Errorf("%v %v: step %d want %d", c.iv, c.rng, step, c.step)
		}
		from, to := HistoryWindow(now, c.rng, step)
		if n := (to - from) / int64(step); n > MaxPoints || n < 1 || (to-from)%int64(step) != 0 || to <= now.Unix() || to-int64(step) > now.Unix() {
			t.Errorf("%v %v: window %d-%d (%d buckets)", c.iv, c.rng, from, to, n)
		}
	}
}

func TestSweepDeletesOldRows(t *testing.T) {
	e := b1NewEnv(t)
	now := e.clock.Now().Unix()
	if _, err := e.st.WriteTick(context.Background(), []store.MetricHostRow{
		{HostID: hosts.LocalID, TS: now - 25*3600}, {HostID: hosts.LocalID, TS: now - 3600},
	}, nil, 10); err != nil {
		t.Fatal(err)
	}
	e.settings(func(s *settings.Server) { s.MetricsRetentionHours = 24 })
	e.c.sweep(context.Background())
	if rows := e.hostRows(hosts.LocalID); len(rows) != 1 || rows[0].TS != now-3600 {
		t.Fatalf("rows %+v", rows)
	}
}

// Run ticks at the interval boundary of the (fake) clock, sweeps at start
// even with history off, and returns when its context ends.
func TestRunTicksAtBoundaryAndStops(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		e := b1NewEnv(t)
		probe := &probetest.FakeProbe{}
		probe.SetCounters(b1Steps(b1Counters(1000, 500, 8000, 0, 0), b1Counters(1300, 600, 8500, 0, 0))...)
		e.addHost(hosts.LocalID, probe, &dockertest.FakeAPI{})
		e.settings(func(s *settings.Server) { s.MetricsEnabled = enabled; s.MetricsIntervalSeconds = 15 })
		const toBoundary = 500 * time.Millisecond
		target := time.Date(2026, 12, 1, 10, 0, 15, 0, time.UTC).Add(-toBoundary)
		old := target.Add(-48 * time.Hour).Unix()
		if _, err := e.st.WriteTick(context.Background(), []store.MetricHostRow{{HostID: hosts.LocalID, TS: old}}, nil, 1); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		// Real time shifted so that the next 15 s boundary is near. Only now: on a slow machine the
		// write above takes longer than that, and the boundary after it is too far away.
		start := time.Now()
		offset := target.Sub(start)
		e.c.cfg.Now = func() time.Time { return time.Now().Add(offset) }
		go func() { e.c.Run(ctx); close(done) }()
		deadline := time.Now().Add(5 * time.Second)
		for probe.CountersCalls() == 0 && enabled && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		// Well past the boundary, also when nothing may happen there.
		time.Sleep(max(300*time.Millisecond, time.Until(start.Add(toBoundary+300*time.Millisecond))))
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return")
		}
		if got := probe.CountersCalls(); (got == 1) != enabled {
			t.Fatalf("enabled %v: probe calls %d", enabled, got)
		}
		if rows := e.hostRows(hosts.LocalID); len(rows) != 0 {
			t.Fatalf("enabled %v: rows %+v (old row not swept, or baseline written)", enabled, rows)
		}
		if _, _, err := e.c.LiveUser(hosts.LocalID, 0); err == nil {
			t.Fatal("Live after Run returned")
		}
	}
	var nilC *Collector
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	nilC.Run(ctx)
	if _, _, err := nilC.LiveUser("x", 0); err == nil || nilC.Disk("x") != nil {
		t.Fatal("nil collector")
	}
}

// Without the host's /proc, a memory total that differs from the engine's
// is labelled as the container's view.
func TestContainerViewNote(t *testing.T) {
	for _, c := range []struct {
		engine int64
		note   bool
	}{{8 << 30, false}, {16 << 30, true}, {0, false}} {
		e := b1NewEnv(t)
		cnt := probetest.HostCounters()
		cnt.Source, cnt.Net, cnt.Notes = hostprobe.SourceContainer, nil, []string{hostprobe.NoteNoHostProc}
		api := &dockertest.FakeAPI{}
		api.InfoResult.MemTotal = c.engine
		e.addHost(hosts.LocalID, probetest.New(cnt, hostprobe.Facts{}), api)
		e.tick()
		src, notes := e.c.HostStatus(hosts.LocalID)
		want := []string{hostprobe.NoteNoHostProc}
		if c.note {
			want = append(want, NoteContainerView)
		}
		if src != hostprobe.SourceContainer || fmt.Sprint(notes) != fmt.Sprint(want) {
			t.Fatalf("engine %d: %q %q", c.engine, src, notes)
		}
		if len(NoteContainerView) > hostprobe.MaxNoteBytes {
			t.Fatal("note too long")
		}
	}
}

// A changed interval applies while the collector waits: it re-reads the
// setting every settingsRecheck instead of sleeping out the old interval.
func TestWaitNextTickFollowsIntervalChange(t *testing.T) {
	old := settingsRecheck
	settingsRecheck = 20 * time.Millisecond
	t.Cleanup(func() { settingsRecheck = old })
	e := b1NewEnv(t)
	e.settings(func(s *settings.Server) { s.MetricsIntervalSeconds = 600 })
	done := make(chan bool, 1)
	go func() { done <- e.c.waitNextTick(context.Background()) }()
	select {
	case <-done:
		t.Fatal("returned before the 600 s boundary")
	case <-time.After(100 * time.Millisecond):
	}
	// Now 15 s, and the clock is 10 ms before a 15 s boundary.
	e.settings(func(s *settings.Server) { s.MetricsIntervalSeconds = 15 })
	e.clock.Add(15*time.Second - 10*time.Millisecond)
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("waitNextTick reported a cancelled context")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("still waiting for the old 600 s interval")
	}
}

// A container list that could not be read is a gap in the history, not 0
// running containers, and live frames keep the last known count for a while.
func TestRunningIsUnknownWhenTheListFails(t *testing.T) {
	e := b1NewEnv(t)
	api := &dockertest.FakeAPI{}
	api.AddContainer(dockertest.Container{Name: "web"})
	e.addHost(hosts.LocalID, &b1Rising{}, api)
	e.tick()
	e.clock.Add(60 * time.Second)
	api.ListErr = errors.New("engine is restarting")
	e.tick()
	rows := e.hostRows(hosts.LocalID)
	if len(rows) != 1 || rows[0].CPU == nil || rows[0].Running != nil {
		t.Fatalf("rows %+v", rows)
	}
	if n := e.c.runningCount(hosts.LocalID, time.Minute); n == nil || *n != 1 {
		t.Fatalf("live count %v, want the last known 1", n)
	}
	for range countsFreshFor {
		e.clock.Add(60 * time.Second)
		e.tick()
	}
	if n := e.c.runningCount(hosts.LocalID, time.Minute); n != nil {
		t.Fatalf("live count %d is too old to show", *n)
	}
}
