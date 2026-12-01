package docker

import (
	"context"
	"io"
)

// Containers holds the container operations shared by several areas.
// Area-specific container operations live in ContainersLive (detail, console,
// stats) and ContainersForm (create form, recreate).
type Containers interface {
	ListContainers(ctx context.Context, all bool) ([]ContainerSummary, error)
	ContainerAction(ctx context.Context, id string, action Action) error
	RemoveContainer(ctx context.Context, id string, force, volumes bool) error
	// ContainerLogs streams logs. Non-TTY streams are demultiplexed into one
	// plain-text stream in arrival order; TTY streams are passed raw.
	ContainerLogs(ctx context.Context, id string, o LogOptions) (rc io.ReadCloser, tty bool, err error)
	// InspectContainer accepts an ID, an ID prefix or a name.
	InspectContainer(ctx context.Context, id string) (ContainerDetails, error)
	// RenameContainer renames id to name (name without the leading "/").
	RenameContainer(ctx context.Context, id, name string) error
	// CreateContainer creates (does not start) a container.
	CreateContainer(ctx context.Context, req CreateRequest) (id string, warnings []string, err error)
}

func (u unavailable) ListContainers(context.Context, bool) ([]ContainerSummary, error) {
	return nil, u.err
}
func (u unavailable) ContainerAction(context.Context, string, Action) error { return u.err }
func (u unavailable) RemoveContainer(context.Context, string, bool, bool) error {
	return u.err
}
func (u unavailable) ContainerLogs(context.Context, string, LogOptions) (io.ReadCloser, bool, error) {
	return nil, false, u.err
}
func (u unavailable) InspectContainer(context.Context, string) (ContainerDetails, error) {
	return ContainerDetails{}, u.err
}
func (u unavailable) RenameContainer(context.Context, string, string) error { return u.err }
func (u unavailable) CreateContainer(context.Context, CreateRequest) (string, []string, error) {
	return "", nil, u.err
}
