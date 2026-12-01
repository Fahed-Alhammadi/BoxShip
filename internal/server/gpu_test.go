package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe/probetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// b3GPUs is what the probe reads from the proc-nvidia fixture.
var b3GPUs = []hostprobe.GPU{
	{Index: 0, UUID: "GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6", Model: "Tesla T4", BusID: "0000:0a:00.0"},
	{Index: 1, UUID: "GPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b", Model: "NVIDIA GeForce RTX 3090", BusID: "0000:41:00.0"},
}

// b3Clock is a settable clock.
type b3Clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *b3Clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *b3Clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func b3Server(probe hostprobe.Probe, clock *b3Clock) *server {
	d := Deps{LocalProbe: probe}
	if clock != nil {
		d.Now = clock.now
	}
	return &server{Deps: d}
}

var b3Local = hosts.Host{ID: hosts.LocalID, Kind: hosts.KindLocal, Status: hosts.Online}

func TestGPUInfoDetection(t *testing.T) {
	withGPUs := probetest.New(probetest.HostCounters(), hostprobe.Facts{ProcMounted: true, GPUs: b3GPUs})
	noGPUs := probetest.New(probetest.HostCounters(), hostprobe.Facts{ProcMounted: true})
	oldAgent := &probetest.FakeProbe{FactsSeq: []probetest.FactsStep{{Err: hostprobe.ErrNotSupported}}}
	badFacts := probetest.New(probetest.HostCounters(), hostprobe.Facts{GPUs: []hostprobe.GPU{{UUID: "nope", BusID: "x"}}})
	cases := []struct {
		name  string
		info  docker.HostInfo
		probe hostprobe.Probe
		want  GPUInfo
	}{
		{"runtime only", docker.HostInfo{Runtimes: []string{"io.containerd.runc.v2", "nvidia", "runc"}, DefaultRuntime: "runc"}, withGPUs,
			GPUInfo{Available: true, Runtime: true, DefaultRuntime: "runc", CDI: []string{}, Devices: b3GPUs, Source: "host"}},
		{"CDI only", docker.HostInfo{Runtimes: []string{"runc"}, DefaultRuntime: "runc",
			CDIDevices: []string{"nvidia.com/gpu=0", "nvidia.com/gpu=all", "vendor.com/device=0", "nvidia.com/gpux=1"}}, withGPUs,
			GPUInfo{Available: true, DefaultRuntime: "runc", CDI: []string{"nvidia.com/gpu=0", "nvidia.com/gpu=all"}, Devices: b3GPUs, Source: "host"}},
		{"both, nvidia default", docker.HostInfo{Runtimes: []string{"nvidia", "runc"}, DefaultRuntime: "nvidia", CDIDevices: []string{"nvidia.com/gpu=0"}}, withGPUs,
			GPUInfo{Available: true, Runtime: true, DefaultRuntime: "nvidia", CDI: []string{"nvidia.com/gpu=0"}, Devices: b3GPUs, Source: "host"}},
		{"devices without runtime", docker.HostInfo{Runtimes: []string{"runc"}, DefaultRuntime: "runc"}, withGPUs,
			GPUInfo{DefaultRuntime: "runc", CDI: []string{}, Devices: b3GPUs, Source: "host", Reason: gpuReasonNoRuntime}},
		{"neither", docker.HostInfo{Runtimes: []string{"runc"}, DefaultRuntime: "runc"}, noGPUs,
			GPUInfo{DefaultRuntime: "runc", CDI: []string{}, Devices: []hostprobe.GPU{}, Source: "host", Reason: gpuReasonNone}},
		{"old agent: availability from the engine", docker.HostInfo{Runtimes: []string{"nvidia", "runc"}, DefaultRuntime: "runc"}, oldAgent,
			GPUInfo{Available: true, Runtime: true, DefaultRuntime: "runc", CDI: []string{}, Devices: []hostprobe.GPU{}}},
		{"no local probe (not Linux)", docker.HostInfo{Runtimes: []string{"runc"}}, nil,
			GPUInfo{CDI: []string{}, Devices: []hostprobe.GPU{}, Reason: gpuReasonNone}},
		{"facts failing Check are ignored", docker.HostInfo{Runtimes: []string{"nvidia"}}, badFacts,
			GPUInfo{Available: true, Runtime: true, CDI: []string{}, Devices: []hostprobe.GPU{}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := b3Server(c.probe, nil)
			got := s.gpuInfo(context.Background(), b3Local, &dockertest.FakeAPI{InfoResult: c.info})
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %+v\nwant %+v", got, c.want)
			}
			// JSON lists are never null.
			b, _ := json.Marshal(got)
			var raw map[string]any
			_ = json.Unmarshal(b, &raw)
			if raw["cdi"] == nil || raw["devices"] == nil {
				t.Fatalf("null list in %s", b)
			}
		})
	}
}

func TestGPUInfoEngineDown(t *testing.T) {
	clock := &b3Clock{t: time.Unix(1_800_000_000, 0)}
	probe := probetest.New(probetest.HostCounters(), hostprobe.Facts{GPUs: b3GPUs})
	s := b3Server(probe, clock)
	f := &dockertest.FakeAPI{Errs: map[string]error{"Info": errors.New("connection refused")}}
	got := s.gpuInfo(context.Background(), b3Local, f)
	if got.Available || got.Reason != "could not read Docker's runtimes: connection refused" || len(got.Devices) != 2 {
		t.Fatalf("%+v", got)
	}
	// Offline host: no engine at all.
	off := hosts.Host{ID: "bbbbbbbbbbbb", Kind: hosts.KindAgent, Status: hosts.Offline, Error: "the agent is not connected"}
	if got := s.gpuInfo(context.Background(), off, nil); got.Available || got.Reason != "could not read Docker's runtimes: the agent is not connected" || got.Source != "" {
		t.Fatalf("offline: %+v", got)
	}
	// An error is cached briefly only.
	f.Errs = nil
	f.InfoResult = docker.HostInfo{Runtimes: []string{"nvidia"}}
	clock.add(gpuErrorTTL - time.Second)
	if s.gpuInfo(context.Background(), b3Local, f).Available {
		t.Fatal("error not cached")
	}
	clock.add(2 * time.Second)
	if !s.gpuInfo(context.Background(), b3Local, f).Available {
		t.Fatal("error cached too long")
	}
}

// TestGPUInfoHostileEngine: names and error texts from a (possibly
// compromised) agent's engine are filtered before they reach browsers.
func TestGPUInfoHostileEngine(t *testing.T) {
	var cdi []string
	for i := range 40 {
		cdi = append(cdi, fmt.Sprintf("nvidia.com/gpu=%d", i))
	}
	cdi = append([]string{"nvidia.com/gpu=../x", "nvidia.com/gpu=a b", "nvidia.com/gpu=‮evil", "nvidia.com/gpux=1"}, cdi...)
	f := &dockertest.FakeAPI{InfoResult: docker.HostInfo{Runtimes: []string{"nvidia"}, DefaultRuntime: "runc‮<script>", CDIDevices: cdi}}
	got := b3Server(nil, nil).gpuInfo(context.Background(), b3Local, f)
	if got.DefaultRuntime != "" || len(got.CDI) != gpuMaxCDI || got.CDI[0] != "nvidia.com/gpu=0" || got.CDI[15] != "nvidia.com/gpu=15" {
		t.Fatalf("default %q cdi %v", got.DefaultRuntime, got.CDI)
	}

	long := "boom ‮​\x1b[31m" + strings.Repeat("é", 1<<20)
	f = &dockertest.FakeAPI{Errs: map[string]error{"Info": errors.New(long)}}
	got = b3Server(nil, nil).gpuInfo(context.Background(), b3Local, f)
	detail, ok := strings.CutPrefix(got.Reason, "could not read Docker's runtimes: ")
	if !ok || len(detail) > gpuMaxReason || !strings.HasPrefix(detail, "boom [31mé") || !utf8.ValidString(detail) {
		t.Fatalf("reason %q (%d bytes)", got.Reason, len(got.Reason))
	}
}

// TestGPUInfoProbeErrorTTL: a failed probe read is retried after the short
// TTL; a probe that cannot list GPUs at all (old agent) is cached normally.
func TestGPUInfoProbeErrorTTL(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		ttl  time.Duration
	}{
		{"timeout", context.DeadlineExceeded, gpuErrorTTL},
		{"bad answer", nil, gpuErrorTTL},
		{"old agent", hostprobe.ErrNotSupported, gpuCacheTTL},
		{"not Linux", &hostprobe.UnavailableError{Reason: "no"}, gpuCacheTTL},
	} {
		t.Run(c.name, func(t *testing.T) {
			clock := &b3Clock{t: time.Unix(1_800_000_000, 0)}
			step := probetest.FactsStep{Err: c.err}
			if c.err == nil {
				step.Facts = hostprobe.Facts{GPUs: []hostprobe.GPU{{UUID: "bad"}}}
			}
			probe := &probetest.FakeProbe{FactsSeq: []probetest.FactsStep{step}}
			s := b3Server(probe, clock)
			f := &dockertest.FakeAPI{InfoResult: docker.HostInfo{Runtimes: []string{"nvidia"}}}
			s.gpuInfo(context.Background(), b3Local, f)
			clock.add(c.ttl - time.Second)
			s.gpuInfo(context.Background(), b3Local, f)
			if probe.FactsCalls() != 1 {
				t.Fatalf("read again before %v", c.ttl)
			}
			clock.add(2 * time.Second)
			s.gpuInfo(context.Background(), b3Local, f)
			if probe.FactsCalls() != 2 {
				t.Fatalf("not read again after %v", c.ttl)
			}
		})
	}
}

// TestGPUInfoPrune: entries of hosts nobody asked about for 10 minutes are
// dropped.
func TestGPUInfoPrune(t *testing.T) {
	clock := &b3Clock{t: time.Unix(1_800_000_000, 0)}
	s := b3Server(nil, clock)
	f := &dockertest.FakeAPI{}
	for _, id := range []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc"} {
		s.gpuInfo(context.Background(), hosts.Host{ID: id, Kind: hosts.KindAgent}, f)
	}
	clock.add(gpuPruneAfter - time.Minute)
	s.gpuInfo(context.Background(), hosts.Host{ID: "aaaaaaaaaaaa", Kind: hosts.KindAgent}, f)
	clock.add(2 * time.Minute)
	s.gpuInfo(context.Background(), b3Local, f)
	s.gpuState.mu.Lock()
	n := len(s.gpuState.entries)
	_, keptA := s.gpuState.entries["aaaaaaaaaaaa"]
	s.gpuState.mu.Unlock()
	if n != 2 || !keptA {
		t.Fatalf("entries %d, a kept %v", n, keptA)
	}
}

func TestGPUInfoCache(t *testing.T) {
	clock := &b3Clock{t: time.Unix(1_800_000_000, 0)}
	probe := probetest.New(probetest.HostCounters(), hostprobe.Facts{GPUs: b3GPUs})
	s := b3Server(probe, clock)
	f := &dockertest.FakeAPI{InfoResult: docker.HostInfo{Runtimes: []string{"nvidia"}}}
	ctx := context.Background()

	first := s.gpuInfo(ctx, b3Local, f)
	first.Devices[0].Model = "changed by a caller"
	clock.add(gpuCacheTTL - time.Second)
	if got := s.gpuInfo(ctx, b3Local, f); f.Calls("Info") != 1 || probe.FactsCalls() != 1 || got.Devices[0].Model != "Tesla T4" {
		t.Fatalf("cache: info %d facts %d, %+v", f.Calls("Info"), probe.FactsCalls(), got.Devices[0])
	}
	clock.add(2 * time.Second)
	s.gpuInfo(ctx, b3Local, f)
	if f.Calls("Info") != 2 {
		t.Fatalf("expired entry not read again: %d", f.Calls("Info"))
	}

	// refresh bypasses the cache, at most once per 10 s per host.
	s.gpuInfoFor(ctx, b3Local, f, true)
	if f.Calls("Info") != 3 {
		t.Fatalf("refresh: %d", f.Calls("Info"))
	}
	clock.add(gpuRefreshEvery - time.Second)
	s.gpuInfoFor(ctx, b3Local, f, true)
	if f.Calls("Info") != 3 {
		t.Fatalf("refresh not limited: %d", f.Calls("Info"))
	}
	clock.add(time.Second)
	s.gpuInfoFor(ctx, b3Local, f, true)
	if f.Calls("Info") != 4 {
		t.Fatalf("refresh after 10 s: %d", f.Calls("Info"))
	}

	// Per host.
	other := hosts.Host{ID: "cccccccccccc", Kind: hosts.KindAgent}
	s.gpuInfo(ctx, other, f)
	if f.Calls("Info") != 5 {
		t.Fatalf("other host shared the cache: %d", f.Calls("Info"))
	}
}

// TestGPUInfoSharedRead: concurrent callers wait for one read; a caller
// that gives up does not cancel it.
func TestGPUInfoSharedRead(t *testing.T) {
	probe := probetest.New(probetest.HostCounters(), hostprobe.Facts{GPUs: b3GPUs})
	probe.Lock()
	probe.Delay = 100 * time.Millisecond
	probe.Unlock()
	s := b3Server(probe, nil)
	f := &dockertest.FakeAPI{InfoResult: docker.HostInfo{Runtimes: []string{"nvidia"}}}

	gone, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	results := make([]GPUInfo, 8)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			if i == 0 {
				ctx = gone
			}
			results[i] = s.gpuInfo(ctx, b3Local, f)
		}()
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	wg.Wait()
	if probe.FactsCalls() != 1 || f.Calls("Info") != 1 {
		t.Fatalf("reads: facts %d info %d", probe.FactsCalls(), f.Calls("Info"))
	}
	for i, r := range results {
		// The cancelled caller either ran the read itself (and still got
		// the answer) or gave up waiting and says so.
		gaveUp := i == 0 && strings.HasPrefix(r.Reason, "GPU support not checked")
		if len(r.Devices) != 2 && !gaveUp {
			t.Fatalf("result %d: %+v", i, r)
		}
	}
	if got := s.gpuInfo(context.Background(), b3Local, f); len(got.Devices) != 2 || got.Reason != "" {
		t.Fatalf("cached after a cancelled caller: %+v", got)
	}
}

func TestGPURoute(t *testing.T) {
	clock := &b3Clock{t: time.Unix(1_800_000_000, 0)}
	probe := probetest.New(probetest.HostCounters(), hostprobe.Facts{GPUs: b3GPUs})
	e := newAccessEnv(t, func(d *Deps) {
		d.LocalProbe = probe
		d.Now = clock.now
	})
	e.fake.InfoResult = docker.HostInfo{Runtimes: []string{"nvidia", "runc"}, DefaultRuntime: "runc", CDIDevices: []string{"nvidia.com/gpu=0"}}

	rec := e.admin.do(e.h, "GET", "/api/hosts/local/gpus", "")
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got GPUInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := GPUInfo{Available: true, Runtime: true, DefaultRuntime: "runc", CDI: []string{"nvidia.com/gpu=0"}, Devices: b3GPUs, Source: "host"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	e.admin.do(e.h, "GET", "/api/hosts/local/gpus", "")
	if e.fake.Calls("Info") != 1 {
		t.Fatalf("not cached: %d", e.fake.Calls("Info"))
	}
	e.admin.do(e.h, "GET", "/api/hosts/local/gpus?refresh=1", "")
	if e.fake.Calls("Info") != 2 {
		t.Fatalf("refresh ignored: %d", e.fake.Calls("Info"))
	}

	// Host access: bob has none; unknown hosts and signed-out callers too.
	if rec := e.bob.do(e.h, "GET", "/api/hosts/local/gpus", ""); !isUnknownHost(rec) {
		t.Fatalf("bob: %d %s", rec.Code, rec.Body)
	}
	if rec := e.admin.do(e.h, "GET", "/api/hosts/zzzzzzzzzzzz/gpus", ""); !isUnknownHost(rec) {
		t.Fatalf("unknown host: %d", rec.Code)
	}
	if rec := do(e.h, "GET", "/api/hosts/local/gpus", "", nil); rec.Code != 401 {
		t.Fatalf("signed out: %d", rec.Code)
	}
	// The agent host (no tunnel here): engine info from its API, no devices.
	rec = e.admin.do(e.h, "GET", "/api/hosts/"+remoteID+"/gpus", "")
	if rec.Code != 200 {
		t.Fatalf("agent host: %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Source != "" || len(got.Devices) != 0 || got.Available {
		t.Fatalf("agent host: %+v %v", got, err)
	}
}

// TestCreateContainerWithGPU: the API takes spec.gpu (the server does not
// refuse it on a host without GPU support), refuses an invented "custom"
// and reports field errors with their gpu path.
func TestCreateContainerWithGPU(t *testing.T) {
	e := newEnv(t, withNginx)
	resp := decodeCreated(t, e.send("POST", createPath, map[string]any{"start": false, "spec": map[string]any{
		"image": "nginx:1.27", "name": "cuda",
		"gpu": map[string]any{"mode": "devices", "deviceIds": []string{b3GPUs[1].UUID}, "capabilities": []string{"gpu", "compute"}},
	}}), 201)
	c, _ := e.fake.Container(resp.ID)
	want := []container.DeviceRequest{{Driver: "nvidia", DeviceIDs: []string{b3GPUs[1].UUID}, Capabilities: [][]string{{"gpu", "compute"}}}}
	if !reflect.DeepEqual(c.Req.Host.DeviceRequests, want) {
		t.Fatalf("device requests %+v", c.Req.Host.DeviceRequests)
	}

	for _, tc := range []struct{ gpu, field string }{
		{`{"mode":"custom"}`, "gpu.mode"},
		{`{"mode":"count","count":65}`, "gpu.count"},
		{`{"mode":"devices","deviceIds":["0","../1"]}`, "gpu.deviceIds[1]"},
		{`{"mode":"all","capabilities":["compute"]}`, "gpu.capabilities"},
	} {
		rec := e.send("POST", createPath, `{"spec":{"image":"nginx:1.27","gpu":`+tc.gpu+`}}`)
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != 400 || body["field"] != tc.field {
			t.Errorf("%s → %d %s", tc.gpu, rec.Code, rec.Body)
		}
	}
}
