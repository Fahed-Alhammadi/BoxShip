package docker

import (
	"context"
	"encoding/json"
	"io"
	"regexp"
	"time"
)

// Volumes is volume management, including the helper container calls
// (attach, wait) used by the file browser (see helper.go).
type Volumes interface {
	ListVolumes(ctx context.Context) ([]VolumeSummary, error)
	InspectVolume(ctx context.Context, name string) (VolumeDetails, error)
	// CreateVolume creates a volume; an empty name lets the engine pick one.
	CreateVolume(ctx context.Context, c VolumeCreate) (VolumeSummary, error)
	// RemoveVolume removes a volume; one in use is ErrConflict.
	RemoveVolume(ctx context.Context, name string, force bool) error
	// PruneVolumes removes unused anonymous volumes, or every unused volume
	// when all is set.
	PruneVolumes(ctx context.Context, all bool) (PruneReport, error)

	// AttachContainer attaches to a created (not yet started) container's
	// stdout and stderr. The stream is stdcopy-multiplexed (the helper has
	// no TTY) and ends when the container exits. Closing it detaches.
	AttachContainer(ctx context.Context, id string) (io.ReadCloser, error)
	// WaitContainer blocks until the container is not running and returns
	// its exit code.
	WaitContainer(ctx context.Context, id string) (exitCode int, err error)
}

// VolumeSummary is one row of the volume list. UsedBy (container names) is
// filled by the server from the container list.
type VolumeSummary struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Mountpoint string            `json:"mountpoint"`
	Scope      string            `json:"scope"`
	Created    time.Time         `json:"created"`
	Labels     map[string]string `json:"labels"`
	Options    map[string]string `json:"options"`
	Anonymous  bool              `json:"anonymous"`
	UsedBy     []string          `json:"usedBy"`
}

// VolumeDetails is one volume's inspect result.
type VolumeDetails struct {
	Summary VolumeSummary
	Raw     json.RawMessage
}

// VolumeCreate is a volume create request.
type VolumeCreate struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	DriverOpts map[string]string `json:"driverOpts"`
	Labels     map[string]string `json:"labels"`
}

// AnonymousVolumeLabel marks volumes the engine created without a name
// (engine 23+).
const AnonymousVolumeLabel = "com.docker.volume.anonymous"

var reAnonymousName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// AnonymousVolume reports whether a volume was created without a name: its
// name is 64 hex characters or it carries the engine's anonymous label.
func AnonymousVolume(name string, labels map[string]string) bool {
	if _, ok := labels[AnonymousVolumeLabel]; ok {
		return true
	}
	return reAnonymousName.MatchString(name)
}

func (u unavailable) ListVolumes(context.Context) ([]VolumeSummary, error) { return nil, u.err }
func (u unavailable) InspectVolume(context.Context, string) (VolumeDetails, error) {
	return VolumeDetails{}, u.err
}
func (u unavailable) CreateVolume(context.Context, VolumeCreate) (VolumeSummary, error) {
	return VolumeSummary{}, u.err
}
func (u unavailable) RemoveVolume(context.Context, string, bool) error { return u.err }
func (u unavailable) PruneVolumes(context.Context, bool) (PruneReport, error) {
	return PruneReport{}, u.err
}
func (u unavailable) AttachContainer(context.Context, string) (io.ReadCloser, error) {
	return nil, u.err
}
func (u unavailable) WaitContainer(context.Context, string) (int, error) { return 0, u.err }
