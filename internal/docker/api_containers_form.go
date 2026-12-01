package docker

import (
	"context"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

// ContainersForm is the create/edit form: what recreate needs beyond the
// shared container operations.
type ContainersForm interface {
	// CreateRequestOf returns the create request that describes container id
	// as the engine reports it (inspect: Config, HostConfig and the network
	// endpoints). Name is the container's name without "/". Runtime data is
	// not cleaned up here; CurrentRequest does that.
	CreateRequestOf(ctx context.Context, id string) (CreateRequest, error)
	// ImageConfig returns an image's own configuration (ENV, CMD,
	// ENTRYPOINT, labels, EXPOSE, VOLUME…), the defaults the engine merges
	// into a container's Config. ref is an image ID or reference;
	// ErrNotFound when the image is not on the host.
	ImageConfig(ctx context.Context, ref string) (*container.Config, error)
	// ConnectEndpoint attaches a container to a network with full endpoint
	// settings (aliases, static IPs, link-local IPs, MAC, driver options,
	// links, gateway priority), as recreate needs to restore them.
	ConnectEndpoint(ctx context.Context, netID, containerID string, ep *network.EndpointSettings) error
}

func (u unavailable) CreateRequestOf(context.Context, string) (CreateRequest, error) {
	return CreateRequest{}, u.err
}
func (u unavailable) ImageConfig(context.Context, string) (*container.Config, error) {
	return nil, u.err
}
func (u unavailable) ConnectEndpoint(context.Context, string, string, *network.EndpointSettings) error {
	return u.err
}
