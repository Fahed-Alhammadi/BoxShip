package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

const (
	readingsImage = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	readingsLine  = "0, GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6, 37, 61, 1024, 24576, 182.45, [N/A]\n"
)

// readingsFake is an engine with the NVIDIA runtime, BoxShip's own
// container and a helper that prints out.
func readingsFake(out string) (*dockertest.FakeAPI, hosts.Host) {
	f := &dockertest.FakeAPI{InfoResult: docker.HostInfo{Runtimes: []string{"nvidia", "runc"}}}
	f.AddImage(dockertest.Image{ID: readingsImage, RepoTags: []string{"boxship:dev"}})
	id := f.AddContainer(dockertest.Container{Name: "boxship", ImageID: readingsImage, Image: "boxship:dev"})
	f.HelperOutput = map[string][]byte{"": []byte(out)}
	h := b3Local
	h.SelfContainerID = id
	return f, h
}

func TestGPUReadings(t *testing.T) {
	ctx := context.Background()
	clock := &b3Clock{t: time.Unix(1_800_000_000, 0)}
	s := b3Server(nil, clock)
	f, h := readingsFake(readingsLine)

	got := s.gpuReadings(ctx, h, f)
	if got.Note != "" || got.At != 1_800_000_000 || len(got.Readings) != 1 {
		t.Fatalf("%+v", got)
	}
	r := got.Readings[0]
	if r.Load == nil || *r.Load != 37 || r.Temperature == nil || *r.Temperature != 61 || r.Fan != nil {
		t.Fatalf("reading %+v", r)
	}
	// What a GPU does not report is null in the answer, never 0.
	b, _ := json.Marshal(got)
	if !strings.Contains(string(b), `"fan":null`) || !strings.Contains(string(b), `"load":37`) {
		t.Fatalf("json %s", b)
	}

	// Cached for a few seconds: one helper for many askers.
	clock.add(gpuReadingsTTL - time.Second)
	s.gpuReadings(ctx, h, f)
	if n := f.Calls("CreateContainer"); n != 1 {
		t.Fatalf("helpers started within the cache time: %d", n)
	}
	clock.add(2 * time.Second)
	if got := s.gpuReadings(ctx, h, f); got.At != clock.now().Unix() || f.Calls("CreateContainer") != 2 {
		t.Fatalf("not read again: %+v, %d helpers", got, f.Calls("CreateContainer"))
	}
	// No helper is left on the engine.
	for _, id := range f.ContainerIDs() {
		if c, _ := f.Container(id); c.Labels[docker.HelperLabel] != "" {
			t.Fatalf("helper left behind: %s", id)
		}
	}
}

func TestGPUReadingsNotes(t *testing.T) {
	ctx := context.Background()
	f, h := readingsFake(readingsLine)

	// Offline host.
	if got := b3Server(nil, nil).gpuReadings(ctx, h, nil); got.Note != gpuNoteOffline || got.Readings == nil || got.At != 0 {
		t.Fatalf("offline: %+v", got)
	}
	// Docker cannot give a container a GPU: no helper is tried.
	plain := &dockertest.FakeAPI{InfoResult: docker.HostInfo{Runtimes: []string{"runc"}}}
	if got := b3Server(nil, nil).gpuReadings(ctx, h, plain); got.Note != gpuNoteNoAccess || plain.Calls("CreateContainer") != 0 {
		t.Fatalf("no runtime: %+v", got)
	}
	// BoxShip is not in a container there.
	bare := h
	bare.SelfContainerID = ""
	if got := b3Server(nil, nil).gpuReadings(ctx, bare, f); got.Note != gpuNoteNoContainer || f.Calls("CreateContainer") != 0 {
		t.Fatalf("no container: %+v", got)
	}
	// An image without glibc (an agent before 1.11): nvidia-smi cannot start.
	f.Errs = map[string]error{"ContainerAction:start": errors.New(`exec: "/usr/bin/nvidia-smi": no such file or directory`)}
	if got := b3Server(nil, nil).gpuReadings(ctx, h, f); got.Note != gpuNoteNoSMI || len(got.Readings) != 0 {
		t.Fatalf("old image: %+v", got)
	}
	// A start error shows its cause, not the engine's long lead-in.
	f, h = readingsFake(readingsLine)
	f.Errs = map[string]error{"ContainerAction:start": errors.New("Error response from daemon: failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: error running createContainer hook #3: exit status 2, stdout: , stderr: runtime/cgo: pthread_create failed: Resource temporarily unavailable\nSIGABRT: abort")}
	if got := b3Server(nil, nil).gpuReadings(ctx, h, f); !strings.Contains(got.Note, "pthread_create failed") || strings.Contains(got.Note, "shim task") {
		t.Fatalf("start error: %q", got.Note)
	}
	// nvidia-smi failed: its text is shown, cleaned.
	f, h = readingsFake("NVIDIA-SMI has failed‮\x1b[0m")
	f.HelperExit = 9
	got := b3Server(nil, nil).gpuReadings(ctx, h, f)
	if !strings.Contains(got.Note, "NVIDIA-SMI has failed") || strings.ContainsAny(got.Note, "‮\x1b") {
		t.Fatalf("failed: %q", got.Note)
	}
	// A wrong answer is refused whole.
	f, h = readingsFake("0, GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6, 400, 61, 1, 2, 3, 4\n")
	if got := b3Server(nil, nil).gpuReadings(ctx, h, f); got.Note == "" || len(got.Readings) != 0 {
		t.Fatalf("bad answer: %+v", got)
	}
}

func TestGPUReadingsErrorCachedBriefly(t *testing.T) {
	ctx := context.Background()
	clock := &b3Clock{t: time.Unix(1_800_000_000, 0)}
	s := b3Server(nil, clock)
	f, h := readingsFake(readingsLine)
	f.Errs = map[string]error{"ContainerAction:start": errors.New("boom")}
	if got := s.gpuReadings(ctx, h, f); got.Note == "" {
		t.Fatal("no note")
	}
	f.Errs = nil
	clock.add(gpuReadingsErrorTTL - time.Second)
	if got := s.gpuReadings(ctx, h, f); got.Note == "" {
		t.Fatal("a failed read was repeated at once")
	}
	clock.add(2 * time.Second)
	if got := s.gpuReadings(ctx, h, f); got.Note != "" || len(got.Readings) != 1 {
		t.Fatalf("not retried: %+v", got)
	}
}
