package docker_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/mount"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

func TestGPUHelperRequestLockedDown(t *testing.T) {
	req := docker.GPUHelperRequest(helperImage)
	cfg, hc := req.Config, req.Host
	if cfg.User != "65534:65534" || !cfg.NetworkDisabled || cfg.Image != helperImage {
		t.Fatalf("config %+v", cfg)
	}
	if !slices.Equal(cfg.Entrypoint, []string{"/usr/bin/nvidia-smi"}) || !slices.Equal(cfg.Cmd, []string{
		"--query-gpu=index,uuid,utilization.gpu,temperature.gpu,memory.used,memory.total,power.draw,fan.speed",
		"--format=csv,noheader,nounits"}) {
		t.Fatalf("command %v %v", cfg.Entrypoint, cfg.Cmd)
	}
	if cfg.Labels[docker.HelperLabel] != docker.HelperLabelValue {
		t.Fatalf("label %v", cfg.Labels)
	}
	if hc.NetworkMode != "none" || !hc.ReadonlyRootfs || hc.Privileged || len(hc.CapAdd) != 0 ||
		!slices.Equal(hc.CapDrop, []string{"ALL"}) || !slices.Equal(hc.SecurityOpt, []string{"no-new-privileges:true"}) {
		t.Fatalf("host config %+v", hc)
	}
	if len(hc.Binds) != 0 || len(hc.Mounts) != 1 || hc.Mounts[0].Type != mount.TypeTmpfs || hc.Mounts[0].Target != docker.HelperDataDir {
		t.Fatalf("mounts %+v binds %v", hc.Mounts, hc.Binds)
	}
	// Room for the NVIDIA hooks, which run inside these limits (16
	// processes made them fail with "pthread_create failed").
	if hc.Resources.Memory < 256<<20 || hc.Resources.PidsLimit == nil || *hc.Resources.PidsLimit < 256 {
		t.Fatalf("limits %+v", hc.Resources)
	}
	if len(hc.DeviceRequests) != 1 {
		t.Fatalf("device requests %+v", hc.DeviceRequests)
	}
	dr := hc.DeviceRequests[0]
	if dr.Driver != "" || dr.Count != -1 || len(dr.DeviceIDs) != 0 || len(dr.Capabilities) != 1 ||
		!slices.Equal(dr.Capabilities[0], []string{"gpu", "utility"}) {
		t.Fatalf("device request %+v", dr)
	}
}

func TestRunGPUHelper(t *testing.T) {
	ctx := context.Background()
	const (
		a = "GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6"
		b = "GPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b"
	)
	f := helperFake()
	// Out of order, and an ID in capitals: both are put right.
	f.HelperOutput = map[string][]byte{}
	f.HelperOutput[""] = []byte("1, " + b + ", [N/A], 38, [N/A], [Not Supported], N/A, [N/A]\n" +
		"0, GPU-" + strings.ToUpper(a[4:]) + ", 37, 61, 1024, 24576, 182.45, 44\n\n")
	got, err := docker.RunGPUHelper(ctx, f, helperImage)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Index != 0 || got[0].UUID != a || got[1].Index != 1 || got[1].UUID != b {
		t.Fatalf("got %+v", got)
	}
	g := got[0]
	if g.Load == nil || *g.Load != 37 || g.Temperature == nil || *g.Temperature != 61 ||
		g.MemoryUsed == nil || *g.MemoryUsed != 1024<<20 || g.MemoryTotal == nil || *g.MemoryTotal != 24576<<20 ||
		g.Power == nil || *g.Power != 182.45 || g.Fan == nil || *g.Fan != 44 {
		t.Fatalf("first GPU %+v", g)
	}
	g = got[1]
	if g.Load != nil || g.Temperature == nil || *g.Temperature != 38 || g.MemoryUsed != nil ||
		g.MemoryTotal != nil || g.Power != nil || g.Fan != nil {
		t.Fatalf("second GPU: values that were not reported must be nil: %+v", g)
	}
	if ids := helperIDs(f); len(ids) != 0 {
		t.Fatalf("helper left behind: %v", ids)
	}

	line := func(i string) string { return i + ", " + a + ", 1, 2, 3, 4, 5, 6\n" }
	bad := map[string]string{
		"empty":           "",
		"junk":            "NVIDIA-SMI has failed\n",
		"few fields":      "0, " + a + ", 1, 2, 3, 4, 5\n",
		"many fields":     "0, " + a + ", 1, 2, 3, 4, 5, 6, 7\n",
		"bad index":       line("x"),
		"negative index":  line("-1"),
		"same index":      line("0") + line("0"),
		"bad id":          "0, GPU-nope, 1, 2, 3, 4, 5, 6\n",
		"id not a GPU's":  "0, MIG-" + a[4:] + ", 1, 2, 3, 4, 5, 6\n",
		"load over 100":   "0, " + a + ", 101, 2, 3, 4, 5, 6\n",
		"negative":        "0, " + a + ", 1, -2, 3, 4, 5, 6\n",
		"not a number":    "0, " + a + ", 1, hot, 3, 4, 5, 6\n",
		"NaN":             "0, " + a + ", NaN, 2, 3, 4, 5, 6\n",
		"used over total": "0, " + a + ", 1, 2, 5, 4, 5, 6\n",
		"too many":        manyGPUs(17),
		"oversize":        strings.Repeat(" ", 9<<10),
	}
	for name, out := range bad {
		f := helperFake()
		f.HelperOutput = map[string][]byte{"": []byte(out)}
		if _, err := docker.RunGPUHelper(ctx, f, helperImage); err == nil {
			t.Errorf("%s accepted", name)
		}
		if ids := helperIDs(f); len(ids) != 0 {
			t.Errorf("%s: helper left behind", name)
		}
	}
	// Sixteen GPUs are the most.
	f = helperFake()
	f.HelperOutput = map[string][]byte{"": []byte(manyGPUs(16))}
	if got, err := docker.RunGPUHelper(ctx, f, helperImage); err != nil || len(got) != 16 {
		t.Fatalf("16 GPUs: %d %v", len(got), err)
	}

	// A failing nvidia-smi reports what it wrote (to stdout), cleaned.
	f = helperFake()
	f.HelperExit = 9
	f.HelperOutput = map[string][]byte{"": []byte("NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver.\x1b[0m\n")}
	_, err = docker.RunGPUHelper(ctx, f, helperImage)
	if !errors.Is(err, docker.ErrGPUHelperFailed) || !strings.Contains(err.Error(), "couldn't communicate") || strings.ContainsRune(err.Error(), 0x1b) {
		t.Fatalf("exit 9: %v", err)
	}

	if _, err := docker.RunGPUHelper(ctx, helperFake(), ""); err == nil {
		t.Error("empty image accepted")
	}
}

func manyGPUs(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%d, GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5%02x, 1, 2, 3, 4, 5, 6\n", i, i)
	}
	return b.String()
}

func TestRunGPUHelperRemovedOnStartFailure(t *testing.T) {
	f := helperFake()
	f.Errs = map[string]error{"ContainerAction:start": errors.New(`exec: "/usr/bin/nvidia-smi": stat /usr/bin/nvidia-smi: no such file or directory`)}
	_, err := docker.RunGPUHelper(context.Background(), f, helperImage)
	if err == nil || !docker.IsExecMissing(err) {
		t.Fatalf("err %v", err)
	}
	if ids := helperIDs(f); len(ids) != 0 {
		t.Fatalf("helper left behind: %v", ids)
	}
}
