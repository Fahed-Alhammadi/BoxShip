package server

import (
	"net/http"

	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// noLocalProbe is the reason host metrics are missing for the local host
// when the server has no local probe (not running on Linux).
const noLocalProbe = "host metrics are not available: BoxShip is not running on Linux here"

// SelectHostProbe returns the probe that reads host h (Milestone 5): the
// local probe for the local host (nil local: Unsupported), the agent's host
// API for a connected agent host (through hub's agent streams; remote nil
// means hostprobe.NewRemote), and Unsupported with the host's error
// otherwise. It is exported so cmd/boxship can hand the same choice to
// the metrics collector, which is built before the server.
func SelectHostProbe(h hosts.Host, local hostprobe.Probe, hub *hosts.Hub, remote func(*http.Client) hostprobe.Probe) hostprobe.Probe {
	if h.Kind == hosts.KindLocal {
		if local == nil {
			return hostprobe.Unsupported(noLocalProbe)
		}
		return local
	}
	if hub != nil {
		if c, ok := hub.AgentHTTP(h.ID); ok {
			if remote != nil {
				return remote(c)
			}
			return hostprobe.NewRemote(c)
		}
	}
	reason := h.Error
	if reason == "" {
		reason = "the agent is not connected"
	}
	return hostprobe.Unsupported(reason)
}

// hostProbe is SelectHostProbe with the server's dependencies. Callers check
// host access first (hostFor).
func (s *server) hostProbe(h hosts.Host) hostprobe.Probe {
	return SelectHostProbe(h, s.LocalProbe, s.Hub, s.RemoteProbe)
}
