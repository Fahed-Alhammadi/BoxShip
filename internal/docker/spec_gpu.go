package docker

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// GPU requests in the container spec (Milestone 5, Task B3.1).
//
// A GPU request is a HostConfig.DeviceRequest with the "nvidia" driver, or
// without a driver and with a capability set containing "gpu" (what
// `docker run --gpus` writes). Every other device request (another vendor,
// a CDI request) is never touched by the form.
//
// The form models exactly one GPU request without options and with one
// capability set of known names: all GPUs (Count -1), a number of GPUs
// (Count 1-64) or a list of devices (DeviceIDs). Anything else is "custom":
// shown read-only and kept exactly as it is.

// gpuDriver is the driver of the requests the form writes.
const gpuDriver = "nvidia"

// isGPURequest reports whether r is an NVIDIA GPU request.
func isGPURequest(r container.DeviceRequest) bool {
	switch r.Driver {
	case gpuDriver:
		return true
	case "":
		for _, set := range r.Capabilities {
			if slices.Contains(set, "gpu") {
				return true
			}
		}
	}
	return false
}

// gpuRequests returns h's GPU requests, in order.
func gpuRequests(h *container.HostConfig) []container.DeviceRequest {
	if h == nil {
		return nil
	}
	var out []container.DeviceRequest
	for _, r := range h.DeviceRequests {
		if isGPURequest(r) {
			out = append(out, r)
		}
	}
	return out
}

// validateGPU checks the structure of a GPU request (modes, count, device
// IDs, capabilities; see validate/gpu.go). Field names start with "gpu".
// Empty capabilities mean the defaults (validate.DefaultGPUCapabilities).
func validateGPU(g *GPUSpec) []FieldError {
	if g == nil {
		return nil
	}
	var errs []FieldError
	add := func(field, format string, args ...any) {
		errs = append(errs, FieldError{Field: field, Message: fmt.Sprintf(format, args...)})
	}
	if !validate.GPUMode(g.Mode) {
		add("gpu.mode", "GPU mode must be none, all, count or devices")
		return errs
	}
	modelled := g.Mode == validate.GPUModeAll || g.Mode == validate.GPUModeCount || g.Mode == validate.GPUModeDevices

	switch {
	case g.Mode == validate.GPUModeCount:
		if !validate.GPUCount(g.Count) {
			add("gpu.count", "number of GPUs must be 1-%d", validate.MaxGPUCount)
		}
	case g.Count != 0:
		add("gpu.count", "a number of GPUs applies only to the \"number of GPUs\" mode")
	}

	switch {
	case g.Mode == validate.GPUModeDevices:
		if i, err := validate.GPUDeviceIDs(g.DeviceIDs); err != nil {
			if i < 0 {
				add("gpu.deviceIds", "%s", err.Error())
			} else {
				add(fmt.Sprintf("gpu.deviceIds[%d]", i), "%s", err.Error())
			}
		}
	case len(g.DeviceIDs) > 0:
		add("gpu.deviceIds", "GPU devices apply only to the \"specific GPUs\" mode")
	}

	switch {
	case modelled && len(g.Capabilities) > 0:
		if err := validate.GPUCapabilities(g.Capabilities); err != nil {
			add("gpu.capabilities", "%s", err.Error())
		}
	case !modelled && len(g.Capabilities) > 0:
		add("gpu.capabilities", "capabilities apply only to a GPU request")
	}
	return errs
}

// validateGPUFor checks what depends on the base request: mode "custom" is
// accepted only when base has GPU requests the form cannot model (a client
// cannot invent it, e.g. on create where base is empty).
func validateGPUFor(g *GPUSpec, base CreateRequest) []FieldError {
	if g == nil || g.Mode != validate.GPUModeCustom {
		return nil
	}
	if cur := gpuOf(base.Host); cur == nil || cur.Mode != validate.GPUModeCustom {
		return []FieldError{{Field: "gpu.mode", Message: "a custom GPU request can only be kept, not set; choose all, a number or specific GPUs"}}
	}
	return nil
}

// applyGPU replaces the GPU requests of host (a copy of base's HostConfig)
// with g's. Device requests that are not GPU requests are always kept, in
// their place; "custom" keeps base's requests exactly, and so does a GPU
// spec equal to base's own (an edit that does not touch the GPU section).
func applyGPU(g *GPUSpec, base CreateRequest, host *container.HostConfig) {
	if g != nil && g.Mode == validate.GPUModeCustom {
		return // host is a clone of base: its requests are base's
	}
	cur := gpuOf(base.Host)
	if g != nil && g.Mode != validate.GPUModeNone && cur != nil && reflect.DeepEqual(*normalGPU(g), *cur) {
		return // unchanged: keep the request exactly (driver, order)
	}

	var repl *container.DeviceRequest
	if g != nil && g.Mode != validate.GPUModeNone {
		driver := gpuDriver
		if olds := gpuRequests(base.Host); len(olds) == 1 && cur != nil && cur.Mode != validate.GPUModeCustom {
			driver = olds[0].Driver // a modelled request keeps its driver ("" from docker run --gpus)
		}
		n := normalGPU(g)
		r := container.DeviceRequest{Driver: driver, Capabilities: [][]string{slices.Clone(n.Capabilities)}}
		switch n.Mode {
		case validate.GPUModeAll:
			r.Count = -1
		case validate.GPUModeCount:
			r.Count = n.Count
		case validate.GPUModeDevices:
			r.DeviceIDs = slices.Clone(n.DeviceIDs)
		}
		repl = &r
	}

	var out []container.DeviceRequest
	placed := false
	for _, r := range host.DeviceRequests {
		if !isGPURequest(r) {
			out = append(out, r)
			continue
		}
		if repl != nil && !placed { // the new request takes the first GPU request's place
			out = append(out, *repl)
			placed = true
		}
	}
	if repl != nil && !placed {
		out = append(out, *repl)
	}
	host.DeviceRequests = out
}

// normalGPU returns g with the default capabilities filled in.
func normalGPU(g *GPUSpec) *GPUSpec {
	n := *g
	if len(n.Capabilities) == 0 {
		n.Capabilities = slices.Clone(validate.DefaultGPUCapabilities)
	}
	return &n
}

// gpuOf returns the form model of h's GPU requests, nil when there are
// none.
func gpuOf(h *container.HostConfig) *GPUSpec {
	reqs := gpuRequests(h)
	if len(reqs) == 0 {
		return nil
	}
	custom := &GPUSpec{Mode: validate.GPUModeCustom}
	if len(reqs) > 1 {
		return custom
	}
	r := reqs[0]
	if len(r.Options) > 0 || len(r.Capabilities) != 1 || validate.GPUCapabilities(r.Capabilities[0]) != nil {
		return custom
	}
	caps := slices.Clone(r.Capabilities[0])
	switch {
	case r.Count == -1 && len(r.DeviceIDs) == 0:
		return &GPUSpec{Mode: validate.GPUModeAll, Capabilities: caps}
	case r.Count > 0 && len(r.DeviceIDs) == 0 && validate.GPUCount(r.Count):
		return &GPUSpec{Mode: validate.GPUModeCount, Count: r.Count, Capabilities: caps}
	case r.Count == 0 && len(r.DeviceIDs) > 0:
		if _, err := validate.GPUDeviceIDs(r.DeviceIDs); err != nil {
			return custom
		}
		return &GPUSpec{Mode: validate.GPUModeDevices, DeviceIDs: slices.Clone(r.DeviceIDs), Capabilities: caps}
	}
	return custom
}
