package docker_test

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

const b3UUID = "GPU-2f5d3c4e-8a1b-4c2d-9e3f-0a1b2c3d4e5f"

// b3OtherRequest is a device request that is not a GPU request (another
// vendor's CDI device): every GPU change must keep it.
func b3OtherRequest() container.DeviceRequest {
	return container.DeviceRequest{Driver: "cdi", DeviceIDs: []string{"vendor.com/device=0"}}
}

func b3Base(reqs ...container.DeviceRequest) docker.CreateRequest {
	return docker.CreateRequest{Config: &container.Config{Image: "cuda"}, Host: &container.HostConfig{DeviceRequests: reqs}}
}

func TestGPURoundTrip(t *testing.T) {
	cases := []struct {
		name string
		gpu  *docker.GPUSpec
		want []container.DeviceRequest // the GPU request Apply writes
	}{
		{"none", nil, nil},
		{"all", &docker.GPUSpec{Mode: "all", Capabilities: []string{"gpu", "utility", "compute"}},
			[]container.DeviceRequest{{Driver: "nvidia", Count: -1, Capabilities: [][]string{{"gpu", "utility", "compute"}}}}},
		{"count", &docker.GPUSpec{Mode: "count", Count: 2, Capabilities: []string{"gpu"}},
			[]container.DeviceRequest{{Driver: "nvidia", Count: 2, Capabilities: [][]string{{"gpu"}}}}},
		{"devices", &docker.GPUSpec{Mode: "devices", DeviceIDs: []string{b3UUID, "1"}, Capabilities: []string{"gpu", "video"}},
			[]container.DeviceRequest{{Driver: "nvidia", DeviceIDs: []string{b3UUID, "1"}, Capabilities: [][]string{{"gpu", "video"}}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, start := range [][]container.DeviceRequest{
				nil,
				{b3OtherRequest()},
				{{Driver: "nvidia", Count: 1, Capabilities: [][]string{{"gpu"}}}, b3OtherRequest()},
			} {
				spec := validSpec()
				spec.GPU = c.gpu
				if errs := spec.ValidateFor(b3Base(start...)); errs != nil {
					t.Fatalf("valid spec refused: %v", errs)
				}
				req := spec.Apply(b3Base(start...))
				var gpu, other []container.DeviceRequest
				for _, r := range req.Host.DeviceRequests {
					if r.Driver == "cdi" {
						other = append(other, r)
					} else {
						gpu = append(gpu, r)
					}
				}
				if !reflect.DeepEqual(gpu, c.want) {
					t.Fatalf("start %+v: GPU requests %+v, want %+v", start, gpu, c.want)
				}
				hadOther := len(start) > 0 && start[len(start)-1].Driver == "cdi"
				if hadOther && !reflect.DeepEqual(other, []container.DeviceRequest{b3OtherRequest()}) {
					t.Fatalf("non-GPU request changed: %+v", other)
				}
				if !hadOther && other != nil {
					t.Fatalf("invented requests: %+v", other)
				}
				if got := docker.SpecOf(req).GPU; !reflect.DeepEqual(got, c.gpu) {
					t.Fatalf("round trip %+v, want %+v", got, c.gpu)
				}
			}
		})
	}
}

func TestGPUOf(t *testing.T) {
	nv := func(r container.DeviceRequest) container.DeviceRequest {
		if r.Driver == "" {
			r.Driver = "nvidia"
		}
		return r
	}
	cases := []struct {
		name string
		reqs []container.DeviceRequest
		want *docker.GPUSpec
	}{
		{"none", nil, nil},
		{"only another vendor", []container.DeviceRequest{b3OtherRequest()}, nil},
		// Only NVIDIA requests (or driver-less ones asking for "gpu", as
		// docker run --gpus makes) are GPU requests; others are kept as is.
		{"another driver with the gpu capability", []container.DeviceRequest{{Driver: "amd", Count: -1, Capabilities: [][]string{{"gpu"}}}}, nil},
		{"docker run --gpus all (no driver)", []container.DeviceRequest{{Count: -1, Capabilities: [][]string{{"gpu"}}}},
			&docker.GPUSpec{Mode: "all", Capabilities: []string{"gpu"}}},
		{"all", []container.DeviceRequest{nv(container.DeviceRequest{Count: -1, Capabilities: [][]string{{"gpu", "utility"}}})},
			&docker.GPUSpec{Mode: "all", Capabilities: []string{"gpu", "utility"}}},
		{"count", []container.DeviceRequest{nv(container.DeviceRequest{Count: 3, Capabilities: [][]string{{"gpu"}}})},
			&docker.GPUSpec{Mode: "count", Count: 3, Capabilities: []string{"gpu"}}},
		{"devices", []container.DeviceRequest{nv(container.DeviceRequest{DeviceIDs: []string{"0", "1"}, Capabilities: [][]string{{"gpu"}}})},
			&docker.GPUSpec{Mode: "devices", DeviceIDs: []string{"0", "1"}, Capabilities: []string{"gpu"}}},
		{"nvidia driver without capabilities", []container.DeviceRequest{{Driver: "nvidia", Count: -1}}, &docker.GPUSpec{Mode: "custom"}},
		{"options", []container.DeviceRequest{nv(container.DeviceRequest{Count: -1, Capabilities: [][]string{{"gpu"}}, Options: map[string]string{"a": "b"}})},
			&docker.GPUSpec{Mode: "custom"}},
		{"two GPU requests", []container.DeviceRequest{
			nv(container.DeviceRequest{DeviceIDs: []string{"0"}, Capabilities: [][]string{{"gpu"}}}),
			nv(container.DeviceRequest{DeviceIDs: []string{"1"}, Capabilities: [][]string{{"gpu"}}})}, &docker.GPUSpec{Mode: "custom"}},
		{"several capability sets", []container.DeviceRequest{nv(container.DeviceRequest{Count: -1, Capabilities: [][]string{{"gpu"}, {"gpu", "video"}}})},
			&docker.GPUSpec{Mode: "custom"}},
		{"unknown capability", []container.DeviceRequest{nv(container.DeviceRequest{Count: -1, Capabilities: [][]string{{"gpu", "nvswitch"}}})},
			&docker.GPUSpec{Mode: "custom"}},
		{"count and IDs", []container.DeviceRequest{nv(container.DeviceRequest{Count: 1, DeviceIDs: []string{"0"}, Capabilities: [][]string{{"gpu"}}})},
			&docker.GPUSpec{Mode: "custom"}},
		{"count zero without IDs", []container.DeviceRequest{nv(container.DeviceRequest{Capabilities: [][]string{{"gpu"}}})},
			&docker.GPUSpec{Mode: "custom"}},
		{"count above the form's limit", []container.DeviceRequest{nv(container.DeviceRequest{Count: 65, Capabilities: [][]string{{"gpu"}}})},
			&docker.GPUSpec{Mode: "custom"}},
		{"odd device ID", []container.DeviceRequest{nv(container.DeviceRequest{DeviceIDs: []string{"../0"}, Capabilities: [][]string{{"gpu"}}})},
			&docker.GPUSpec{Mode: "custom"}},
		{"GPU request next to another vendor", []container.DeviceRequest{b3OtherRequest(), nv(container.DeviceRequest{Count: -1, Capabilities: [][]string{{"gpu"}}})},
			&docker.GPUSpec{Mode: "all", Capabilities: []string{"gpu"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := docker.SpecOf(b3Base(c.reqs...)).GPU
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("gpuOf = %+v, want %+v", got, c.want)
			}
		})
	}
}

// TestGPUCustomKeptExactly: requests the form cannot show stay byte for
// byte, also with every other field edited.
func TestGPUCustomKeptExactly(t *testing.T) {
	reqs := []container.DeviceRequest{
		{Driver: "nvidia", DeviceIDs: []string{"0"}, Capabilities: [][]string{{"gpu"}}, Options: map[string]string{"x": "y"}},
		b3OtherRequest(),
		{Driver: "nvidia", Count: 1, Capabilities: [][]string{{"gpu", "compute"}, {"gpu", "video"}}},
	}
	base := b3Base(reqs...)
	before, _ := json.Marshal(base.Host.DeviceRequests)
	spec := docker.SpecOf(base)
	if spec.GPU == nil || spec.GPU.Mode != "custom" {
		t.Fatalf("not custom: %+v", spec.GPU)
	}
	spec.Resources.MemoryBytes = 1 << 30
	spec.Image = "cuda:12"
	if errs := spec.ValidateFor(base); errs != nil {
		t.Fatalf("custom refused for its own container: %v", errs)
	}
	after, _ := json.Marshal(spec.Apply(base).Host.DeviceRequests)
	if string(before) != string(after) {
		t.Fatalf("custom changed:\n%s\n%s", before, after)
	}
	if again, _ := json.Marshal(base.Host.DeviceRequests); string(again) != string(before) {
		t.Fatal("Apply modified the base")
	}

	// Switching a custom container to a form mode replaces only the GPU requests.
	spec.GPU = &docker.GPUSpec{Mode: "count", Count: 1, Capabilities: []string{"gpu"}}
	got := spec.Apply(base).Host.DeviceRequests
	want := []container.DeviceRequest{{Driver: "nvidia", Count: 1, Capabilities: [][]string{{"gpu"}}}, b3OtherRequest()}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("custom → count: %+v", got)
	}
	// And "none" removes them, keeping the other vendor's.
	spec.GPU = nil
	if got := spec.Apply(base).Host.DeviceRequests; !reflect.DeepEqual(got, []container.DeviceRequest{b3OtherRequest()}) {
		t.Fatalf("custom → none: %+v", got)
	}
	spec.GPU = &docker.GPUSpec{Mode: ""}
	if got := spec.Apply(base).Host.DeviceRequests; !reflect.DeepEqual(got, []container.DeviceRequest{b3OtherRequest()}) {
		t.Fatalf("custom → mode \"\": %+v", got)
	}
}

// TestGPUUnchangedKeepsDriver: an unchanged modelled request (here one made
// by docker run --gpus, without a driver) is kept as it is, and a changed
// one keeps its driver.
func TestGPUUnchangedKeepsDriver(t *testing.T) {
	base := b3Base(container.DeviceRequest{Count: -1, Capabilities: [][]string{{"gpu"}}})
	spec := docker.SpecOf(base)
	if got := spec.Apply(base).Host.DeviceRequests; !reflect.DeepEqual(got, base.Host.DeviceRequests) {
		t.Fatalf("unchanged: %+v", got)
	}
	spec.GPU.Capabilities = []string{"gpu", "utility"}
	want := []container.DeviceRequest{{Count: -1, Capabilities: [][]string{{"gpu", "utility"}}}}
	if got := spec.Apply(base).Host.DeviceRequests; !reflect.DeepEqual(got, want) {
		t.Fatalf("changed: %+v", got)
	}
}

func TestGPUDefaultCapabilities(t *testing.T) {
	spec := validSpec()
	spec.GPU = &docker.GPUSpec{Mode: "all"}
	if errs := spec.Validate(); errs != nil {
		t.Fatal(errs)
	}
	got := spec.Apply(b3Base()).Host.DeviceRequests
	want := []container.DeviceRequest{{Driver: "nvidia", Count: -1, Capabilities: [][]string{{"gpu", "utility", "compute"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestGPUValidate(t *testing.T) {
	ids := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = strconv.Itoa(i)
		}
		return out
	}
	cases := []struct {
		name  string
		gpu   docker.GPUSpec
		field string // "" = valid
	}{
		{"none", docker.GPUSpec{}, ""},
		{"none with a count", docker.GPUSpec{Count: 1}, "gpu.count"},
		{"none with devices", docker.GPUSpec{DeviceIDs: []string{"0"}}, "gpu.deviceIds"},
		{"none with capabilities", docker.GPUSpec{Capabilities: []string{"gpu"}}, "gpu.capabilities"},
		{"unknown mode", docker.GPUSpec{Mode: "some"}, "gpu.mode"},
		{"all", docker.GPUSpec{Mode: "all", Capabilities: []string{"gpu", "compute"}}, ""},
		{"all with count", docker.GPUSpec{Mode: "all", Count: 2}, "gpu.count"},
		{"all with devices", docker.GPUSpec{Mode: "all", DeviceIDs: []string{"0"}}, "gpu.deviceIds"},
		{"count 1", docker.GPUSpec{Mode: "count", Count: 1}, ""},
		{"count 64", docker.GPUSpec{Mode: "count", Count: 64}, ""},
		{"count 0", docker.GPUSpec{Mode: "count"}, "gpu.count"},
		{"count 65", docker.GPUSpec{Mode: "count", Count: 65}, "gpu.count"},
		{"count -1", docker.GPUSpec{Mode: "count", Count: -1}, "gpu.count"},
		{"count with devices", docker.GPUSpec{Mode: "count", Count: 1, DeviceIDs: []string{"0"}}, "gpu.deviceIds"},
		{"devices", docker.GPUSpec{Mode: "devices", DeviceIDs: []string{"0", b3UUID, "MIG-" + b3UUID[4:] + "/1/2"}}, ""},
		{"devices empty", docker.GPUSpec{Mode: "devices"}, "gpu.deviceIds"},
		{"devices traversal", docker.GPUSpec{Mode: "devices", DeviceIDs: []string{"0", "../0"}}, "gpu.deviceIds[1]"},
		{"devices duplicate", docker.GPUSpec{Mode: "devices", DeviceIDs: []string{"0", "0"}}, "gpu.deviceIds[1]"},
		{"devices 17", docker.GPUSpec{Mode: "devices", DeviceIDs: ids(17)}, "gpu.deviceIds"},
		{"devices 16", docker.GPUSpec{Mode: "devices", DeviceIDs: ids(16)}, ""},
		{"devices with count", docker.GPUSpec{Mode: "devices", Count: 1, DeviceIDs: []string{"0"}}, "gpu.count"},
		{"capabilities without gpu", docker.GPUSpec{Mode: "all", Capabilities: []string{"compute"}}, "gpu.capabilities"},
		{"unknown capability", docker.GPUSpec{Mode: "all", Capabilities: []string{"gpu", "root"}}, "gpu.capabilities"},
		{"duplicate capability", docker.GPUSpec{Mode: "all", Capabilities: []string{"gpu", "gpu"}}, "gpu.capabilities"},
		{"custom (structure)", docker.GPUSpec{Mode: "custom"}, ""},
		{"custom with fields", docker.GPUSpec{Mode: "custom", Count: 1}, "gpu.count"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spec := validSpec()
			g := c.gpu
			spec.GPU = &g
			errs := spec.Validate()
			if c.field == "" {
				if errs != nil {
					t.Fatalf("refused: %v", errs)
				}
				return
			}
			if len(errs) == 0 || errs[0].Field != c.field {
				t.Fatalf("errors %v, want field %s", errs, c.field)
			}
		})
	}
}

// TestGPUCustomOnlyForItsContainer: a client cannot invent "custom" on
// create, nor on a container whose GPU request the form models.
func TestGPUCustomOnlyForItsContainer(t *testing.T) {
	spec := validSpec()
	spec.GPU = &docker.GPUSpec{Mode: "custom"}
	for name, base := range map[string]docker.CreateRequest{
		"create":         {},
		"no GPU":         b3Base(),
		"other vendor":   b3Base(b3OtherRequest()),
		"modelled GPU":   b3Base(container.DeviceRequest{Driver: "nvidia", Count: -1, Capabilities: [][]string{{"gpu"}}}),
		"nil HostConfig": {Config: &container.Config{}},
	} {
		errs := spec.ValidateFor(base)
		if len(errs) != 1 || errs[0].Field != "gpu.mode" {
			t.Errorf("%s: %v", name, errs)
		}
	}
	if errs := spec.ValidateFor(b3Base(container.DeviceRequest{Driver: "nvidia", Count: -1, Options: map[string]string{"a": "b"}, Capabilities: [][]string{{"gpu"}}})); errs != nil {
		t.Fatalf("custom container: %v", errs)
	}
}
