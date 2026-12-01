package server

import "github.com/fahed-alhammadi/boxship/internal/hostprobe"

// GPUInfo is a host's NVIDIA GPU support, GET /api/hosts/{h}/gpus
// (Milestone 5 Phase A contract; computed by gpuInfo in gpu.go, Area B3, and
// read by the metrics summary, Area B1).
type GPUInfo struct {
	// Available: the engine can run GPU containers (an "nvidia" runtime or
	// discovered nvidia.com/gpu CDI devices).
	Available      bool            `json:"available"`
	Runtime        bool            `json:"runtime"` // "nvidia" in docker info Runtimes
	DefaultRuntime string          `json:"defaultRuntime"`
	CDI            []string        `json:"cdi"`     // nvidia.com/gpu=… devices the engine discovered
	Devices        []hostprobe.GPU `json:"devices"` // from the host probe's facts
	Source         string          `json:"source"`  // "host" | "" (probe unavailable)
	Reason         string          `json:"reason,omitempty"`
}
