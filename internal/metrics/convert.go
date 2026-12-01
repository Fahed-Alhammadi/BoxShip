package metrics

import (
	"time"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

// Conversions from the store's rows (the store does not import this
// package) and the history window maths shared with the server.

// HostPointOf converts a stored host row.
func HostPointOf(r store.MetricHostRow) HostPoint {
	return HostPoint{
		T: r.TS, CPU: r.CPU, Load1: r.Load1, MemUsed: r.MemUsed, MemTotal: r.MemTotal,
		SwapUsed: r.SwapUsed, SwapTotal: r.SwapTotal, NetRx: r.NetRx, NetTx: r.NetTx,
		DiskUsed: r.DiskUsed, DiskTotal: r.DiskTotal, Running: r.Running,
	}
}

// ContainerPointOf converts a stored container row.
func ContainerPointOf(r store.MetricContainerRow) ContainerPoint {
	return ContainerPoint{
		T: r.TS, CPU: r.CPU, MemUsed: r.MemUsed, MemLimit: r.MemLimit,
		NetRx: r.NetRx, NetTx: r.NetTx, BlkRead: r.BlkRead, BlkWrite: r.BlkWrite,
	}
}

// HostPoints converts stored host rows (never nil).
func HostPoints(rows []store.MetricHostRow) []HostPoint {
	out := make([]HostPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, HostPointOf(r))
	}
	return out
}

// ContainerPoints converts stored container rows (never nil).
func ContainerPoints(rows []store.MetricContainerRow) []ContainerPoint {
	out := make([]ContainerPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, ContainerPointOf(r))
	}
	return out
}

// HistoryStep is the bucket size in seconds of a history over rng with
// samples every interval: max(interval, rng/MaxPoints) rounded up to a
// whole number of intervals.
func HistoryStep(interval, rng time.Duration) int {
	iv := max(int64(interval/time.Second), 1)
	per := (int64(rng/time.Second) + MaxPoints - 1) / MaxPoints
	n := max((per+iv-1)/iv, 1)
	return int(n * iv)
}

// HistoryWindow is the [from, to) window of a history over rng ending at
// now, in whole buckets of step seconds (at most MaxPoints of them, the
// last one holding now).
func HistoryWindow(now time.Time, rng time.Duration, step int) (from, to int64) {
	s := int64(max(step, 1))
	to = (now.Unix()/s + 1) * s
	n := min(int64(rng/time.Second)/s, MaxPoints)
	return to - max(n, 1)*s, to
}
