package docker

import (
	"context"
	"encoding/json"
	"io"
	"time"
)

// Images is image management (M2 plan Tasks 10-12). PullImage is shared:
// the container form (Task 8) pulls a missing image before create.
type Images interface {
	// PullImage pulls ref and returns the engine's raw JSON progress stream
	// (one JSON message per line). The pull is finished when the stream ends;
	// an error during the pull arrives as an "errorDetail" message.
	PullImage(ctx context.Context, ref string, o PullOptions) (io.ReadCloser, error)

	// ListImages lists the top-level images. Containers, InUse and Dangling
	// are left for the caller: Dangling is set when the image has no tag;
	// the container count comes from ListContainers.
	ListImages(ctx context.Context) ([]ImageSummary, error)
	// InspectImage returns the engine's own inspect JSON for an image ID or
	// reference.
	InspectImage(ctx context.Context, id string) (json.RawMessage, error)
	// ImageHistory returns the image's layers, newest first.
	ImageHistory(ctx context.Context, id string) ([]HistoryItem, error)
	// TagImage adds the tag ref (a normalised "name:tag") to image id.
	TagImage(ctx context.Context, id, ref string) error
	// RemoveImage removes an image by ID, or untags ref when it names one of
	// several tags (the engine's `docker rmi` semantics).
	RemoveImage(ctx context.Context, ref string, force bool) (RemoveReport, error)
	// PruneImages removes dangling images, or every unused image when all.
	PruneImages(ctx context.Context, all bool) (PruneReport, error)
	// BuildImage builds an image with the engine's classic builder. buildCtx
	// is the context tar (plain or compressed), streamed to the engine; it is
	// nil when o.RemoteContext is set. The result is the raw JSON progress
	// stream, like PullImage.
	BuildImage(ctx context.Context, buildCtx io.Reader, o BuildOptions) (io.ReadCloser, error)
	// SaveImages streams `docker save` of refs (IDs or tags) as a tar.
	SaveImages(ctx context.Context, refs []string) (io.ReadCloser, error)
	// LoadImages streams the tar r into `docker load` and returns the raw
	// JSON progress stream ("Loaded image: …" stream messages).
	LoadImages(ctx context.Context, r io.Reader) (io.ReadCloser, error)
}

// ImageSummary is one row of the image list.
type ImageSummary struct {
	ID          string            `json:"id"`
	RepoTags    []string          `json:"repoTags"`
	RepoDigests []string          `json:"repoDigests"`
	Created     time.Time         `json:"created"`
	Size        int64             `json:"size"`
	Labels      map[string]string `json:"labels,omitempty"`
	// Containers counts the containers (any state) created from the image,
	// from ListContainers(all) by image ID, not the engine's -1 field.
	Containers int  `json:"containers"`
	InUse      bool `json:"inUse"`
	Dangling   bool `json:"dangling"`
}

// HistoryItem is one layer of an image's history.
type HistoryItem struct {
	ID        string    `json:"id"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"createdBy"`
	Size      int64     `json:"size"`
	Tags      []string  `json:"tags"`
	Comment   string    `json:"comment"`
}

// RemoveReport is the result of an image remove: tags removed and image
// layers deleted.
type RemoveReport struct {
	Untagged []string `json:"untagged"`
	Deleted  []string `json:"deleted"`
}

// BuildOptions configures an image build.
type BuildOptions struct {
	Tags       []string
	Dockerfile string // path inside the context; "" = "Dockerfile"
	BuildArgs  map[string]*string
	Labels     map[string]string
	Pull       bool // always try to pull newer base images
	NoCache    bool
	// RemoteContext is a Git URL (mode "git") the engine fetches; the
	// context reader is then nil.
	RemoteContext string
	// AuthConfigs are the registry logins the build may pull base images
	// with, by registry address (sent as X-Registry-Config). Milestone 4.
	AuthConfigs map[string]AuthConfig
}

func (u unavailable) PullImage(context.Context, string, PullOptions) (io.ReadCloser, error) {
	return nil, u.err
}

func (u unavailable) ListImages(context.Context) ([]ImageSummary, error) { return nil, u.err }

func (u unavailable) InspectImage(context.Context, string) (json.RawMessage, error) {
	return nil, u.err
}

func (u unavailable) ImageHistory(context.Context, string) ([]HistoryItem, error) {
	return nil, u.err
}

func (u unavailable) TagImage(context.Context, string, string) error { return u.err }

func (u unavailable) RemoveImage(context.Context, string, bool) (RemoveReport, error) {
	return RemoveReport{}, u.err
}

func (u unavailable) PruneImages(context.Context, bool) (PruneReport, error) {
	return PruneReport{}, u.err
}

func (u unavailable) BuildImage(context.Context, io.Reader, BuildOptions) (io.ReadCloser, error) {
	return nil, u.err
}

func (u unavailable) SaveImages(context.Context, []string) (io.ReadCloser, error) {
	return nil, u.err
}

func (u unavailable) LoadImages(context.Context, io.Reader) (io.ReadCloser, error) {
	return nil, u.err
}
