package docker

import (
	"errors"
	"io"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
)

// StatsSample is one live resource sample of a container, already reduced
// to what the UI shows. Counters (network, block I/O) are totals since the
// container started; the UI turns consecutive samples into rates.
type StatsSample struct {
	Time       time.Time `json:"time"`
	CPUPercent float64   `json:"cpuPercent"` // 100 = one full CPU
	MemUsage   int64     `json:"memUsage"`   // bytes, without the page cache
	MemLimit   int64     `json:"memLimit"`
	MemPercent float64   `json:"memPercent"`
	NetRx      int64     `json:"netRx"`
	NetTx      int64     `json:"netTx"`
	BlockRead  int64     `json:"blockRead"`
	BlockWrite int64     `json:"blockWrite"`
	PIDs       int64     `json:"pids"`
}

// StatsStream yields samples until the container stops (io.EOF) or it is
// closed.
type StatsStream interface {
	Next() (StatsSample, error)
	Close() error
}

// Sample converts one engine stats record (Linux containers). It is pure,
// so the maths is unit-tested:
//
//   - CPU % is the container's CPU time delta over the host's CPU time delta
//     since the previous record (precpu), times the online CPUs, as `docker
//     stats` computes it. A first record without precpu, a zero system delta
//     or a counter that went backwards gives 0.
//   - Memory is usage minus inactive file pages (total_inactive_file on
//     cgroup v1, inactive_file on cgroup v2), like `docker stats`.
func Sample(cur container.StatsResponse) StatsSample {
	s := StatsSample{
		Time:       cur.Read,
		CPUPercent: cpuPercent(cur.CPUStats, cur.PreCPUStats),
		MemUsage:   int64(memUsage(cur.MemoryStats)),
		MemLimit:   int64(cur.MemoryStats.Limit),
		PIDs:       int64(cur.PidsStats.Current),
	}
	if s.MemLimit > 0 {
		s.MemPercent = float64(s.MemUsage) / float64(s.MemLimit) * 100
	}
	for _, n := range cur.Networks {
		s.NetRx += int64(n.RxBytes)
		s.NetTx += int64(n.TxBytes)
	}
	for _, e := range cur.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(e.Op) {
		case "read":
			s.BlockRead += int64(e.Value)
		case "write":
			s.BlockWrite += int64(e.Value)
		}
	}
	return s
}

func cpuPercent(cur, pre container.CPUStats) float64 {
	if pre.SystemUsage == 0 || cur.SystemUsage <= pre.SystemUsage || cur.CPUUsage.TotalUsage < pre.CPUUsage.TotalUsage {
		return 0
	}
	cpus := float64(cur.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(cur.CPUUsage.PercpuUsage))
	}
	if cpus == 0 {
		cpus = 1
	}
	cpuDelta := float64(cur.CPUUsage.TotalUsage - pre.CPUUsage.TotalUsage)
	sysDelta := float64(cur.SystemUsage - pre.SystemUsage)
	return cpuDelta / sysDelta * cpus * 100
}

func memUsage(m container.MemoryStats) uint64 {
	if v, ok := m.Stats["total_inactive_file"]; ok { // cgroup v1
		if v < m.Usage {
			return m.Usage - v
		}
		return m.Usage
	}
	if v, ok := m.Stats["inactive_file"]; ok && v < m.Usage { // cgroup v2
		return m.Usage - v
	}
	return m.Usage
}

// statsStream decodes the engine's streamed JSON records.
type statsStream struct {
	body io.ReadCloser
	dec  *boundedDecoder
}

func newStatsStream(body io.ReadCloser) *statsStream {
	return &statsStream{body: body, dec: newBoundedDecoder(body)}
}

func (s *statsStream) Next() (StatsSample, error) {
	var r container.StatsResponse
	if err := s.dec.Decode(&r); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			err = io.EOF
		}
		return StatsSample{}, err
	}
	return Sample(r), nil
}

func (s *statsStream) Close() error { return s.body.Close() }
