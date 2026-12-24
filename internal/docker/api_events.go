package docker

import (
	"context"
	"time"
)

// Events is the engine event stream.
type Events interface {
	// Events streams engine events matching f until ctx ends. The error
	// channel delivers exactly one error when the stream stops (ctx.Err()
	// after a cancel); the event channel is not closed.
	Events(ctx context.Context, f EventFilter) (<-chan Event, <-chan error)
}

// Event is one engine event.
type Event struct {
	Time       time.Time         `json:"time"`
	Type       string            `json:"type"` // container, image, network, volume, daemon…
	Action     string            `json:"action"`
	ActorID    string            `json:"actorId"`
	ActorName  string            `json:"actorName"`
	Attributes map[string]string `json:"attributes"`
}

// EventFilter selects events. Empty fields do not filter.
type EventFilter struct {
	Types      []string
	Actions    []string // the engine's "event" filter; "health_status" matches every result
	Containers []string
	Since      time.Time // zero: only new events
	// Opened, when set, is called once when the engine has accepted the
	// subscription: a change made after it is reported. It must not block.
	Opened func()
}

func (u unavailable) Events(context.Context, EventFilter) (<-chan Event, <-chan error) {
	errc := make(chan error, 1)
	errc <- u.err
	return make(chan Event), errc
}
