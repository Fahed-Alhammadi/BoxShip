package dockertest

import (
	"context"
	"slices"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// EventState is the fake's state for the event stream (M2 plan Task 16). It
// is embedded in FakeAPI, so its exported fields are set as f.Field. Methods
// for the docker.Events interface go in this file and lock f.mu.
type EventState struct {
	// EventsCh feeds every Events stream: each value written by the test is
	// delivered to the stream that receives it. Nil: no events.
	EventsCh chan docker.Event
	// EventsErr, when set, ends every stream right away with this error.
	EventsErr error
	// EventsEnd ends the stream that receives a value, with that error (an
	// engine that restarts, an agent that drops). Nil: streams stay open.
	EventsEnd chan error

	eventFilters []docker.EventFilter
	eventCtxs    []context.Context
}

// LastEventFilter returns the filter of the most recent Events call.
func (f *FakeAPI) LastEventFilter() docker.EventFilter {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.eventFilters) == 0 {
		return docker.EventFilter{}
	}
	return f.eventFilters[len(f.eventFilters)-1]
}

// EventContexts returns the context of every Events call so far, so a test
// can check that a stream was cancelled.
func (f *FakeAPI) EventContexts() []context.Context {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.eventCtxs)
}

// Events implements docker.API: records "events", then forwards EventsCh
// until ctx ends (the error channel then delivers ctx.Err()).
func (f *FakeAPI) Events(ctx context.Context, filter docker.EventFilter) (<-chan docker.Event, <-chan error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("events")
	filter.Types = slices.Clone(filter.Types)
	filter.Actions = slices.Clone(filter.Actions)
	filter.Containers = slices.Clone(filter.Containers)
	f.eventFilters = append(f.eventFilters, filter)
	f.eventCtxs = append(f.eventCtxs, ctx)
	out := make(chan docker.Event)
	errc := make(chan error, 1)
	if err := f.fail("Events"); err != nil {
		errc <- err
		return out, errc
	}
	if f.EventsErr != nil {
		errc <- f.EventsErr
		return out, errc
	}
	in, end := f.EventsCh, f.EventsEnd
	go func() {
		if filter.Opened != nil {
			filter.Opened()
		}
		for {
			select {
			case <-ctx.Done():
				errc <- ctx.Err()
				return
			case err := <-end:
				errc <- err
				return
			case ev, ok := <-in:
				if !ok {
					<-ctx.Done()
					errc <- ctx.Err()
					return
				}
				select {
				case out <- ev:
				case <-ctx.Done():
					errc <- ctx.Err()
					return
				}
			}
		}
	}()
	return out, errc
}
