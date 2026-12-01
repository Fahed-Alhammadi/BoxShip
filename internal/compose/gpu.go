package compose

import (
	"context"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// CodeGPUUnavailable is the warning for a GPU request on a host that
// reports no NVIDIA GPU support (added by the server, which knows the
// host; Milestone 5).
const CodeGPUUnavailable = "gpu-unavailable"

// GPURequest is one GPU request of a compose file, at the 1-based line and
// column of the device entry or of the gpus key.
type GPURequest struct {
	Service string
	Line    int
	Column  int
}

// MaxGPURequests caps the requests GPURequests returns (one per service).
const MaxGPURequests = 100

// GPURequests lists the NVIDIA GPU requests of a compose file, read from
// the text (no interpolation): for each service, its first
// deploy.resources.reservations.devices entry whose driver is "nvidia",
// whose capabilities contain "gpu" or whose device_ids name nvidia.com/gpu
// CDI devices, or else its gpus key (newer compose: "gpus: all" or a list).
// At most one request per service and MaxGPURequests in all, services in
// file order. Every service, device entry and scalar looked at is paid from
// the tree's visit budget (aliases make a small file name the same devices
// list for many services), so an exhausted budget, a cancelled context or a
// file that does not parse gives nil (Validate reports its errors).
func GPURequests(ctx context.Context, composeText string) []GPURequest {
	if len(composeText) > MaxInput {
		return nil
	}
	t, is := parseTree(ctx, composeText)
	if is != nil {
		return nil
	}
	_, services := t.get(t.root(), "services")
	var out []GPURequest
	for _, sp := range t.pairs(services) {
		if len(out) >= MaxGPURequests || !t.spend(1) {
			break
		}
		svc := resolve(sp.value)
		if svc == nil || svc.Kind != yaml.MappingNode {
			continue
		}
		if r, ok := t.serviceGPU(sp.key.Value, svc); ok {
			out = append(out, r)
		}
	}
	if t.err != nil {
		return nil
	}
	return out
}

// serviceGPU returns a service's first GPU request.
func (t *tree) serviceGPU(name string, svc *yaml.Node) (GPURequest, bool) {
	devices := svc
	for _, key := range []string{"deploy", "resources", "reservations", "devices"} {
		_, devices = t.get(devices, key)
	}
	if devices != nil && devices.Kind == yaml.SequenceNode {
		for _, item := range devices.Content {
			if !t.spend(1) {
				return GPURequest{}, false
			}
			if d := resolve(item); d != nil && t.isGPUDevice(d) {
				return GPURequest{Service: name, Line: item.Line, Column: item.Column}, true
			}
			if t.err != nil {
				return GPURequest{}, false
			}
		}
	}
	if k, v := t.get(svc, "gpus"); k != nil && !emptyNode(v) {
		return GPURequest{Service: name, Line: k.Line, Column: k.Column}, true
	}
	return GPURequest{}, false
}

// isGPUDevice reports whether a device reservation asks for NVIDIA GPUs.
func (t *tree) isGPUDevice(d *yaml.Node) bool {
	if d.Kind != yaml.MappingNode {
		return false
	}
	if _, v := t.get(d, "driver"); v != nil && v.Kind == yaml.ScalarNode && strings.EqualFold(strings.TrimSpace(v.Value), "nvidia") {
		return true
	}
	if _, v := t.get(d, "capabilities"); slices.Contains(t.scalars(v), "gpu") {
		return true
	}
	_, v := t.get(d, "device_ids")
	return slices.ContainsFunc(t.scalars(v), func(id string) bool { return strings.HasPrefix(id, "nvidia.com/gpu") })
}

// scalars returns the scalar items of a sequence node, each paid from the
// visit budget.
func (t *tree) scalars(n *yaml.Node) []string {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	var out []string
	for _, c := range n.Content {
		if !t.spend(1) {
			return out
		}
		if c = resolve(c); c != nil && c.Kind == yaml.ScalarNode {
			out = append(out, c.Value)
		}
	}
	return out
}

// emptyNode: null, an empty string, list or mapping.
func emptyNode(n *yaml.Node) bool {
	switch {
	case n == nil:
		return true
	case n.Kind == yaml.ScalarNode:
		return n.Tag == "!!null" || strings.TrimSpace(n.Value) == ""
	case n.Kind == yaml.SequenceNode || n.Kind == yaml.MappingNode:
		return len(n.Content) == 0
	}
	return false
}
