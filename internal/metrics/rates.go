package metrics

import (
	"math"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
)

// Rates from two reads of cumulative counters. The times are the server's
// own clock (when it read the counters), never the host's. A pair is only
// used when the gap is between half and three periods, the counters did
// not go backwards and (for a host) the boot ID did not change; otherwise
// the newer read is only a baseline and no value is produced.

// Bounds on computed values: nothing a host or an engine sends can make a
// stored value larger than these.
const (
	maxRate      = 1e12 // bytes/s (8 Tbit/s)
	maxMemValue  = hostprobe.MaxMemBytes
	maxCPUsCount = hostprobe.MaxCPUs
)

// hostSample is one host read and when the server made it.
type hostSample struct {
	at time.Time
	c  hostprobe.Counters
}

// ctrSample is one container stats read and when the server made it.
type ctrSample struct {
	at time.Time
	c  docker.StatsCounters
}

// gapOK reports whether two reads dt apart may be turned into a rate for
// the sampling period.
func gapOK(dt, period time.Duration) bool {
	return period > 0 && dt >= period/2 && dt <= 3*period
}

func clampRate(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return nil
	}
	v = min(v, maxRate)
	return &v
}

func clampPct(v, max float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	v = math.Max(0, math.Min(v, max))
	return &v
}

// hostRates computes CPU % (of all CPUs) and network bytes/s between prev
// and cur. ok is false when cur is only a baseline (no previous read, a
// reboot, a bad gap, or CPU counters that went backwards); network rates
// may still be nil with ok true (no counters, or every interface reset).
func hostRates(prev *hostSample, cur hostSample, period time.Duration) (cpu, rx, tx *float64, ok bool) {
	if prev == nil || prev.c.BootID != cur.c.BootID || !gapOK(cur.at.Sub(prev.at), period) {
		return nil, nil, nil, false
	}
	pt, ct := prev.c.CPU.Total(), cur.c.CPU.Total()
	pi, ci := prev.c.CPU.IdleAll(), cur.c.CPU.IdleAll()
	if ct < pt || ci < pi || ct == math.MaxUint64 {
		return nil, nil, nil, false
	}
	dTotal, dIdle := ct-pt, ci-pi
	if dTotal == 0 || dIdle > dTotal {
		return nil, nil, nil, false
	}
	cpu = clampPct(float64(dTotal-dIdle)/float64(dTotal)*100, 100)
	if cpu == nil {
		return nil, nil, nil, false
	}
	rx, tx = netRates(prev, cur)
	return cpu, rx, tx, true
}

// netRates sums the byte rates of the interfaces present in both reads;
// an interface whose counters went backwards (reset, wrap) is skipped.
func netRates(prev *hostSample, cur hostSample) (rx, tx *float64) {
	if prev.c.Net == nil || cur.c.Net == nil {
		return nil, nil
	}
	secs := cur.at.Sub(prev.at).Seconds()
	if secs <= 0 {
		return nil, nil
	}
	old := make(map[string]hostprobe.NetIf, len(prev.c.Net))
	for _, n := range prev.c.Net {
		old[n.Name] = n
	}
	var sumRx, sumTx float64
	matched := 0
	for _, n := range cur.c.Net {
		o, ok := old[n.Name]
		if !ok || n.Rx < o.Rx || n.Tx < o.Tx {
			continue
		}
		matched++
		sumRx += float64(n.Rx - o.Rx)
		sumTx += float64(n.Tx - o.Tx)
	}
	if matched == 0 {
		return nil, nil
	}
	return clampRate(sumRx / secs), clampRate(sumTx / secs)
}

// hostPoint builds a host point from a read and its rates.
func hostPoint(ts int64, c hostprobe.Counters, cpu, rx, tx *float64) HostPoint {
	p := HostPoint{T: ts, CPU: cpu, NetRx: rx, NetTx: tx}
	load := c.Load1
	p.Load1 = &load
	memTotal := int64(min(c.MemTotal, maxMemValue))
	memUsed := int64(min(c.MemTotal-min(c.MemAvail, c.MemTotal), maxMemValue))
	swapTotal := int64(min(c.SwapTotal, maxMemValue))
	swapUsed := int64(min(c.SwapTotal-min(c.SwapFree, c.SwapTotal), maxMemValue))
	p.MemTotal, p.MemUsed, p.SwapTotal, p.SwapUsed = &memTotal, &memUsed, &swapTotal, &swapUsed
	return p
}

// containerRates computes a container point between prev and cur (same
// container ID). ok is false when cur is only a baseline.
func containerRates(prev *ctrSample, cur ctrSample, period time.Duration) (p ContainerPoint, ok bool) {
	if prev == nil || !gapOK(cur.at.Sub(prev.at), period) {
		return p, false
	}
	a, b := prev.c, cur.c
	if b.CPUTotal < a.CPUTotal || b.SystemTotal <= a.SystemTotal {
		return p, false
	}
	cpus := max(1, min(b.OnlineCPUs, maxCPUsCount))
	p.CPU = clampPct(float64(b.CPUTotal-a.CPUTotal)/float64(b.SystemTotal-a.SystemTotal)*float64(cpus)*100, float64(cpus)*100)
	if p.CPU == nil {
		return ContainerPoint{}, false
	}
	mem := max(0, min(b.MemUsage, maxMemValue))
	p.MemUsed = &mem
	if b.MemLimit > 0 {
		lim := min(b.MemLimit, maxMemValue)
		p.MemLimit = &lim
	}
	secs := cur.at.Sub(prev.at).Seconds()
	rate := func(x, y int64) *float64 {
		if y < x || x < 0 {
			return nil
		}
		return clampRate(float64(y-x) / secs)
	}
	p.NetRx, p.NetTx = rate(a.NetRx, b.NetRx), rate(a.NetTx, b.NetTx)
	p.BlkRead, p.BlkWrite = rate(a.BlockRead, b.BlockRead), rate(a.BlockWrite, b.BlockWrite)
	return p, true
}
