package server

import (
	"context"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// overviewCounts returns the number of networks and volumes for the host
// overview.
func (s *server) overviewCounts(ctx context.Context, api docker.API) (networks, volumes int, err error) {
	nets, err := api.ListNetworks(ctx)
	if err != nil {
		return 0, 0, err
	}
	vols, err := api.ListVolumes(ctx)
	if err != nil {
		return 0, 0, err
	}
	return len(nets), len(vols), nil
}
