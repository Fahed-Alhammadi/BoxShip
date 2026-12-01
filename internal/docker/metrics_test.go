package docker_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
)

func TestStatsOnceClient(t *testing.T) {
	sock, eng := enginetest.Start(t)
	web := strings.Repeat("a1", 32)
	eng.Lock()
	eng.StatsOnce = map[string][]enginetest.StatsCounters{"web": {
		{CPUTotal: 5_000, SystemTotal: 1_000_000, OnlineCPUs: 4, MemUsage: 3 << 20, InactiveFile: 1 << 20, MemLimit: 1 << 30,
			NetRx: 100, NetTx: 50, BlockRead: 4096, BlockWrite: 8192},
		{CPUTotal: 9_000, SystemTotal: 2_000_000, OnlineCPUs: 4, MemUsage: 3 << 20, MemLimit: 1 << 30},
	}}
	eng.Unlock()
	api, err := docker.NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	start := time.Now()
	got, err := api.ContainerStatsOnce(ctx, web)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("one-shot stats waited")
	}
	if got.Read.IsZero() {
		t.Fatal("read time missing")
	}
	got.Read = time.Time{}
	want := docker.StatsCounters{CPUTotal: 5_000, SystemTotal: 1_000_000, OnlineCPUs: 4,
		MemUsage: 2 << 20, // usage without the inactive file cache
		MemLimit: 1 << 30, NetRx: 100, NetTx: 50, BlockRead: 4096, BlockWrite: 8192}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	second, err := api.ContainerStatsOnce(ctx, web)
	if err != nil || second.CPUTotal != 9_000 || second.SystemTotal != 2_000_000 {
		t.Fatalf("second %+v %v", second, err)
	}
	qs := eng.StatsQueries()
	if len(qs) != 2 {
		t.Fatalf("queries %q", qs)
	}
	for _, q := range qs {
		if !strings.Contains(q, "stream=false") || !strings.Contains(q, "one-shot=true") {
			t.Fatalf("query %q, want stream=false&one-shot=true", q)
		}
	}
	if _, err := api.ContainerStatsOnce(ctx, "nope"); !errors.Is(err, docker.ErrNotFound) {
		t.Fatalf("missing container: %v", err)
	}
}

func TestCountersOfClampsAndSums(t *testing.T) {
	var r container.StatsResponse
	r.CPUStats.CPUUsage.TotalUsage = 10
	r.CPUStats.CPUUsage.PercpuUsage = []uint64{1, 2, 3}
	r.MemoryStats.Usage = math.MaxUint64
	r.MemoryStats.Limit = math.MaxUint64
	r.Networks = map[string]container.NetworkStats{
		"eth0": {RxBytes: math.MaxUint64, TxBytes: 1},
		"eth1": {RxBytes: math.MaxUint64, TxBytes: 2},
	}
	r.BlkioStats.IoServiceBytesRecursive = []container.BlkioStatEntry{
		{Op: "Read", Value: 1}, {Op: "read", Value: 2}, {Op: "Write", Value: 7}, {Op: "Total", Value: 99},
	}
	c := docker.CountersOf(r)
	if c.OnlineCPUs != 3 {
		t.Errorf("cpus from percpu: %d", c.OnlineCPUs)
	}
	if c.MemUsage != math.MaxInt64 || c.MemLimit != math.MaxInt64 || c.NetRx != math.MaxInt64 {
		t.Errorf("not clamped: %+v", c)
	}
	if c.NetTx != 3 || c.BlockRead != 3 || c.BlockWrite != 7 {
		t.Errorf("sums: %+v", c)
	}
}

func TestInfoRuntimesAndCDI(t *testing.T) {
	sock, eng := enginetest.Start(t)
	api, err := docker.NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	info, err := api.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(info.Runtimes, []string{"runc"}) || info.DefaultRuntime != "runc" || len(info.CDIDevices) != 0 {
		t.Fatalf("default engine: %q %q %q", info.Runtimes, info.DefaultRuntime, info.CDIDevices)
	}
	eng.Lock()
	eng.Runtimes = []string{"runc", "nvidia", "io.containerd.runc.v2"}
	eng.DefaultRuntime = "nvidia"
	eng.CDIDevices = []string{"nvidia.com/gpu=0", "nvidia.com/gpu=all", strings.Repeat("x", docker.MaxInfoNameBytes+1)}
	eng.Unlock()
	info, err = api.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(info.Runtimes, []string{"io.containerd.runc.v2", "nvidia", "runc"}) || info.DefaultRuntime != "nvidia" {
		t.Fatalf("runtimes %q default %q", info.Runtimes, info.DefaultRuntime)
	}
	if !slices.Equal(info.CDIDevices, []string{"nvidia.com/gpu=0", "nvidia.com/gpu=all"}) {
		t.Fatalf("CDI devices %q (oversized ID must be dropped)", info.CDIDevices)
	}

	// Many runtimes and devices are capped.
	var many []string
	for i := range docker.MaxInfoCDIDevices + 10 {
		many = append(many, "nvidia.com/gpu="+strings.Repeat("9", 1+i%5)+string(rune('a'+i%26)))
	}
	eng.Lock()
	eng.Runtimes = many
	eng.CDIDevices = many
	eng.Unlock()
	info, err = api.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Runtimes) > docker.MaxInfoRuntimes || len(info.CDIDevices) != docker.MaxInfoCDIDevices {
		t.Fatalf("caps: %d runtimes, %d devices", len(info.Runtimes), len(info.CDIDevices))
	}

	// The fake returns what the test sets.
	f := &dockertest.FakeAPI{InfoResult: docker.HostInfo{Runtimes: []string{"nvidia"}, DefaultRuntime: "runc", CDIDevices: []string{"nvidia.com/gpu=0"}}}
	fi, err := f.Info(ctx)
	if err != nil || !reflect.DeepEqual(fi, f.InfoResult) {
		t.Fatalf("fake %+v %v", fi, err)
	}
}

func TestEngineInspectReturnsHostConfig(t *testing.T) {
	sock, eng := enginetest.Start(t)
	id := strings.Repeat("c3", 32)
	eng.SetContainers(enginetest.Container{ID: id, Name: "gpu", Image: "cuda", State: "created",
		HostConfig: []byte(`{"DeviceRequests":[{"Driver":"nvidia","Count":-1,"Capabilities":[["gpu"]]}]}`)})
	api, err := docker.NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	req, err := api.CreateRequestOf(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := []container.DeviceRequest{{Driver: "nvidia", Count: -1, Capabilities: [][]string{{"gpu"}}}}
	if req.Host == nil || !reflect.DeepEqual(req.Host.DeviceRequests, want) {
		t.Fatalf("device requests %+v", req.Host)
	}
}

func TestFakeStatsOnce(t *testing.T) {
	ctx := context.Background()
	f := &dockertest.FakeAPI{}
	id := f.AddContainer(dockertest.Container{Name: "web"})
	other := f.AddContainer(dockertest.Container{Name: "db"})
	f.StatsOnce = map[string][]docker.StatsCounters{
		"web": {{CPUTotal: 1}, {CPUTotal: 2}},
		other: {{CPUTotal: 7}},
	}
	for _, want := range []uint64{1, 2, 2} {
		got, err := f.ContainerStatsOnce(ctx, id)
		if err != nil || got.CPUTotal != want {
			t.Fatalf("got %+v %v, want CPU %d", got, err, want)
		}
	}
	if got, err := f.ContainerStatsOnce(ctx, other); err != nil || got.CPUTotal != 7 {
		t.Fatalf("by ID: %+v %v", got, err)
	}
	if _, err := f.ContainerStatsOnce(ctx, "nope"); !errors.Is(err, docker.ErrNotFound) {
		t.Fatalf("unknown container: %v", err)
	}
	boom := errors.New("boom")
	f.StatsOnceErrs = map[string]error{"db": boom}
	if _, err := f.ContainerStatsOnce(ctx, other); !errors.Is(err, boom) {
		t.Fatalf("per-container error: %v", err)
	}
	f.StatsOnceDelay = time.Hour
	cctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := f.ContainerStatsOnce(cctx, id); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("delay not cut by ctx: %v", err)
	}
	if f.Calls("ContainerStatsOnce") != 7 {
		t.Fatalf("calls %d", f.Calls("ContainerStatsOnce"))
	}
	f.StatsOnceDelay = 0
	f.Errs = map[string]error{"ContainerStatsOnce": boom}
	if _, err := f.ContainerStatsOnce(ctx, id); !errors.Is(err, boom) {
		t.Fatalf("Errs: %v", err)
	}
	if _, err := docker.Unavailable(boom).ContainerStatsOnce(ctx, id); !errors.Is(err, boom) {
		t.Fatalf("unavailable: %v", err)
	}
}
