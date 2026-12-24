package hosts

import (
	"context"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

const (
	localID      = LocalID
	pingCacheTTL = 10 * time.Second
	pingTimeout  = 5 * time.Second
)

// Local is a Registry with the single local Docker engine.
type Local struct {
	// Now is the clock used for the ping cache; tests replace it.
	Now func() time.Time

	api    docker.API
	selfID string

	mu         sync.Mutex
	name       string
	engineID   string
	engineIDAt time.Time
	cached     Host
	cachedAt   time.Time
	have       bool
}

// NewLocal returns a Registry with one host, id "local", whose status comes
// from Ping (cached for 10 seconds). selfID is the container BoxShip
// runs in ("" if none), see docker.SelfContainerID.
func NewLocal(api docker.API, name, selfID string) *Local {
	return &Local{Now: time.Now, api: api, name: name, selfID: selfID}
}

// SetName renames the local host (after the hosts row was renamed).
func (l *Local) SetName(name string) {
	l.mu.Lock()
	l.name = name
	l.cached.Name = name
	l.mu.Unlock()
}

// Refresh forgets the cached engine check, so the next List or Get asks the
// engine again (the server calls it when the engine's event stream ended).
func (l *Local) Refresh() {
	l.mu.Lock()
	l.have = false
	l.mu.Unlock()
}

// API is the local engine's API.
func (l *Local) API() docker.API { return l.api }

func (l *Local) host(ctx context.Context) Host {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	if l.have && now.Sub(l.cachedAt) < pingCacheTTL {
		return l.cached
	}
	h := Host{ID: localID, Name: l.name, Kind: KindLocal, Status: Online, SelfContainerID: l.selfID}
	// The result is cached for everyone, so a caller going away must not
	// poison it: ping detached from the request's cancellation.
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pingTimeout)
	defer cancel()
	info, err := l.api.Ping(pctx)
	if err != nil {
		h.Status = Unreachable
		h.Error = err.Error()
	} else {
		h.Engine = info
		h.EngineID = l.engineID
	}
	l.cached, l.cachedAt, l.have = h, now, true
	return h
}

// EngineID returns the local engine's `docker info` ID, asking the engine
// the first time (and again while it is unknown). Multi calls it only when
// agent hosts exist, for same-engine detection.
func (l *Local) EngineID(ctx context.Context) string {
	l.mu.Lock()
	id, tried := l.engineID, l.engineIDAt
	l.mu.Unlock()
	if id != "" || (!tried.IsZero() && l.Now().Sub(tried) < pingCacheTTL) {
		return id
	}
	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pingTimeout)
	defer cancel()
	hi, err := l.api.Info(ictx)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.engineIDAt = l.Now()
	if err == nil && hi.ID != "" {
		l.engineID = hi.ID
		l.cached.EngineID = hi.ID
	}
	return l.engineID
}

// List implements Registry.
func (l *Local) List(ctx context.Context) []Host { return []Host{l.host(ctx)} }

// Get implements Registry.
func (l *Local) Get(ctx context.Context, id string) (Host, docker.API, error) {
	if id != localID {
		return Host{}, nil, ErrUnknownHost
	}
	return l.host(ctx), l.api, nil
}

var _ Registry = (*Local)(nil)
