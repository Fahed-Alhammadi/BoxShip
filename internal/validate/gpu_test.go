package validate

import (
	"fmt"
	"strings"
	"testing"
)

const testGPUUUID = "GPU-1b2c3d4e-5f60-7182-93a4-b5c6d7e8f901"

func TestGPUDeviceID(t *testing.T) {
	for _, s := range []string{"0", "7", "15", "99", testGPUUUID, strings.ToUpper(testGPUUUID[:4]) + testGPUUUID[4:],
		"MIG-GPU-1b2c3d4e-5f60-7182-93a4-b5c6d7e8f901/1/0", "MIG-1b2c3d4e-5f60-7182-93a4-b5c6d7e8f901"} {
		if !GPUDeviceID(s) {
			t.Errorf("GPUDeviceID(%q) = false", s)
		}
	}
	for _, s := range []string{"", "100", "-1", "../0", "0 ", "all", "GPU-", "GPU-xyz", testGPUUUID + "0",
		"gpu-1b2c3d4e-5f60-7182-93a4-b5c6d7e8f901", "MIG-", "MIG-a b", "MIG-" + strings.Repeat("a", 65), "0,1", "nvidia.com/gpu=0"} {
		if GPUDeviceID(s) {
			t.Errorf("GPUDeviceID(%q) = true", s)
		}
	}
}

func TestGPUDeviceIDs(t *testing.T) {
	if i, err := GPUDeviceIDs([]string{"0", "1", testGPUUUID}); err != nil || i != -1 {
		t.Fatalf("valid list: %d %v", i, err)
	}
	seventeen := make([]string, 17)
	for i := range seventeen {
		seventeen[i] = fmt.Sprint(i)
	}
	for _, c := range []struct {
		ids   []string
		index int
	}{
		{nil, -1}, {[]string{}, -1}, {seventeen, -1},
		{[]string{"0", "../0"}, 1}, {[]string{"0", "1", "0"}, 2},
	} {
		i, err := GPUDeviceIDs(c.ids)
		if err == nil || i != c.index {
			t.Errorf("GPUDeviceIDs(%q) = %d %v, want index %d and an error", c.ids, i, err, c.index)
		}
	}
	if _, err := GPUDeviceIDs(seventeen[:16]); err != nil {
		t.Errorf("16 IDs refused: %v", err)
	}
}

func TestGPUCapabilities(t *testing.T) {
	for _, cs := range [][]string{{"gpu"}, DefaultGPUCapabilities, GPUCapabilityNames, {"compute", "gpu"}} {
		if err := GPUCapabilities(cs); err != nil {
			t.Errorf("GPUCapabilities(%q) = %v", cs, err)
		}
	}
	for _, cs := range [][]string{nil, {}, {"utility", "compute"}, {"gpu", "gpu"}, {"gpu", "GPU"},
		{"gpu", "nvenc"}, {"gpu", ""}, append(append([]string{}, GPUCapabilityNames...), "gpu")} {
		if err := GPUCapabilities(cs); err == nil {
			t.Errorf("GPUCapabilities(%q) accepted", cs)
		}
	}
}

func TestGPUModeAndCount(t *testing.T) {
	for _, m := range []string{"", "all", "count", "devices", "custom"} {
		if !GPUMode(m) {
			t.Errorf("GPUMode(%q) = false", m)
		}
	}
	for _, m := range []string{"none", "ALL", "some", " all"} {
		if GPUMode(m) {
			t.Errorf("GPUMode(%q) = true", m)
		}
	}
	for n, ok := range map[int]bool{-1: false, 0: false, 1: true, 64: true, 65: false} {
		if GPUCount(n) != ok {
			t.Errorf("GPUCount(%d) != %v", n, ok)
		}
	}
}
