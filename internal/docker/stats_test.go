package docker

import (
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
)

func cpu(total, system uint64, online uint32, percpu int) container.CPUStats {
	c := container.CPUStats{CPUUsage: container.CPUUsage{TotalUsage: total}, SystemUsage: system, OnlineCPUs: online}
	if percpu > 0 {
		c.CPUUsage.PercpuUsage = make([]uint64, percpu)
	}
	return c
}

func TestSampleCPUPercent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cur, pre container.CPUStats
		want     float64
	}{
		{"half of one of four cpus", cpu(1_500, 20_000, 4, 0), cpu(1_000, 10_000, 4, 0), 20},
		{"all four cpus busy", cpu(11_000, 20_000, 4, 0), cpu(1_000, 10_000, 4, 0), 400},
		{"online cpus missing: per-cpu count", cpu(1_500, 20_000, 0, 2), cpu(1_000, 10_000, 0, 0), 10},
		{"online cpus missing, no per-cpu: one cpu", cpu(1_500, 20_000, 0, 0), cpu(1_000, 10_000, 0, 0), 5},
		{"zero system delta", cpu(1_500, 10_000, 4, 0), cpu(1_000, 10_000, 4, 0), 0},
		{"first sample (no precpu)", cpu(1_500, 20_000, 4, 0), container.CPUStats{}, 0},
		{"counter went backwards", cpu(500, 20_000, 4, 0), cpu(1_000, 10_000, 4, 0), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Sample(container.StatsResponse{CPUStats: tc.cur, PreCPUStats: tc.pre}).CPUPercent
			if math.Abs(got-tc.want) > 1e-9 {
				t.Fatalf("cpu %% = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSampleMemoryV1V2(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mem       container.MemoryStats
		wantUsage int64
		wantPct   float64
	}{
		{"cgroup v2 minus inactive_file", container.MemoryStats{Usage: 1000, Limit: 4000, Stats: map[string]uint64{"inactive_file": 200}}, 800, 20},
		{"cgroup v1 minus total_inactive_file", container.MemoryStats{Usage: 1000, Limit: 2000, Stats: map[string]uint64{"total_inactive_file": 600, "inactive_file": 1}}, 400, 20},
		{"no stats", container.MemoryStats{Usage: 1000, Limit: 2000}, 1000, 50},
		{"inactive larger than usage is ignored", container.MemoryStats{Usage: 100, Limit: 1000, Stats: map[string]uint64{"inactive_file": 500}}, 100, 10},
		{"no limit", container.MemoryStats{Usage: 100}, 100, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Sample(container.StatsResponse{MemoryStats: tc.mem})
			if s.MemUsage != tc.wantUsage || math.Abs(s.MemPercent-tc.wantPct) > 1e-9 || s.MemLimit != int64(tc.mem.Limit) {
				t.Fatalf("got usage %d limit %d pct %v, want %d %d %v", s.MemUsage, s.MemLimit, s.MemPercent, tc.wantUsage, tc.mem.Limit, tc.wantPct)
			}
		})
	}
}

func TestSampleNetworkBlockPIDs(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s := Sample(container.StatsResponse{
		Read: now,
		Networks: map[string]container.NetworkStats{
			"eth0": {RxBytes: 100, TxBytes: 10},
			"eth1": {RxBytes: 50, TxBytes: 5},
		},
		BlkioStats: container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
			{Op: "Read", Value: 7}, {Op: "Write", Value: 3}, {Op: "read", Value: 1}, {Op: "write", Value: 2}, {Op: "Total", Value: 99},
		}},
		PidsStats: container.PidsStats{Current: 12},
	})
	if !s.Time.Equal(now) || s.NetRx != 150 || s.NetTx != 15 || s.BlockRead != 8 || s.BlockWrite != 5 || s.PIDs != 12 {
		t.Fatalf("sample %+v", s)
	}
}

// An engine stream of two JSON records decodes into two samples, then EOF.
func TestDecodeStatsStream(t *testing.T) {
	body := `{"read":"2026-11-30T12:00:00Z","memory_stats":{"usage":100,"limit":1000},"pids_stats":{"current":3}}
{"read":"2026-11-30T12:00:01Z","memory_stats":{"usage":200,"limit":1000},"pids_stats":{"current":4}}
`
	s := newStatsStream(nopCloser{strings.NewReader(body)})
	defer s.Close()
	for _, want := range []int64{100, 200} {
		got, err := s.Next()
		if err != nil || got.MemUsage != want {
			t.Fatalf("got %+v %v, want usage %d", got, err, want)
		}
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("err %v, want EOF", err)
	}
}

type nopCloser struct{ io.Reader }

func (nopCloser) Close() error { return nil }
