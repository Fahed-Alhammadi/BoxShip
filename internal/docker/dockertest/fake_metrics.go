package dockertest

import (
	"context"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// MetricsState is the fake's state for the metrics collector (Milestone 5).
// It is embedded in FakeAPI, so its exported fields are set as f.Field.
//
// Engine info for GPU detection is set on InfoResult (Runtimes,
// DefaultRuntime, CDIDevices). Create requests, including
// HostConfig.DeviceRequests, are recorded on each Container's Req.
//
// The disk helper (`volume-helper statfs /v/0 …`) runs like the volume
// helper: set HelperOutput["statfs /v/0"] (the command's first two
// arguments) to its JSON output.
type MetricsState struct {
	// StatsOnce scripts ContainerStatsOnce per container, keyed by the
	// container ID (as passed) or its name. Each call returns the next
	// record; the last one repeats. A missing key returns zero counters
	// for a known container, or "No such container".
	StatsOnce map[string][]docker.StatsCounters
	// StatsOnceErrs fails ContainerStatsOnce for one container (same keys).
	// Errs["ContainerStatsOnce"] fails every call.
	StatsOnceErrs map[string]error
	// StatsOnceDelay is waited before each answer; the wait ends early with
	// the context's error when ctx ends.
	StatsOnceDelay time.Duration

	statsOnceNext map[string]int
}

// ContainerStatsOnce implements docker.API (see MetricsState).
func (f *FakeAPI) ContainerStatsOnce(ctx context.Context, id string) (docker.StatsCounters, error) {
	f.mu.Lock()
	f.record("statsonce %s", id)
	if err := f.fail("ContainerStatsOnce"); err != nil {
		f.mu.Unlock()
		return docker.StatsCounters{}, err
	}
	delay := f.StatsOnceDelay
	key := id
	if _, ok := f.StatsOnce[key]; !ok {
		if c := f.lookup(id); c != nil {
			if _, ok := f.StatsOnce[c.Name]; ok {
				key = c.Name
			}
		}
	}
	errKey := id
	if _, ok := f.StatsOnceErrs[errKey]; !ok {
		if c := f.lookup(id); c != nil {
			errKey = c.Name
		}
	}
	err := f.StatsOnceErrs[errKey]
	var out docker.StatsCounters
	script, scripted := f.StatsOnce[key]
	switch {
	case err != nil:
	case scripted && len(script) > 0:
		if f.statsOnceNext == nil {
			f.statsOnceNext = map[string]int{}
		}
		i := min(f.statsOnceNext[key], len(script)-1)
		f.statsOnceNext[key] = i + 1
		out = script[i]
	case f.strict() && f.lookup(id) == nil:
		err = noSuchContainer(id)
	}
	f.mu.Unlock()

	if delay > 0 {
		t := time.NewTimer(delay)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return docker.StatsCounters{}, ctx.Err()
		case <-t.C:
		}
	}
	if err != nil {
		return docker.StatsCounters{}, err
	}
	return out, nil
}
