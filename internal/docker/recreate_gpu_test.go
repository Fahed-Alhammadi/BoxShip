package docker_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

func b3RecreateFake(t *testing.T, reqs []container.DeviceRequest) *dockertest.FakeAPI {
	t.Helper()
	return newRecreateFake(t, "running", func(req *docker.CreateRequest, _ *dockertest.Container) {
		req.Host.DeviceRequests = reqs
	})
}

func b3Recreate(t *testing.T, f *dockertest.FakeAPI, spec docker.ContainerSpec) []container.DeviceRequest {
	t.Helper()
	newID, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := f.Container(newID)
	if !ok {
		t.Fatal("new container missing")
	}
	return c.Req.Host.DeviceRequests
}

// TestRecreateKeepsGPURequests: an edit that does not touch the GPU
// section keeps DeviceRequests exactly (modelled and custom).
func TestRecreateKeepsGPURequests(t *testing.T) {
	for name, reqs := range map[string][]container.DeviceRequest{
		"modelled": {{Driver: "nvidia", DeviceIDs: []string{b3UUID}, Capabilities: [][]string{{"gpu", "compute"}}}, b3OtherRequest()},
		"custom": {
			{Driver: "nvidia", Count: 1, Capabilities: [][]string{{"gpu"}}, Options: map[string]string{"k": "v"}},
			b3OtherRequest(),
		},
		"docker run --gpus": {{Count: -1, Capabilities: [][]string{{"gpu"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			f := b3RecreateFake(t, reqs)
			spec := currentSpec(t, f)
			spec.Resources.MemoryBytes = 512 << 20
			if got := b3Recreate(t, f, spec); !reflect.DeepEqual(got, reqs) {
				t.Fatalf("device requests %+v, want %+v", got, reqs)
			}
		})
	}
}

// TestRecreateWithNewImageKeepsGPU is the Milestone 6 update path: the
// same function with only the image changed.
func TestRecreateWithNewImageKeepsGPU(t *testing.T) {
	reqs := []container.DeviceRequest{{Driver: "nvidia", Count: -1, Capabilities: [][]string{{"gpu", "utility"}}}}
	f := b3RecreateFake(t, reqs)
	spec := currentSpec(t, f)
	spec.Image = "nginx:1.27"
	if got := b3Recreate(t, f, spec); !reflect.DeepEqual(got, reqs) {
		t.Fatalf("device requests after an image update: %+v", got)
	}
}

func TestRecreateChangesGPU(t *testing.T) {
	reqs := []container.DeviceRequest{{Driver: "nvidia", Count: -1, Capabilities: [][]string{{"gpu"}}}, b3OtherRequest()}
	f := b3RecreateFake(t, reqs)
	spec := currentSpec(t, f)
	spec.GPU = &docker.GPUSpec{Mode: "count", Count: 1, Capabilities: []string{"gpu", "utility"}}
	want := []container.DeviceRequest{{Driver: "nvidia", Count: 1, Capabilities: [][]string{{"gpu", "utility"}}}, b3OtherRequest()}
	if got := b3Recreate(t, f, spec); !reflect.DeepEqual(got, want) {
		t.Fatalf("edit to count 1: %+v", got)
	}

	// Removing the GPU keeps the other vendor's request.
	f = b3RecreateFake(t, reqs)
	spec = currentSpec(t, f)
	spec.GPU = nil
	if got := b3Recreate(t, f, spec); !reflect.DeepEqual(got, []container.DeviceRequest{b3OtherRequest()}) {
		t.Fatalf("GPU removed: %+v", got)
	}
}

// TestRecreateRefusesInventedCustom: "custom" for a container without
// custom requests is refused before anything is touched.
func TestRecreateRefusesInventedCustom(t *testing.T) {
	f := b3RecreateFake(t, nil)
	spec := currentSpec(t, f)
	spec.GPU = &docker.GPUSpec{Mode: "custom"}
	_, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{})
	if !errors.Is(err, docker.ErrInvalid) {
		t.Fatalf("err %v", err)
	}
	if ls := lifecycle(f); len(ls) != 0 {
		t.Fatalf("touched the container: %v", ls)
	}
}
