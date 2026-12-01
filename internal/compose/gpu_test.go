package compose

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const b3GPUCompose = `services:
  ollama:
    image: ollama/ollama
    deploy:
      resources:
        reservations:
          devices:
            - driver: nvidia
              count: all
              capabilities: [gpu]
  trainer:
    image: pytorch/pytorch
    deploy:
      resources:
        limits:
          memory: 8g
        reservations:
          devices:
            - capabilities: ["gpu", "compute"]
              device_ids: ["0", "GPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b"]
            - driver: cdi
              device_ids: [vendor.com/device=0]
              capabilities: [tpu]
  encoder:
    image: jellyfin/jellyfin
    gpus: all
  cdi:
    image: cuda
    deploy:
      resources:
        reservations:
          devices:
            - driver: cdi
              device_ids: [nvidia.com/gpu=all]
              capabilities: [utility]
  web:
    image: nginx
`

func TestGPURequests(t *testing.T) {
	ctx := context.Background()
	got := GPURequests(ctx, b3GPUCompose)
	want := []GPURequest{
		{Service: "ollama", Line: 8, Column: 15},
		{Service: "trainer", Line: 19, Column: 15},
		{Service: "encoder", Line: 26, Column: 5},
		{Service: "cdi", Line: 33, Column: 15},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}

	cases := map[string]struct {
		text string
		n    int
	}{
		"count 1, long syntax":                  {"services:\n  a:\n    image: x\n    deploy:\n      resources:\n        reservations:\n          devices:\n            - driver: nvidia\n              count: 1\n              capabilities:\n                - gpu\n", 1},
		"driver case":                           {"services:\n  a:\n    image: x\n    deploy: {resources: {reservations: {devices: [{driver: NVIDIA, count: 1, capabilities: [utility]}]}}}\n", 1},
		"gpus list":                             {"services:\n  a:\n    image: x\n    gpus:\n      - driver: nvidia\n        count: 2\n", 1},
		"gpus empty":                            {"services:\n  a:\n    image: x\n    gpus: []\n", 0},
		"gpus null":                             {"services:\n  a:\n    image: x\n    gpus:\n", 0},
		"other vendor only":                     {"services:\n  a:\n    image: x\n    deploy: {resources: {reservations: {devices: [{driver: amd, capabilities: [tpu]}]}}}\n", 0},
		"no services":                           {"name: x\n", 0},
		"services not a map":                    {"services: [a]\n", 0},
		"syntax error":                          {"services:\n  a: [\n", 0},
		"devices and gpus in one service: once": {"services:\n  a:\n    image: x\n    gpus: all\n    deploy: {resources: {reservations: {devices: [{driver: nvidia, count: 1, capabilities: [gpu]}, {driver: nvidia, count: 1, capabilities: [gpu]}]}}}\n", 1},
		"anchor and merge":                      {"x-gpu: &gpu\n  deploy:\n    resources:\n      reservations:\n        devices:\n          - driver: nvidia\n            count: all\n            capabilities: [gpu]\nservices:\n  a:\n    <<: *gpu\n    image: x\n  b:\n    <<: *gpu\n    image: y\n", 2},
	}
	for name, c := range cases {
		if got := GPURequests(ctx, c.text); len(got) != c.n {
			t.Errorf("%s: %+v, want %d", name, got, c.n)
		}
	}
	if got := GPURequests(ctx, strings.Repeat("#", MaxInput+1)); got != nil {
		t.Fatalf("oversize: %+v", got)
	}
	// An alias bomb is refused by the tree checks, not expanded.
	bomb := "a: &a [x, x, x, x, x, x, x, x, x]\nb: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a]\nc: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b]\nd: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c]\nservices:\n  s:\n    image: x\n    gpus: *d\n"
	_ = GPURequests(ctx, bomb) // must return quickly whatever it finds
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_ = GPURequests(cancelled, b3GPUCompose)
}

// TestGPUComposeValidates: the GPU syntax loads, and lint flags neither the
// reservations as Swarm-only nor anything else.
func TestGPUComposeValidates(t *testing.T) {
	res := Validate(context.Background(), "gpu", "/opt/stacks/gpu", b3GPUCompose, "")
	if len(res.Errors) != 0 {
		t.Fatalf("errors %+v", res.Errors)
	}
	for _, w := range res.Warnings {
		t.Errorf("warning %+v", w)
	}
}

// b3BombDoc names one devices list of d entries (an alias each) from s
// services: s×d device entries from a small file.
func b3BombDoc(s, d int, device string) string {
	var b strings.Builder
	b.WriteString("x-g: &g {" + device + "}\nx-v: &v\n  image: a\n  deploy:\n    resources:\n      reservations:\n        devices:\n")
	for i := 0; i < d; i++ {
		b.WriteString("          - *g\n")
	}
	b.WriteString("services:\n")
	for i := 0; i < s; i++ {
		fmt.Fprintf(&b, "  s%d: *v\n", i)
	}
	return b.String()
}

// TestGPURequestsAliasBomb: a file under MaxInput whose services share one
// huge devices list by alias is answered quickly with bounded memory: at
// most MaxGPURequests results when the entries are GPU requests, nil when
// the walk budget runs out.
func TestGPURequestsAliasBomb(t *testing.T) {
	for _, c := range []struct {
		device string
		max    int
	}{
		{"driver: nvidia", MaxGPURequests},
		{"driver: amd, capabilities: [tpu, x, y, z]", 0},
	} {
		doc := b3BombDoc(40000, 110000, c.device)
		if len(doc) > MaxInput {
			t.Fatalf("payload %d bytes over MaxInput", len(doc))
		}
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		start := time.Now()
		got := GPURequests(context.Background(), doc)
		elapsed := time.Since(start)
		runtime.ReadMemStats(&after)
		if len(got) > c.max {
			t.Fatalf("%s: %d requests, want at most %d", c.device, len(got), c.max)
		}
		// Parsing 2 MB of YAML dominates and is slow under -race on CI
		// runners; the unbounded version took minutes and ~140 GB, so a
		// generous wall-clock limit still catches a regression. Memory and
		// the result count are the real checks.
		if elapsed > 20*time.Second {
			t.Fatalf("%s: took %v", c.device, elapsed)
		}
		if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 512<<20 {
			t.Fatalf("%s: allocated %d MiB", c.device, alloc>>20)
		}
	}
	// The walk alone (a small bomb, parse cost negligible) is milliseconds.
	doc := b3BombDoc(1000, 3000, "driver: amd")
	start := time.Now()
	if got := GPURequests(context.Background(), doc); got != nil {
		t.Fatalf("budget exhausted but got %d", len(got))
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("small bomb took %v", d)
	}
}
