package metrics

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Config wires the collector.
type Config struct {
	Store *store.Store
	Hosts hosts.Registry
	// Probe returns a host's probe (server.SelectHostProbe: local, agent or
	// unsupported).
	Probe func(hosts.Host) hostprobe.Probe
	// Settings returns the current server settings; read at every tick.
	Settings func() settings.Server
	Logger   *slog.Logger
	// Now is the clock; nil means time.Now. Tests drive ticks with it.
	Now func() time.Time
}

// Tick and sweep tuning.
const (
	statsAtOnce    = 4                // stats calls per host at the same time
	sweepEvery     = 10 * time.Minute // retention sweep
	sweepBatch     = 5000
	diskTimeout    = 2 * time.Minute
	minInterval    = time.Second
	countsFreshFor = 3 // intervals a tick's running count is used by live frames
)

// Collector samples every online host once per interval and runs the live
// hub. It is safe for concurrent use; a nil *Collector is valid and does
// nothing (Live fails).
//
// A tick reads every online host at the same time (each within half
// the interval): the host's counters through its probe, and the running
// containers' one-shot stats through its engine (at most
// metricsMaxContainersPerHost of them). Rates come from the previous read
// of the same host (same boot) or container ID; the first read is a
// baseline. The rows are written in one transaction with the tick's
// timestamp from the server's clock, so a host adds at most one row per
// series per tick whatever it answers.
type Collector struct {
	cfg Config

	base     context.Context // ends when Run returns: disk helpers, live pollers
	stopBase context.CancelFunc
	wg       sync.WaitGroup // tick, sweep and disk goroutines

	ticking  atomic.Bool
	sweeping atomic.Bool

	mu       sync.Mutex
	hostPrev map[string]hostSample
	ctrPrev  map[string]map[string]ctrSample // host → container ID
	status   map[string]hostStatus
	disk     map[string]*diskState
	missed   map[string]bool // hosts that missed the last tick's deadline

	live liveHub
	// liveLinger is how long a poller outlives its last subscriber.
	liveLinger time.Duration
}

// hostStatus is what the last tick learned about a host besides samples.
type hostStatus struct {
	source string   // hostprobe.SourceHost | SourceContainer | "" (no answer)
	notes  []string // probe notes or the probe's error
	// running are the running containers when they could last be counted, at
	// runningAt (nil: never).
	running   *int
	runningAt time.Time
}

// New returns a collector; call Run to start it.
func New(c Config) *Collector {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Settings == nil {
		def := settings.Defaults()
		c.Settings = func() settings.Server { return def }
	}
	if c.Probe == nil {
		c.Probe = func(hosts.Host) hostprobe.Probe { return hostprobe.Unsupported("") }
	}
	base, stop := context.WithCancel(context.Background())
	return &Collector{
		cfg: c, base: base, stopBase: stop,
		hostPrev: map[string]hostSample{}, ctrPrev: map[string]map[string]ctrSample{},
		status: map[string]hostStatus{}, disk: map[string]*diskState{},
		live:       liveHub{pollers: map[string]*poller{}},
		liveLinger: 10 * time.Second,
	}
}

func (c *Collector) now() time.Time { return c.cfg.Now() }

// interval is the settings' interval, at least minInterval.
func interval(s settings.Server) time.Duration { return max(s.MetricsInterval(), minInterval) }

// settingsRecheck is how often a wait for the next tick re-reads the
// interval, so a changed setting applies within seconds instead of after the
// old interval. A variable for tests.
var settingsRecheck = 5 * time.Second

// waitNextTick sleeps until the next whole interval boundary. It re-reads the
// interval at least every settingsRecheck and re-aims when it changed. False
// when ctx ended.
func (c *Collector) waitNextTick(ctx context.Context) bool {
	for {
		iv := interval(c.cfg.Settings())
		now := c.now()
		ivs := int64(iv / time.Second)
		next := time.Unix((now.Unix()/ivs+1)*ivs, 0)
		wait := next.Sub(now)
		last := wait <= settingsRecheck
		if !last {
			wait = settingsRecheck
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return false
		case <-t.C:
		}
		if last {
			return true
		}
	}
}

// Run ticks (and sweeps every 10 minutes) until ctx ends, then returns
// once its goroutines (a running tick, sweep or disk helper, live pollers)
// have stopped.
func (c *Collector) Run(ctx context.Context) {
	if c == nil {
		<-ctx.Done()
		return
	}
	defer func() {
		c.stopBase()
		c.live.closeAll()
		c.wg.Wait()
	}()
	stopOnEnd := context.AfterFunc(ctx, c.stopBase)
	defer stopOnEnd()

	c.startSweep(ctx)
	lastSweep := c.now()
	for {
		if !c.waitNextTick(ctx) {
			return
		}
		if c.now().Sub(lastSweep) >= sweepEvery {
			c.startSweep(ctx)
			lastSweep = c.now()
		}
		if !c.cfg.Settings().MetricsEnabled {
			continue
		}
		if !c.ticking.CompareAndSwap(false, true) {
			c.cfg.Logger.Warn("metrics: the previous tick is still running; this tick is skipped")
			continue
		}
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			defer c.ticking.Store(false)
			c.tick(ctx)
		}()
	}
}

func (c *Collector) startSweep(ctx context.Context) {
	if c.cfg.Store == nil || !c.sweeping.CompareAndSwap(false, true) {
		return
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer c.sweeping.Store(false)
		c.sweep(ctx)
	}()
}

// sweep deletes history older than the retention.
func (c *Collector) sweep(ctx context.Context) {
	before := c.now().Add(-c.cfg.Settings().MetricsRetention()).Unix()
	n, err := c.cfg.Store.SweepMetrics(ctx, before, sweepBatch)
	if err != nil && ctx.Err() == nil {
		c.cfg.Logger.Error("metrics: retention sweep", "err", err)
		return
	}
	if n > 0 {
		c.cfg.Logger.Debug("metrics: retention sweep", "deleted", n)
	}
}

// hostResult is what one host contributed to a tick.
type hostResult struct {
	id        string
	done      bool // finished within the host's deadline
	hostRow   *store.MetricHostRow
	ctrRows   []store.MetricContainerRow
	hostPrev  *hostSample          // the new previous read (nil: keep the old one)
	ctrPrev   map[string]ctrSample // the new previous container reads
	status    hostStatus
	hasStatus bool
	missed    bool // missed its deadline
}

// tick samples every online host once and writes the rows.
func (c *Collector) tick(ctx context.Context) {
	s := c.cfg.Settings()
	iv := interval(s)
	ctx, cancel := context.WithTimeout(ctx, iv*9/10)
	defer cancel()
	now := c.now()
	ivs := int64(iv / time.Second)
	ts := now.Unix() / ivs * ivs

	list := c.cfg.Hosts.List(ctx)
	results := make([]hostResult, len(list))
	// Online hosts, those that missed the last tick's deadline last, so
	// slow or hostile hosts cannot take the slots of healthy ones.
	c.mu.Lock()
	missedLast := c.missed
	c.mu.Unlock()
	var queue []int
	for i, h := range list {
		results[i].id = h.ID
		if h.Status == hosts.Online {
			queue = append(queue, i)
		}
	}
	slices.SortStableFunc(queue, func(a, b int) int {
		ma, mb := missedLast[list[a].ID], missedLast[list[b].ID]
		switch {
		case ma == mb:
			return 0
		case mb:
			return -1
		}
		return 1
	})
	work := make(chan int, len(queue))
	for _, i := range queue {
		work <- i
	}
	close(work)
	var wg sync.WaitGroup
	// Every online host starts at once, each with its own deadline, so a
	// slow host costs only its own goroutine and never delays another.
	for range len(queue) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				if ctx.Err() != nil {
					return
				}
				h := list[i]
				hctx, hcancel := context.WithTimeout(ctx, iv/2)
				r := c.collectHost(hctx, h, ts, now, s)
				missed := hctx.Err() != nil
				hcancel()
				if missed {
					c.cfg.Logger.Warn("metrics: host missed its deadline; skipped this tick", "host", h.ID)
					results[i].missed = true
					continue
				}
				r.done = true
				results[i] = r
			}
		}()
	}
	wg.Wait()

	var hostRows []store.MetricHostRow
	var ctrRows []store.MetricContainerRow
	seen := map[string]bool{}
	missed := map[string]bool{}
	c.mu.Lock()
	for _, r := range results {
		seen[r.id] = true
		if r.missed {
			missed[r.id] = true
		}
		if !r.done {
			continue
		}
		if r.hostPrev != nil {
			c.hostPrev[r.id] = *r.hostPrev
		}
		if r.ctrPrev != nil {
			c.ctrPrev[r.id] = r.ctrPrev
		}
		if r.hasStatus {
			if last := c.status[r.id]; r.status.running == nil {
				r.status.running, r.status.runningAt = last.running, last.runningAt
			}
			c.status[r.id] = r.status
		}
		if r.hostRow != nil {
			hostRows = append(hostRows, *r.hostRow)
		}
		ctrRows = append(ctrRows, r.ctrRows...)
	}
	c.missed = missed
	for id := range c.hostPrev {
		if !seen[id] {
			delete(c.hostPrev, id)
		}
	}
	for id := range c.ctrPrev {
		if !seen[id] {
			delete(c.ctrPrev, id)
		}
	}
	for id := range c.status {
		if !seen[id] {
			delete(c.status, id)
		}
	}
	for id := range c.disk {
		if !seen[id] && !c.disk[id].running {
			delete(c.disk, id)
		}
	}
	c.mu.Unlock()

	if c.cfg.Store == nil || (len(hostRows) == 0 && len(ctrRows) == 0) {
		return
	}
	dropped, err := c.cfg.Store.WriteTick(ctx, hostRows, ctrRows, 2*max(s.MetricsMaxContainersPerHost, 0))
	if err != nil {
		if ctx.Err() == nil {
			c.cfg.Logger.Error("metrics: write tick", "err", err)
		}
		return
	}
	if dropped > 0 {
		c.cfg.Logger.Warn("metrics: container series limit reached; new containers are not recorded", "dropped", dropped)
	}
}

// collectHost reads one host. It does not touch the collector's state
// (the tick commits the result only when the host met its deadline).
func (c *Collector) collectHost(ctx context.Context, h hosts.Host, ts int64, now time.Time, s settings.Server) hostResult {
	iv := interval(s)
	res := hostResult{id: h.ID, hasStatus: true, status: hostStatus{notes: []string{}}}
	c.mu.Lock()
	var prevHost *hostSample
	if p, ok := c.hostPrev[h.ID]; ok {
		prevHost = &p
	}
	prevCtr := c.ctrPrev[h.ID]
	c.mu.Unlock()

	// Host counters.
	cnt, err := c.cfg.Probe(h).Counters(ctx)
	if err == nil {
		err = cnt.Check()
	}
	var point *HostPoint
	if err != nil {
		res.status.notes = []string{probeNote(err)}
	} else {
		cur := hostSample{at: now, c: cnt}
		res.hostPrev = &cur
		res.status.source = cnt.Source
		res.status.notes = append(res.status.notes, cnt.Notes...)
		if cpu, rx, tx, ok := hostRates(prevHost, cur, iv); ok {
			p := hostPoint(ts, cnt, cpu, rx, tx)
			point = &p
		}
	}

	// Containers.
	_, api, gerr := c.cfg.Hosts.Get(ctx, h.ID)
	if gerr != nil {
		api = nil
	}
	var running *int // nil: the containers could not be listed
	if api != nil {
		var rows []store.MetricContainerRow
		var next map[string]ctrSample
		running, rows, next = c.collectContainers(ctx, h, api, ts, now, s, prevCtr)
		res.ctrRows, res.ctrPrev = rows, next
		c.maybeDisk(h, api, s, now)
		// Without the host's /proc the values are the container's view:
		// the host's on a standard engine, but not under LXCFS or
		// sysbox. Say so when the memory differs from the engine's.
		if err == nil && cnt.Source == hostprobe.SourceContainer {
			if info, ierr := api.Info(ctx); ierr == nil && memDiffers(cnt.MemTotal, info.MemTotal) {
				res.status.notes = append(res.status.notes, NoteContainerView)
			}
		}
	}
	if running != nil {
		res.status.running, res.status.runningAt = running, now
	}

	if point != nil {
		point.Running = running
		if d := c.dataRootDisk(h.ID); d != nil {
			used, total := d.Used, d.Total
			point.DiskUsed, point.DiskTotal = &used, &total
		}
		res.hostRow = &store.MetricHostRow{
			HostID: h.ID, TS: ts, CPU: point.CPU, Load1: point.Load1, NetRx: point.NetRx, NetTx: point.NetTx,
			MemUsed: point.MemUsed, MemTotal: point.MemTotal, SwapUsed: point.SwapUsed, SwapTotal: point.SwapTotal,
			DiskUsed: point.DiskUsed, DiskTotal: point.DiskTotal, Running: point.Running,
		}
	}
	return res
}

// NoteContainerView: the probe read the container's own /proc and its
// memory differs from the engine's (LXCFS, sysbox, a memory limit view).
const NoteContainerView = `CPU, load and memory are the container's own view, not the host's: add "` +
	hostprobe.ComposeLine + `" under volumes for the host's values`

// memDiffers reports whether a probe's memory total and the engine's
// differ by more than 5 %.
func memDiffers(probe uint64, engine int64) bool {
	if engine <= 0 || probe == 0 {
		return false
	}
	p, e := float64(probe), float64(engine)
	return p < e*0.95 || p > e*1.05
}

// probeNote is the note shown for a probe error.
func probeNote(err error) string {
	switch {
	case errors.Is(err, hostprobe.ErrNotSupported):
		return hostprobe.ErrNotSupported.Error()
	case errors.Is(err, hostprobe.ErrUnavailable):
		return cleanNote(err.Error())
	}
	return cleanNote("host metrics could not be read: " + err.Error())
}

// cleanNote makes a text fit a note: printable characters only, at most
// hostprobe.MaxNoteBytes bytes.
func cleanNote(s string) string {
	var b strings.Builder
	for _, r := range s {
		// The same rule as hostprobe's notes: printable runes only (no
		// controls, format, bidi, separators, invisible or tag
		// characters); U+FFFD marks invalid UTF-8.
		if !unicode.IsPrint(r) || r == utf8.RuneError {
			r = ' '
		}
		if b.Len()+len(string(r)) > hostprobe.MaxNoteBytes {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// collectContainers samples the running containers of a host: valid
// names only, those with a stored series first, at most the per-host cap.
// running is nil when the engine did not list its containers.
func (c *Collector) collectContainers(ctx context.Context, h hosts.Host, api docker.API, ts int64, now time.Time, s settings.Server, prev map[string]ctrSample) (running *int, rows []store.MetricContainerRow, next map[string]ctrSample) {
	list, err := api.ListContainers(ctx, false)
	if err != nil {
		return nil, nil, nil
	}
	running = new(int)
	type ctr struct{ id, name string }
	var cands []ctr
	seenIDs := map[string]bool{}
	for _, x := range list {
		if x.State != "running" || seenIDs[x.ID] {
			continue
		}
		seenIDs[x.ID] = true
		*running++
		name := strings.TrimPrefix(x.Name, "/")
		if x.Labels[docker.HelperLabel] != "" || !validate.ContainerName(name) || !reContainerID.MatchString(x.ID) {
			continue
		}
		cands = append(cands, ctr{id: x.ID, name: name})
	}
	limit := max(s.MetricsMaxContainersPerHost, 0)
	if limit == 0 || len(cands) == 0 {
		return running, nil, map[string]ctrSample{}
	}
	known := map[string]bool{}
	if c.cfg.Store != nil {
		if names, err := c.cfg.Store.ContainerSeriesNames(ctx, h.ID); err == nil {
			for _, n := range names {
				known[n] = true
			}
		}
	}
	slices.SortFunc(cands, func(a, b ctr) int {
		if ka, kb := known[a.name], known[b.name]; ka != kb {
			if ka {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.id, b.id))
	})
	if len(cands) > limit {
		cands = cands[:limit]
	}

	iv := interval(s)
	next = make(map[string]ctrSample, len(cands))
	var mu sync.Mutex
	sem := make(chan struct{}, statsAtOnce)
	var wg sync.WaitGroup
	for _, x := range cands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			sc, err := api.ContainerStatsOnce(ctx, x.id)
			if err != nil {
				return
			}
			cur := ctrSample{at: now, c: sc}
			var p *ctrSample
			if old, ok := prev[x.id]; ok {
				p = &old
			}
			point, ok := containerRates(p, cur, iv)
			mu.Lock()
			defer mu.Unlock()
			next[x.id] = cur
			if !ok {
				return
			}
			rows = append(rows, store.MetricContainerRow{
				HostID: h.ID, Name: x.name, ContainerID: x.id, TS: ts,
				CPU: point.CPU, MemUsed: point.MemUsed, MemLimit: point.MemLimit,
				NetRx: point.NetRx, NetTx: point.NetTx, BlkRead: point.BlkRead, BlkWrite: point.BlkWrite,
			})
		}()
	}
	wg.Wait()
	slices.SortFunc(rows, func(a, b store.MetricContainerRow) int { return cmp.Compare(a.Name, b.Name) })
	return running, rows, next
}

// HostStatus returns what the last tick learned about a host: the probe's
// source ("" without an answer) and the notes to show (probe notes, the
// probe's error, the disk helper's problem).
func (c *Collector) HostStatus(hostID string) (source string, notes []string) {
	if c == nil {
		return "", nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.status[hostID]
	notes = append([]string{}, st.notes...)
	if d := c.disk[hostID]; d != nil && d.note != "" {
		notes = append(notes, d.note)
	}
	return st.source, notes
}

// runningCount is the running containers of the host's last tick that could
// count them, if recent.
func (c *Collector) runningCount(hostID string, iv time.Duration) *int {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.status[hostID]
	if !ok || st.running == nil || c.now().Sub(st.runningAt) > countsFreshFor*iv {
		return nil
	}
	n := *st.running
	return &n
}
