package docker

import (
	"context"
	"math"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

func (s *sdkClient) ContainerStatsOnce(ctx context.Context, id string) (StatsCounters, error) {
	// Stream false without IncludePreviousSample sends
	// stream=false&one-shot=true: one record, no 1-second wait.
	res, err := s.c.ContainerStats(ctx, id, client.ContainerStatsOptions{})
	if err != nil {
		return StatsCounters{}, mapErr(err)
	}
	defer res.Body.Close()
	var r container.StatsResponse
	if err := newBoundedDecoder(res.Body).Decode(&r); err != nil {
		return StatsCounters{}, err
	}
	return CountersOf(r), nil
}

// CountersOf reduces one engine stats record to its cumulative counters.
// Memory and the network and block I/O sums are computed as in Sample.
// Values beyond int64 are clamped (a hostile engine cannot make them
// negative).
func CountersOf(r container.StatsResponse) StatsCounters {
	c := StatsCounters{
		Read:        r.Read,
		CPUTotal:    r.CPUStats.CPUUsage.TotalUsage,
		SystemTotal: r.CPUStats.SystemUsage,
		OnlineCPUs:  int(r.CPUStats.OnlineCPUs),
		MemUsage:    clampInt64(memUsage(r.MemoryStats)),
		MemLimit:    clampInt64(r.MemoryStats.Limit),
	}
	if c.OnlineCPUs == 0 {
		c.OnlineCPUs = len(r.CPUStats.CPUUsage.PercpuUsage)
	}
	var rx, tx, rd, wr uint64
	for _, n := range r.Networks {
		rx = addSat(rx, n.RxBytes)
		tx = addSat(tx, n.TxBytes)
	}
	for _, e := range r.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(e.Op) {
		case "read":
			rd = addSat(rd, e.Value)
		case "write":
			wr = addSat(wr, e.Value)
		}
	}
	c.NetRx, c.NetTx, c.BlockRead, c.BlockWrite = clampInt64(rx), clampInt64(tx), clampInt64(rd), clampInt64(wr)
	return c
}

func clampInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func addSat(a, b uint64) uint64 {
	if a+b < a {
		return math.MaxUint64
	}
	return a + b
}
