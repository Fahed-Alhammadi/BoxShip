package validate

import (
	"errors"
	"fmt"
	"regexp"
)

// GPU request modes of the container form (ContainerSpec.GPU.Mode).
const (
	GPUModeNone    = ""
	GPUModeAll     = "all"
	GPUModeCount   = "count"
	GPUModeDevices = "devices"
	GPUModeCustom  = "custom" // set outside BoxShip; kept as is
)

// GPU request limits.
const (
	MaxGPUCount     = 64
	MaxGPUDeviceIDs = 16
)

// GPUCapabilityNames are the NVIDIA driver capabilities a request may name.
var GPUCapabilityNames = []string{"gpu", "utility", "compute", "graphics", "video", "display", "compat32"}

// DefaultGPUCapabilities are ticked in the form for a new GPU request.
var DefaultGPUCapabilities = []string{"gpu", "utility", "compute"}

var (
	reGPUIndex = regexp.MustCompile(`^[0-9]{1,2}$`)
	reGPUUUID  = regexp.MustCompile(`^GPU-[0-9a-fA-F-]{36}$`)
	reMIGID    = regexp.MustCompile(`^MIG-[0-9A-Za-z/-]{1,64}$`)
)

// GPUMode: one of the GPUMode* constants.
func GPUMode(s string) bool {
	switch s {
	case GPUModeNone, GPUModeAll, GPUModeCount, GPUModeDevices, GPUModeCustom:
		return true
	}
	return false
}

// GPUCount: the number of GPUs for mode "count", 1-64.
func GPUCount(n int) bool { return n >= 1 && n <= MaxGPUCount }

// GPUDeviceID: a GPU index ("0"), a GPU UUID ("GPU-…") or a MIG device
// ("MIG-…").
func GPUDeviceID(s string) bool {
	return reGPUIndex.MatchString(s) || reGPUUUID.MatchString(s) || reMIGID.MatchString(s)
}

// GPUDeviceIDs checks the device list of mode "devices": 1-16 unique valid
// IDs. index is the offending entry, or -1 for the list itself.
func GPUDeviceIDs(ids []string) (index int, err error) {
	if len(ids) == 0 || len(ids) > MaxGPUDeviceIDs {
		return -1, fmt.Errorf("choose 1-%d GPUs", MaxGPUDeviceIDs)
	}
	seen := make(map[string]bool, len(ids))
	for i, id := range ids {
		if !GPUDeviceID(id) {
			return i, errors.New("GPU must be an index, a GPU-… UUID or a MIG-… device")
		}
		if seen[id] {
			return i, errors.New("GPU listed twice")
		}
		seen[id] = true
	}
	return -1, nil
}

// GPUCapabilities checks a request's capability list: known names only,
// each once, at most 7, and "gpu" must be one of them.
func GPUCapabilities(cs []string) error {
	if len(cs) > len(GPUCapabilityNames) {
		return fmt.Errorf("at most %d capabilities", len(GPUCapabilityNames))
	}
	seen := make(map[string]bool, len(cs))
	for _, c := range cs {
		known := false
		for _, k := range GPUCapabilityNames {
			if c == k {
				known = true
				break
			}
		}
		if !known {
			return fmt.Errorf("unknown GPU capability %q", c)
		}
		if seen[c] {
			return fmt.Errorf("GPU capability %q listed twice", c)
		}
		seen[c] = true
	}
	if !seen["gpu"] {
		return errors.New(`GPU capabilities must include "gpu"`)
	}
	return nil
}
