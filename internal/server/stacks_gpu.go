package server

import (
	"cmp"
	"context"
	"slices"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// stackGPUWarnings adds a "gpu-unavailable" warning to res for each GPU
// request of the compose file (deploy.resources.reservations.devices, gpus:)
// when host h reports no NVIDIA GPU support (gpuInfo). Never an error. api
// is h's engine (may fail for an offline host). Called by the stack
// validate handler after compose validation. GPU requests are found in the
// text as written; env is not needed (a driver or capability is never
// worth a variable).
func (s *server) stackGPUWarnings(ctx context.Context, h hosts.Host, api docker.API, composeText, env string, res *compose.Result) {
	_ = env
	if len(res.Errors) > 0 {
		return // a refused file is not looked at again (nor the engine asked)
	}
	reqs := compose.GPURequests(ctx, composeText)
	if len(reqs) == 0 {
		return
	}
	if s.gpuInfo(ctx, h, api).Available {
		return
	}
	for _, r := range reqs {
		res.Warnings = append(res.Warnings, compose.Issue{
			Line: r.Line, Column: r.Column, Code: compose.CodeGPUUnavailable,
			Message: r.Service + ": this host reports no NVIDIA GPU support; the service will fail to start",
		})
	}
	slices.SortStableFunc(res.Warnings, func(a, b compose.Issue) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
}
