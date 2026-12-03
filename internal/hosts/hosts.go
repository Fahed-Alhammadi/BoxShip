// Package hosts is the registry of Docker hosts BoxShip manages: the
// local engine (Local) and the agent hosts connected through the tunnel
// (Hub), combined by Multi.
package hosts

import (
	"context"
	"errors"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// ErrUnknownHost is returned by Registry.Get for an unknown host id.
var ErrUnknownHost = errors.New("unknown host")

// LocalID is the id of the host the server runs on.
const LocalID = "local"

// Host kinds.
const (
	KindLocal = "local"
	KindAgent = "agent"
)

// Status is a host's reachability.
type Status string

// Host statuses. Only Online hosts serve engine requests.
const (
	Online      Status = "online"      // engine answers
	Unreachable Status = "unreachable" // agent (or server) connected, engine does not answer
	Offline     Status = "offline"     // agent not connected ("last seen …")
	Pending     Status = "pending"     // added, waiting for the agent's first connect
	Refused     Status = "refused"     // the agent's last attempt was refused (version, key)
)

// AgentInfo describes an agent host's agent. Fingerprint, RemoteAddr,
// FirstAddr and JoinTokenExpiresAt are for admins only: the server strips
// them for other users (see StripAdminFields).
type AgentInfo struct {
	Version     string     `json:"version,omitempty"`
	Warning     string     `json:"warning,omitempty"`
	Hostname    string     `json:"hostname,omitempty"`
	ConnectedAt *time.Time `json:"connectedAt,omitempty"`
	LastSeenAt  *time.Time `json:"lastSeenAt,omitempty"`

	Fingerprint        string     `json:"fingerprint,omitempty"`
	RemoteAddr         string     `json:"remoteAddr,omitempty"`
	FirstAddr          string     `json:"firstAddr,omitempty"`
	JoinTokenExpiresAt *time.Time `json:"joinTokenExpiresAt,omitempty"`
}

// Host describes one managed Docker host.
type Host struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Kind   string            `json:"kind"` // "local" or "agent"
	Status Status            `json:"status"`
	Error  string            `json:"error"`
	Engine docker.EngineInfo `json:"engine"`
	// EngineID is the engine's `docker info` ID, used to notice two hosts
	// that are the same engine. Never sent to browsers.
	EngineID string `json:"-"`
	// SelfContainerID is the ID of the container BoxShip (the server
	// on the local host, the agent on an agent host) runs in on this host,
	// or "".
	SelfContainerID string `json:"selfContainerId,omitempty"`
	// ProtectedContainerIDs are the containers on this host that are
	// refused stop, kill, pause, remove, recreate and disconnect: the self
	// container plus the BoxShip containers of other hosts on the
	// same engine. Set by Multi.
	ProtectedContainerIDs []string `json:"protectedContainerIds,omitempty"`
	// SameEngineAs lists the ids of other hosts that are the same engine.
	SameEngineAs []string `json:"sameEngineAs,omitempty"`
	// Address is the IP or domain name people reach this host's published
	// ports at, set by an admin ("" = not set). Filled in by the server.
	Address string `json:"address,omitempty"`
	// Agent is set for agent hosts.
	Agent *AgentInfo `json:"agent,omitempty"`
}

// StripAdminFields returns h without the fields only admins may see.
func (h Host) StripAdminFields() Host {
	if h.Agent != nil {
		a := *h.Agent
		a.Fingerprint, a.RemoteAddr, a.FirstAddr, a.JoinTokenExpiresAt = "", "", "", nil
		h.Agent = &a
	}
	return h
}

// IsProtected reports whether containerID (a full ID) is one of the host's
// protected containers.
func (h Host) IsProtected(containerID string) bool {
	for _, id := range h.ProtectedContainerIDs {
		if id == containerID {
			return true
		}
	}
	return false
}

// Registry lists hosts and resolves a host id to its API.
type Registry interface {
	List(ctx context.Context) []Host
	// Get returns the host and its API, or ErrUnknownHost. A host that is
	// not online is returned without error (its API fails every call);
	// callers check Host.Status.
	Get(ctx context.Context, id string) (Host, docker.API, error)
}

// Remote is the registry of agent hosts (the Hub).
type Remote interface{ Registry }
