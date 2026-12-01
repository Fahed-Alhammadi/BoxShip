package hosts

import (
	"context"
	"slices"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// Multi is the server's Registry: the local host first, then the agent
// hosts (Remote) sorted by name. It fills ProtectedContainerIDs and
// SameEngineAs across hosts, so a BoxShip container stays protected
// when an agent runs on the same engine as the server (or another agent).
type Multi struct {
	local  *Local
	remote Remote // nil: local only
}

// NewMulti combines the local host and the agent hosts (remote may be nil).
func NewMulti(local *Local, remote Remote) *Multi { return &Multi{local: local, remote: remote} }

// Local is the local host's registry (for renames).
func (m *Multi) Local() *Local { return m.local }

// List implements Registry.
func (m *Multi) List(ctx context.Context) []Host {
	all := m.local.List(ctx)
	if m.remote != nil {
		rs := m.remote.List(ctx)
		slices.SortStableFunc(rs, func(a, b Host) int {
			if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
				return c
			}
			return strings.Compare(a.ID, b.ID)
		})
		if len(rs) > 0 {
			// Same-engine detection needs the local engine's ID.
			if id := m.local.EngineID(ctx); id != "" && all[0].Status == Online {
				all[0].EngineID = id
			}
		}
		all = append(all, rs...)
	}
	return annotate(all)
}

// Get implements Registry. The host's protection fields are computed over
// every host, like List.
func (m *Multi) Get(ctx context.Context, id string) (Host, docker.API, error) {
	var (
		h   Host
		api docker.API
		err error
	)
	if id == LocalID {
		h, api, err = m.local.Get(ctx, id)
	} else if m.remote != nil {
		h, api, err = m.remote.Get(ctx, id)
	} else {
		err = ErrUnknownHost
	}
	if err != nil {
		return Host{}, nil, err
	}
	for _, other := range m.List(ctx) {
		if other.ID == h.ID {
			h.ProtectedContainerIDs, h.SameEngineAs = other.ProtectedContainerIDs, other.SameEngineAs
			if h.EngineID == "" {
				h.EngineID = other.EngineID
			}
			break
		}
	}
	if h.ProtectedContainerIDs == nil && h.SelfContainerID != "" {
		h.ProtectedContainerIDs = []string{h.SelfContainerID}
	}
	return h, api, nil
}

// annotate sets ProtectedContainerIDs (own self container plus the self
// containers of hosts on the same engine) and SameEngineAs.
func annotate(hs []Host) []Host {
	for i := range hs {
		h := &hs[i]
		h.ProtectedContainerIDs, h.SameEngineAs = nil, nil
		if h.SelfContainerID != "" {
			h.ProtectedContainerIDs = append(h.ProtectedContainerIDs, h.SelfContainerID)
		}
		if h.EngineID == "" {
			continue
		}
		for j, o := range hs {
			if j == i || o.EngineID != h.EngineID {
				continue
			}
			h.SameEngineAs = append(h.SameEngineAs, o.ID)
			if o.SelfContainerID != "" && !slices.Contains(h.ProtectedContainerIDs, o.SelfContainerID) {
				h.ProtectedContainerIDs = append(h.ProtectedContainerIDs, o.SelfContainerID)
			}
		}
	}
	return hs
}

var _ Registry = (*Multi)(nil)
