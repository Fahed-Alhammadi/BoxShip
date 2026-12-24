package docker

import (
	"encoding/json"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

// Types shared by several areas live here. Area-specific types belong in
// the area's own file (api_images.go, api_networks.go, …).

// Action is a container lifecycle action.
type Action string

// Supported container actions.
const (
	Start   Action = "start"
	Stop    Action = "stop"
	Restart Action = "restart"
	Pause   Action = "pause"
	Unpause Action = "unpause"
	Kill    Action = "kill"
)

// Valid reports whether a is a known action.
func (a Action) Valid() bool {
	switch a {
	case Start, Stop, Restart, Pause, Unpause, Kill:
		return true
	}
	return false
}

// EngineInfo describes the Docker engine behind a host.
type EngineInfo struct {
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// HostInfo is the engine's `docker info`, reduced to what the overview shows.
type HostInfo struct {
	Name          string `json:"name"`
	ServerVersion string `json:"serverVersion"`
	APIVersion    string `json:"apiVersion"`
	OS            string `json:"os"`
	OSType        string `json:"osType"`
	KernelVersion string `json:"kernelVersion"`
	Arch          string `json:"arch"`
	StorageDriver string `json:"storageDriver"`
	DockerRootDir string `json:"dockerRootDir"`
	CPUs          int    `json:"cpus"`
	MemTotal      int64  `json:"memTotal"`
	Containers    int    `json:"containers"`
	Running       int    `json:"running"`
	Paused        int    `json:"paused"`
	Stopped       int    `json:"stopped"`
	Images        int    `json:"images"`
	// ID is the engine's unique ID (same-engine detection across hosts);
	// not sent to browsers.
	ID string `json:"-"`
	// Runtimes are the engine's OCI runtime names, sorted ("runc",
	// "nvidia"…); DefaultRuntime is the one used when a container names
	// none; CDIDevices are the IDs of the CDI devices the engine discovered
	// ("nvidia.com/gpu=0"…). Milestone 5 GPU detection; they reach browsers
	// only through GET /api/hosts/{h}/gpus.
	Runtimes       []string `json:"-"`
	DefaultRuntime string   `json:"-"`
	CDIDevices     []string `json:"-"`
}

// Limits on what an engine's info may add to HostInfo (the engine is
// untrusted input).
const (
	MaxInfoRuntimes   = 64
	MaxInfoCDIDevices = 256
	MaxInfoNameBytes  = 256
	MaxInfoTextBytes  = 128 // version, kernel, engine ID…
)

// DiskUsageRow is one line of `docker system df`.
type DiskUsageRow struct {
	Count       int   `json:"count"`
	Active      int   `json:"active"`
	Size        int64 `json:"size"`
	Reclaimable int64 `json:"reclaimable"`
}

// DiskUsage is `docker system df`.
type DiskUsage struct {
	Images     DiskUsageRow `json:"images"`
	Containers DiskUsageRow `json:"containers"`
	Volumes    DiskUsageRow `json:"volumes"`
	BuildCache DiskUsageRow `json:"buildCache"`
}

// Port is a published or exposed container port.
type Port struct {
	IP      string `json:"ip"`
	Private uint16 `json:"private"`
	Public  uint16 `json:"public"`
	Type    string `json:"type"`
}

// MountPoint is one mount of a container, as the container list reports it.
type MountPoint struct {
	Type        string `json:"type"` // bind, volume, tmpfs, …
	Name        string `json:"name"` // volume name (volumes only)
	Source      string `json:"source"`
	Destination string `json:"destination"`
	RW          bool   `json:"rw"`
}

// ContainerSummary is one row of the container list.
type ContainerSummary struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Image          string            `json:"image"`
	ImageID        string            `json:"imageId,omitempty"`
	State          string            `json:"state"`
	Status         string            `json:"status"`
	Created        time.Time         `json:"created"`
	Ports          []Port            `json:"ports"`
	Labels         map[string]string `json:"labels"`
	ComposeProject string            `json:"composeProject"`
	Mounts         []MountPoint      `json:"mounts,omitempty"`
}

// ContainerDetails is one container's inspect result: a summary for code,
// and the engine's own JSON for the "Inspect" views.
type ContainerDetails struct {
	Summary ContainerSummary
	Raw     json.RawMessage
	// ImageRef is the reference the container was created from
	// (Config.Image), as given ("nginx:1.27", an image ID…). Milestone 6.
	ImageRef string
	// State is the engine's state of the container, with its health.
	// Milestone 6.
	State ContainerState
	// ManifestPlatform is the platform of the image manifest the container
	// was created from (engines with the containerd image store; empty
	// otherwise).
	ManifestPlatform Platform
}

// ContainerState is a container's run state from inspect (Milestone 6:
// waiting for an updated container to run and be healthy).
type ContainerState struct {
	Status       string    // "created", "running", "paused", "restarting", "removing", "exited", "dead"
	Health       string    // "" (no health check), "starting", "healthy", "unhealthy"
	RestartCount int       // restarts by the engine's restart policy
	ExitCode     int       // last exit code
	StartedAt    time.Time // zero when never started
}

// LogOptions selects which logs to read.
type LogOptions struct {
	Follow, Timestamps, Stdout, Stderr bool
	Tail                               int
	Since                              string
}

// CreateRequest is the engine-level container create call.
type CreateRequest struct {
	Name       string
	Config     *container.Config
	Host       *container.HostConfig
	Networking *network.NetworkingConfig
}

// PruneReport is the result of a prune (images, networks, volumes).
type PruneReport struct {
	Deleted        []string `json:"deleted"`
	SpaceReclaimed uint64   `json:"spaceReclaimed"`
}

// PullOptions configures an image pull.
type PullOptions struct {
	RegistryAuth string // base64 auth header value; "" = anonymous
}
