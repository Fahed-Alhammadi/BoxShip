package docker

import (
	"context"
	"time"
)

// Metrics is what the metrics collector (Milestone 5) reads from an engine
// beyond the shared container list.
type Metrics interface {
	// ContainerStatsOnce is one stats record (stream=false, one-shot=true):
	// no 1-second wait and no precpu; rates come from two calls one
	// interval apart.
	ContainerStatsOnce(ctx context.Context, id string) (StatsCounters, error)
}

// StatsCounters are a container's cumulative counters at one moment, as one
// one-shot stats record reports them. Rates (CPU %, bytes/s) are computed by
// the caller from two records of the same container.
type StatsCounters struct {
	Read        time.Time // the engine's read time
	CPUTotal    uint64    // the container's CPU time, ns
	SystemTotal uint64    // the host's CPU time, ns (all CPUs)
	OnlineCPUs  int
	MemUsage    int64 // without the inactive file cache, like Sample
	MemLimit    int64
	NetRx       int64 // totals since the container started
	NetTx       int64
	BlockRead   int64
	BlockWrite  int64
}

func (u unavailable) ContainerStatsOnce(context.Context, string) (StatsCounters, error) {
	return StatsCounters{}, u.err
}
