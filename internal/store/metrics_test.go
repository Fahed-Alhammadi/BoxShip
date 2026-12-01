package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func b1F(v float64) *float64 { return &v }
func b1I(v int64) *int64     { return &v }

func b1Host(t *testing.T, s *Store, id string) {
	t.Helper()
	if _, err := s.CreateHost(context.Background(), id, "host "+id); err != nil {
		t.Fatal(err)
	}
}

func b1Count(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMetricsWriteReadRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b1Host(t, s, "aaaaaaaaaaaa")
	running := 3
	h := MetricHostRow{HostID: "local", TS: 600, CPU: b1F(12.5), Load1: b1F(0.5), MemUsed: b1I(100), MemTotal: b1I(200),
		NetRx: b1F(1000), Running: &running}
	c := MetricContainerRow{HostID: "local", Name: "web", ContainerID: "c1", TS: 600, CPU: b1F(50), MemUsed: b1I(10), MemLimit: b1I(20), BlkWrite: b1F(5)}
	if dropped, err := s.WriteTick(ctx, []MetricHostRow{h}, []MetricContainerRow{c}, 10); err != nil || dropped != 0 {
		t.Fatalf("write %d %v", dropped, err)
	}
	// Same ts again (restart in the middle of a minute): ignored.
	h2 := h
	h2.CPU = b1F(99)
	c2 := c
	c2.CPU = b1F(99)
	c2.ContainerID = "c2"
	if _, err := s.WriteTick(ctx, []MetricHostRow{h2}, []MetricContainerRow{c2}, 10); err != nil {
		t.Fatal(err)
	}
	hist, err := s.HostHistory(ctx, "local", 0, 1200, 60)
	if err != nil || len(hist) != 1 {
		t.Fatalf("host history %+v %v", hist, err)
	}
	r := hist[0]
	if r.TS != 600 || *r.CPU != 12.5 || *r.Load1 != 0.5 || *r.MemUsed != 100 || *r.NetRx != 1000 || r.NetTx != nil || r.SwapUsed != nil || *r.Running != 3 {
		t.Fatalf("host row %+v", r)
	}
	ch, err := s.ContainerHistory(ctx, "local", "web", 0, 1200, 60)
	if err != nil || len(ch) != 1 || *ch[0].CPU != 50 || ch[0].NetRx != nil || *ch[0].BlkWrite != 5 {
		t.Fatalf("container history %+v %v", ch, err)
	}
	// The series follows the new container ID (recreate) but keeps its samples.
	latest, err := s.LatestContainers(ctx, "local", 0)
	if err != nil || len(latest) != 1 || latest[0].ContainerID != "c2" || len(latest[0].Samples) != 1 {
		t.Fatalf("latest %+v %v", latest, err)
	}
	if none, err := s.ContainerHistory(ctx, "local", "nope", 0, 1200, 60); err != nil || len(none) != 0 {
		t.Fatalf("unknown name %v %v", none, err)
	}
	if _, err := s.HostHistory(ctx, "local", 10, 0, 60); err == nil {
		t.Fatal("inverted window accepted")
	}
	if _, err := s.HostHistory(ctx, "local", 0, 10, 0); err == nil {
		t.Fatal("zero step accepted")
	}

	// Rows of an unknown (deleted) host are skipped, not an error.
	if _, err := s.WriteTick(ctx, []MetricHostRow{{HostID: "bbbbbbbbbbbb", TS: 600}},
		[]MetricContainerRow{{HostID: "bbbbbbbbbbbb", Name: "x", ContainerID: "x", TS: 600}}, 10); err != nil {
		t.Fatalf("unknown host: %v", err)
	}
	if n := b1Count(t, s, `SELECT COUNT(*) FROM metric_containers WHERE host_id = 'bbbbbbbbbbbb'`); n != 0 {
		t.Fatalf("series for unknown host: %d", n)
	}

	// Deleting a host cascades.
	if _, err := s.WriteTick(ctx, []MetricHostRow{{HostID: "aaaaaaaaaaaa", TS: 600}},
		[]MetricContainerRow{{HostID: "aaaaaaaaaaaa", Name: "db", ContainerID: "d", TS: 600}}, 10); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHost(ctx, "aaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if n := b1Count(t, s, `SELECT COUNT(*) FROM metric_host WHERE host_id = 'aaaaaaaaaaaa'`) +
		b1Count(t, s, `SELECT COUNT(*) FROM metric_containers WHERE host_id = 'aaaaaaaaaaaa'`); n != 0 {
		t.Fatalf("rows left after host delete: %d", n)
	}
	if n := b1Count(t, s, `SELECT COUNT(*) FROM metric_container_samples`); n != 1 {
		t.Fatalf("samples %d", n)
	}

	if err := s.DeleteAllMetrics(ctx); err != nil {
		t.Fatal(err)
	}
	if n := b1Count(t, s, `SELECT (SELECT COUNT(*) FROM metric_host) + (SELECT COUNT(*) FROM metric_containers) + (SELECT COUNT(*) FROM metric_container_samples)`); n != 0 {
		t.Fatalf("rows left after delete all: %d", n)
	}
}

func TestMetricsSeriesCap(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	rows := func(ts int64, names ...string) []MetricContainerRow {
		var out []MetricContainerRow
		for _, n := range names {
			out = append(out, MetricContainerRow{HostID: "local", Name: n, ContainerID: n, TS: ts, CPU: b1F(1)})
		}
		return out
	}
	if dropped, err := s.WriteTick(ctx, nil, rows(60, "a", "b", "c", "d"), 3); err != nil || dropped != 1 {
		t.Fatalf("dropped %d %v", dropped, err)
	}
	// Existing names are still written; new ones beyond the cap dropped.
	if dropped, err := s.WriteTick(ctx, nil, rows(120, "a", "b", "c", "e", "f"), 3); err != nil || dropped != 2 {
		t.Fatalf("dropped %d %v", dropped, err)
	}
	names, err := s.ContainerSeriesNames(ctx, "local")
	if err != nil || fmt.Sprint(names) != "[a b c]" {
		t.Fatalf("names %v %v", names, err)
	}
	if n := b1Count(t, s, `SELECT COUNT(*) FROM metric_container_samples`); n != 6 {
		t.Fatalf("samples %d", n)
	}
	if dropped, err := s.WriteTick(ctx, nil, rows(180, "z"), 0); err != nil || dropped != 1 {
		t.Fatalf("cap 0: %d %v", dropped, err)
	}
}

// 24 h at 60 s are 1440 samples; with step 240 they come back as 360
// four-minute averages, and NULLs stay NULL (not 0).
func TestMetricsBucketing(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	var hrows []MetricHostRow
	var crows []MetricContainerRow
	for i := range int64(1440) {
		ts := i * 60
		r := MetricHostRow{HostID: "local", TS: ts, CPU: b1F(float64(i % 4)), MemUsed: b1I(i)}
		if i%4 == 0 {
			r.NetRx = b1F(400)
		}
		hrows = append(hrows, r)
		crows = append(crows, MetricContainerRow{HostID: "local", Name: "web", ContainerID: "c", TS: ts, CPU: b1F(10)})
	}
	if _, err := s.WriteTick(ctx, hrows, crows, 10); err != nil {
		t.Fatal(err)
	}
	hist, err := s.HostHistory(ctx, "local", 0, 1440*60, 240)
	if err != nil || len(hist) != 360 {
		t.Fatalf("points %d %v", len(hist), err)
	}
	for i, p := range hist {
		if p.TS != int64(i)*240 || *p.CPU != 1.5 || *p.NetRx != 400 || p.NetTx != nil {
			t.Fatalf("bucket %d %+v", i, p)
		}
	}
	// Average of 0,1,2,3 = 1.5 rounds to 2.
	if *hist[0].MemUsed != 2 {
		t.Fatalf("mem %d", *hist[0].MemUsed)
	}
	// Step 60 over 24 h: only the newest 360 points.
	hist, err = s.HostHistory(ctx, "local", 0, 1440*60, 60)
	if err != nil || len(hist) != 360 || hist[0].TS != 1080*60 || hist[359].TS != 1439*60 {
		t.Fatalf("cap %d %v", len(hist), err)
	}
	ch, err := s.ContainerHistory(ctx, "local", "web", 0, 1440*60, 240)
	if err != nil || len(ch) != 360 || *ch[0].CPU != 10 || ch[0].MemUsed != nil {
		t.Fatalf("container buckets %d %v", len(ch), err)
	}
	spark, err := s.HostSpark(ctx, []string{"local", "nope"}, 1380*60)
	if err != nil || len(spark["local"]) != 60 || len(spark["nope"]) != 0 || spark["local"][0].TS != 1380*60 {
		t.Fatalf("spark %d %v", len(spark["local"]), err)
	}
	latest, err := s.LatestContainers(ctx, "local", 1380*60)
	if err != nil || len(latest) != 1 || len(latest[0].Samples) != 60 {
		t.Fatalf("latest %+v %v", latest, err)
	}
}

func TestMetricsSweep(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	var hrows []MetricHostRow
	var crows []MetricContainerRow
	for i := range int64(100) {
		hrows = append(hrows, MetricHostRow{HostID: "local", TS: i})
		crows = append(crows, MetricContainerRow{HostID: "local", Name: "web", ContainerID: "c", TS: i})
	}
	// "old" was last seen at 10: its series goes with the sweep.
	crows = append(crows, MetricContainerRow{HostID: "local", Name: "old", ContainerID: "o", TS: 10})
	if _, err := s.WriteTick(ctx, hrows, crows, 10); err != nil {
		t.Fatal(err)
	}
	deleted, err := s.SweepMetrics(ctx, 50, 7) // small batches
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 50+50+1+1 {
		t.Fatalf("deleted %d", deleted)
	}
	if n := b1Count(t, s, `SELECT COUNT(*) FROM metric_host WHERE ts < 50`); n != 0 {
		t.Fatalf("old host rows %d", n)
	}
	if n := b1Count(t, s, `SELECT COUNT(*) FROM metric_host`); n != 50 {
		t.Fatalf("host rows %d", n)
	}
	if n := b1Count(t, s, `SELECT COUNT(*) FROM metric_container_samples`); n != 50 {
		t.Fatalf("samples %d", n)
	}
	if names, _ := s.ContainerSeriesNames(ctx, "local"); fmt.Sprint(names) != "[web]" {
		t.Fatalf("series %v", names)
	}
}

// BenchmarkWriteTick writes 10 hosts × 100 containers per tick (the plan's
// target is well under 50 ms on the CI runner; logged, not asserted).
func BenchmarkWriteTick(b *testing.B) {
	ctx := context.Background()
	s, err := Open(b.TempDir() + "/b.db")
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	hostIDs := []string{"local"}
	for i := range 9 {
		id := fmt.Sprintf("%012d", i)
		if _, err := s.CreateHost(ctx, id, id); err != nil {
			b.Fatal(err)
		}
		hostIDs = append(hostIDs, id)
	}
	b.ResetTimer()
	start := time.Now()
	for n := range b.N {
		ts := int64(n) * 60
		var hrows []MetricHostRow
		var crows []MetricContainerRow
		for _, h := range hostIDs {
			hrows = append(hrows, MetricHostRow{HostID: h, TS: ts, CPU: b1F(1), MemUsed: b1I(1)})
			for c := range 100 {
				crows = append(crows, MetricContainerRow{HostID: h, Name: fmt.Sprintf("c%d", c), ContainerID: "x", TS: ts, CPU: b1F(1)})
			}
		}
		if _, err := s.WriteTick(ctx, hrows, crows, 200); err != nil {
			b.Fatal(err)
		}
	}
	b.Logf("%d ticks, %v per tick", b.N, time.Since(start)/time.Duration(b.N))
}
