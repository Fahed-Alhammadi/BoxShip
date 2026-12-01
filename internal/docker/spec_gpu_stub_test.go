package docker_test

// Phase A tests of the GPU field with the stubs of spec_gpu.go: a spec
// without GPU behaves exactly as in Milestone 4, and device requests set
// outside BoxShip survive an edit. They must keep passing once Area
// B3 implements the real GPU functions (nothing here depends on the stubs
// refusing a GPU request).

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

func TestSpecWithoutGPUUnchanged(t *testing.T) {
	spec := validSpec()
	b, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"gpu"`) {
		t.Fatalf("nil GPU serialised: %s", b)
	}
	if errs := spec.Validate(); errs != nil {
		t.Fatalf("valid spec refused: %v", errs)
	}
	if errs := spec.ValidateFor(docker.CreateRequest{}); errs != nil {
		t.Fatalf("ValidateFor: %v", errs)
	}
	base := docker.CreateRequest{Config: &container.Config{}, Host: &container.HostConfig{}}
	req := spec.Apply(base)
	if req.Host.DeviceRequests != nil {
		t.Fatalf("device requests from a spec without GPU: %+v", req.Host.DeviceRequests)
	}
	if got := docker.SpecOf(req); got.GPU != nil || !reflect.DeepEqual(got, docker.SpecOf(validSpec().Apply(base))) {
		t.Fatalf("round trip %+v", got)
	}
	// An old client's JSON (no "gpu" key) decodes to a nil GPU.
	var old docker.ContainerSpec
	if err := json.Unmarshal([]byte(`{"image":"nginx","name":"web"}`), &old); err != nil || old.GPU != nil {
		t.Fatalf("old JSON: %+v %v", old, err)
	}
}

func TestRecreateKeepsDeviceRequestsWithStub(t *testing.T) {
	requests := []container.DeviceRequest{
		{Driver: "nvidia", Count: -1, Capabilities: [][]string{{"gpu", "utility"}}},
		{Driver: "cdi", DeviceIDs: []string{"vendor.com/device=0"}},
	}
	f := newRecreateFake(t, "running", func(req *docker.CreateRequest, _ *dockertest.Container) {
		req.Host.DeviceRequests = requests
	})
	spec := currentSpec(t, f)
	spec.Resources.MemoryBytes = 256 << 20 // edit something else
	newID, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := f.Container(newID)
	if !ok {
		t.Fatal("new container missing")
	}
	got := slices.Clone(c.Req.Host.DeviceRequests)
	slices.SortFunc(got, func(a, b container.DeviceRequest) int { return strings.Compare(b.Driver, a.Driver) })
	if !reflect.DeepEqual(got, requests) { // order of the requests does not matter
		t.Fatalf("device requests after recreate: %+v", c.Req.Host.DeviceRequests)
	}
	if c.Req.Host.Memory != 256<<20 {
		t.Fatalf("edit not applied: %d", c.Req.Host.Memory)
	}
}
