package server

import (
	"net/http"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

// noLocalStacks is the reason given when the server has no stacks runner
// for its own host (no usable Docker socket at startup, or tests).
const noLocalStacks = "stacks are not available on this host: BoxShip has no usable Docker socket here"

// stackRunner picks the stacks runner of host h (Milestone 4): the
// in-process local runner for the local host, the agent's stacks API over
// the tunnel for a connected agent, and otherwise a runner that fails with
// the host's error. Nothing else in the server runs `docker compose` or
// touches a host's files.
func (s *server) stackRunner(h hosts.Host) stacks.Runner {
	if h.Kind == hosts.KindLocal {
		if s.LocalStacks == nil {
			return stacks.Unsupported(noLocalStacks)
		}
		return s.LocalStacks
	}
	if s.Hub != nil {
		if c, ok := s.Hub.AgentHTTP(h.ID); ok {
			return s.newRemoteStacks(c)
		}
	}
	reason := h.Error
	if reason == "" {
		reason = "the agent is not connected"
	}
	return stacks.Unsupported(reason)
}

func (s *server) newRemoteStacks(c *http.Client) stacks.Runner {
	if s.RemoteStacks != nil {
		return s.RemoteStacks(c)
	}
	return stacks.NewRemote(c)
}
