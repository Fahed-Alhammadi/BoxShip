package server

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/metrics"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Metrics API (Milestone 5): the home dashboard summary, a host's history,
// its container table and one container's history (by name, so it
// survives a recreate). Every host route resolves the host with hostFor
// (access check); the summary lists only the hosts the caller may use.
// The numbers come from the store (written by the collector) and the
// collector's in-memory state (disk, probe notes); s.Metrics may be nil
// (no collector: no disk, no notes).

// Summary tuning.
const (
	summaryCountsTTL    = 15 * time.Second // running/stopped counts per host
	summaryHostTimeout  = 3 * time.Second  // per host: list containers, GPU info
	summaryHostsAtOnce  = 8
	summarySparkMinutes = 60
)

// metricsState is the metrics area's server state. Its zero value is ready
// to use.
type metricsState struct {
	mu     sync.Mutex
	counts map[string]countsEntry
}

type countsEntry struct {
	at               time.Time
	running, stopped int
}

// hostCounts returns the running and stopped containers of an online host,
// cached for summaryCountsTTL.
func (s *server) hostCounts(ctx context.Context, hostID string, api docker.API) (running, stopped int, ok bool) {
	st := &s.metricsState
	st.mu.Lock()
	e, hit := st.counts[hostID]
	st.mu.Unlock()
	if hit && s.now().Sub(e.at) < summaryCountsTTL {
		return e.running, e.stopped, true
	}
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return 0, 0, false
	}
	for _, c := range list {
		if c.Labels[docker.HelperLabel] != "" {
			continue
		}
		if c.State == "running" {
			running++
		} else {
			stopped++
		}
	}
	st.mu.Lock()
	if st.counts == nil {
		st.counts = map[string]countsEntry{}
	}
	st.counts[hostID] = countsEntry{at: s.now(), running: running, stopped: stopped}
	st.mu.Unlock()
	return running, stopped, true
}

// gpuCount is the number of GPUs a host reports (0: none or unknown).
func gpuCount(g GPUInfo) int {
	if len(g.Devices) > 0 {
		return len(g.Devices)
	}
	if !g.Available {
		return 0
	}
	n := 0
	for _, id := range g.CDI {
		if !strings.HasSuffix(id, "=all") {
			n++
		}
	}
	return n
}

func (s *server) handleMetricsSummary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := s.settings()
	u, _ := currentUser(ctx)
	visible, err := s.visibleHosts(ctx, u, s.Hosts.List(ctx))
	if err != nil {
		s.Logger.Error("list accessible hosts", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	ids := make([]string, len(visible))
	for i, h := range visible {
		ids[i] = h.ID
	}
	spark, err := s.Store.HostSpark(ctx, ids, s.now().Add(-summarySparkMinutes*time.Minute).Unix())
	if err != nil {
		s.Logger.Error("read metrics", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	out := make([]metrics.HostSummary, len(visible))
	sem := make(chan struct{}, summaryHostsAtOnce)
	var wg sync.WaitGroup
	for i, h := range visible {
		sum := metrics.HostSummary{HostID: h.ID, CPU: []float64{}, Mem: []float64{}, Disk: []metrics.Disk{}, Notes: []string{}}
		rows := spark[h.ID]
		for _, row := range rows {
			if row.CPU != nil {
				sum.CPU = append(sum.CPU, *row.CPU)
			}
			if row.MemUsed != nil && row.MemTotal != nil && *row.MemTotal > 0 {
				sum.Mem = append(sum.Mem, float64(*row.MemUsed)/float64(*row.MemTotal)*100)
			}
		}
		if len(rows) > 0 {
			p := metrics.HostPointOf(rows[len(rows)-1])
			sum.Latest = &p
		}
		if d := s.Metrics.Disk(h.ID); d != nil {
			sum.Disk = d
			// The newest helper result wins over the last stored row's
			// (rows written before the first helper run have none).
			if sum.Latest != nil {
				used, total := d[0].Used, d[0].Total
				sum.Latest.DiskUsed, sum.Latest.DiskTotal = &used, &total
			}
		}
		if _, notes := s.Metrics.HostStatus(h.ID); notes != nil {
			sum.Notes = notes
		}
		out[i] = sum
		if h.Status != hosts.Online {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			hctx, cancel := context.WithTimeout(ctx, summaryHostTimeout)
			defer cancel()
			_, api, err := s.Hosts.Get(hctx, h.ID)
			if err != nil || api == nil {
				return
			}
			if run, stop, ok := s.hostCounts(hctx, h.ID, api); ok {
				out[i].Running, out[i].Stopped = run, stop
			}
			out[i].GPUs = gpuCount(s.gpuInfo(hctx, h, api))
		}()
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, metrics.Summary{
		Enabled: v.MetricsEnabled, Interval: v.MetricsIntervalSeconds, RetentionHours: v.MetricsRetentionHours, Hosts: out,
	})
}

func (s *server) handleMetricsDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteAllMetrics(r.Context()); err != nil {
		s.Logger.Error("delete metrics history", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	u, _ := currentUser(r.Context())
	s.Logger.Info("metrics history deleted", "by", u.ID)
	w.WriteHeader(http.StatusNoContent)
}

// metricsRange reads ?range= (default 24h); on error it writes 400.
func metricsRange(w http.ResponseWriter, r *http.Request) (name string, d time.Duration, ok bool) {
	name = r.URL.Query().Get("range")
	d, ok = validate.MetricsRange(name)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid range: use one of "+strings.Join(validate.MetricsRanges, ", "))
		return "", 0, false
	}
	if name == "" {
		name = validate.DefaultMetricsRange
	}
	return name, d, true
}

// historyWindow is the bucket size and window of a history request.
func (s *server) historyWindow(d time.Duration) (step int, from, to int64) {
	step = metrics.HistoryStep(s.settings().MetricsInterval(), d)
	from, to = metrics.HistoryWindow(s.now(), d, step)
	return step, from, to
}

func (s *server) handleHostMetrics(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	name, d, ok := metricsRange(w, r)
	if !ok {
		return
	}
	step, from, to := s.historyWindow(d)
	rows, err := s.Store.HostHistory(r.Context(), h.ID, from, to, step)
	if err != nil {
		s.Logger.Error("read host metrics", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	source, notes := s.Metrics.HostStatus(h.ID)
	if notes == nil {
		notes = []string{}
	}
	disk := s.Metrics.Disk(h.ID)
	if disk == nil {
		disk = []metrics.Disk{}
	}
	writeJSON(w, http.StatusOK, metrics.HostMetrics{
		Host:   metrics.History[metrics.HostPoint]{Range: name, Step: step, Points: metrics.HostPoints(rows)},
		Disk:   disk,
		Source: source,
		Notes:  notes,
	})
}

func (s *server) handleContainerMetricsList(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	series, err := s.Store.LatestContainers(r.Context(), h.ID, s.now().Add(-summarySparkMinutes*time.Minute).Unix())
	if err != nil {
		s.Logger.Error("read container metrics", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := make([]metrics.ContainerRow, 0, len(series))
	for _, sr := range series {
		row := metrics.ContainerRow{Name: sr.Name, ContainerID: sr.ContainerID, CPU: []float64{}}
		for _, smp := range sr.Samples {
			if smp.CPU != nil {
				row.CPU = append(row.CPU, *smp.CPU)
			}
		}
		if n := len(sr.Samples); n > 0 {
			p := metrics.ContainerPointOf(sr.Samples[n-1])
			row.Latest = &p
		}
		out = append(out, row)
	}
	// Busiest first; containers without a recent sample last.
	slices.SortStableFunc(out, func(a, b metrics.ContainerRow) int {
		ca, cb := -1.0, -1.0
		if a.Latest != nil && a.Latest.CPU != nil {
			ca = *a.Latest.CPU
		}
		if b.Latest != nil && b.Latest.CPU != nil {
			cb = *b.Latest.CPU
		}
		return cmp.Or(cmp.Compare(cb, ca), cmp.Compare(a.Name, b.Name))
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleContainerMetrics(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	if !validate.ContainerName(name) {
		writeError(w, http.StatusNotFound, "unknown container")
		return
	}
	name = strings.TrimPrefix(name, "/")
	rng, d, ok := metricsRange(w, r)
	if !ok {
		return
	}
	step, from, to := s.historyWindow(d)
	rows, err := s.Store.ContainerHistory(r.Context(), h.ID, name, from, to, step)
	if err != nil {
		s.Logger.Error("read container metrics", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, metrics.History[metrics.ContainerPoint]{Range: rng, Step: step, Points: metrics.ContainerPoints(rows)})
}
