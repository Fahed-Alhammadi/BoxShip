package server

// Live events from the hosts themselves: what changed in each Docker engine
// ("engine") and each host's status ("host").
//
// One goroutine (watchEngines) keeps the list of hosts current and runs one
// followEngine per online host, which reads that engine's own event stream.
// For an agent host the stream travels over the tunnel like every other
// engine request, so agents of any 1.x version work. All of it runs only
// while a live stream is open, and for a short time after the last closes.
//
// Agents are untrusted: nothing of an event is passed on but its kind and a
// checked container ID, a host never causes more than one engine event per
// second, and a flood is read at a limited rate.

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

const (
	engineMaxIDs    = 32   // container IDs per event; more are sent as "any"
	engineMaxPerSec = 2000 // engine events read per host and second
)

// engineTiming is a struct so tests can shorten it.
type engineTiming struct {
	linger   time.Duration // keep watching this long after the last stream closed
	poll     time.Duration // look at the hosts at least this often (the local engine has no other signal)
	gap      time.Duration // and at most this often
	quiet    time.Duration // send a change once nothing more came for this long …
	longest  time.Duration // … or this long after the first; also the least time between two events of a host
	open     time.Duration // an engine must accept the subscription within this
	retryMin time.Duration
	retryMax time.Duration
	stable   time.Duration // a stream that lasted this long starts the retries from retryMin again
}

var defaultEngineTiming = engineTiming{
	linger: time.Minute, poll: 10 * time.Second, gap: time.Second,
	quiet: 250 * time.Millisecond, longest: time.Second,
	open: 15 * time.Second, retryMin: time.Second, retryMax: 30 * time.Second, stable: time.Minute,
}

// engineWatch is what is known about each host while live streams are open.
type engineWatch struct {
	timing engineTiming
	wake   chan struct{} // capacity 1: look at the hosts (and the open streams) again

	mu    sync.Mutex
	hosts map[string]*watchedHost
	wg    sync.WaitGroup // the followEngine goroutines
}

type watchedHost struct {
	seen     hostSeen
	run      *engineRun // nil: the host is not online
	watching bool       // run's event stream is open
}

// hostSeen is what a page shows of a host's connection; any difference is
// worth an event.
type hostSeen struct {
	status    hosts.Status
	err       string
	connected time.Time // an agent that reconnected may have been updated
}

type engineRun struct{ cancel context.CancelFunc }

func newEngineWatch() *engineWatch {
	return &engineWatch{timing: defaultEngineTiming, wake: make(chan struct{}, 1), hosts: map[string]*watchedHost{}}
}

// poke makes watchEngines look again soon. It never blocks.
func (w *engineWatch) poke() {
	if w == nil {
		return // a bare server in tests
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func hostEvent(id string, h *watchedHost) liveEvent {
	watching := h.watching
	return liveEvent{Type: liveHost, HostID: id, Status: string(h.seen.status), Watching: &watching}
}

// snapshot is a host event for each known host, for a stream that just
// opened: it must know which hosts' events are being read.
func (w *engineWatch) snapshot() []liveEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]liveEvent, 0, len(w.hosts))
	for id, h := range w.hosts {
		out = append(out, hostEvent(id, h))
	}
	slices.SortFunc(out, func(a, b liveEvent) int { return strings.Compare(a.HostID, b.HostID) })
	return out
}

// watchEngines runs until ctx ends.
func (s *server) watchEngines(ctx context.Context) {
	w := s.engines
	defer w.stopAll()
	// When the last stream closed. Nothing is watched before the first one.
	idleSince := time.Now().Add(-w.timing.linger)
	for {
		wait := w.timing.poll
		if s.live.count() > 0 {
			idleSince = time.Time{}
		} else {
			if idleSince.IsZero() {
				idleSince = time.Now()
			}
			left := w.timing.linger - time.Since(idleSince)
			if left <= 0 {
				w.stopAll()
				select { // nothing to do until a stream opens
				case <-ctx.Done():
					return
				case <-w.wake:
				}
				continue
			}
			wait = min(wait, left)
		}
		s.lookAtHosts(ctx)
		// The gap keeps a host that connects and drops all the time from
		// keeping this loop (and every page) busy.
		if !sleep(ctx, min(w.timing.gap, wait)) {
			return
		}
		t := time.NewTimer(max(0, wait-w.timing.gap))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-w.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

// sleep waits for d; false when ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// stopAll ends every engine stream and forgets the hosts.
func (w *engineWatch) stopAll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, h := range w.hosts {
		if h.run != nil {
			h.run.cancel()
		}
		delete(w.hosts, id)
	}
}

// lookAtHosts compares the hosts with what was known: it publishes every
// difference and starts or stops reading their engines' events.
func (s *server) lookAtHosts(ctx context.Context) {
	w := s.engines
	if s.LocalHost != nil && w.down(hosts.LocalID) {
		s.LocalHost.Refresh() // notice at once when the engine is back
	}
	list := s.Hosts.List(ctx)
	if ctx.Err() != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	present := make(map[string]bool, len(list))
	for _, h := range list {
		present[h.ID] = true
		now := hostSeen{status: h.Status, err: h.Error}
		if h.Agent != nil && h.Agent.ConnectedAt != nil {
			now.connected = *h.Agent.ConnectedAt
		}
		wh := w.hosts[h.ID]
		changed := wh == nil
		if wh == nil {
			wh = &watchedHost{}
			w.hosts[h.ID] = wh
		}
		if wh.seen != now {
			wh.seen, changed = now, true
		}
		switch online := h.Status == hosts.Online; {
		case online && wh.run == nil:
			rctx, cancel := context.WithCancel(ctx)
			run := &engineRun{cancel: cancel}
			wh.run = run
			w.wg.Go(func() {
				defer cancel()
				s.followEngine(rctx, h.ID, run)
			})
		case !online && wh.run != nil:
			wh.run.cancel()
			wh.run, wh.watching, changed = nil, false, true
		}
		if changed {
			s.live.publish(hostEvent(h.ID, wh))
		}
	}
	for id, wh := range w.hosts {
		if !present[id] {
			if wh.run != nil {
				wh.run.cancel()
			}
			delete(w.hosts, id)
		}
	}
}

// down reports whether the host is known and was not online when last seen.
func (w *engineWatch) down(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	h := w.hosts[id]
	return h != nil && h.seen.status != hosts.Online
}

// setWatching records whether run's event stream is open, and publishes a
// change. A run that was replaced meanwhile changes nothing.
func (s *server) setWatching(id string, run *engineRun, on bool) {
	w := s.engines
	w.mu.Lock()
	defer w.mu.Unlock()
	h := w.hosts[id]
	if h == nil || h.run != run || h.watching == on {
		return
	}
	h.watching = on
	s.live.publish(hostEvent(id, h))
}

// followEngine reads the engine events of one host until ctx ends, and
// subscribes again when the stream breaks.
func (s *server) followEngine(ctx context.Context, id string, run *engineRun) {
	t := s.engines.timing
	changes := &engineChanges{quiet: t.quiet, longest: t.longest}
	retry := t.retryMin
	for {
		started := time.Now()
		s.readEngine(ctx, id, run, changes)
		if ctx.Err() != nil {
			return
		}
		s.setWatching(id, run, false)
		// The engine or the agent may be gone: look now, not at the next
		// regular check.
		if id == hosts.LocalID {
			if s.LocalHost != nil {
				s.LocalHost.Refresh()
			}
		} else if s.Hub != nil {
			s.Hub.Recheck(id)
		}
		s.engines.poke()
		if time.Since(started) >= t.stable {
			retry = t.retryMin
		}
		if !sleep(ctx, retry) {
			return
		}
		retry = min(2*retry, t.retryMax)
	}
}

// readEngine subscribes once and publishes the host's changes until the
// stream breaks or ctx ends.
func (s *server) readEngine(ctx context.Context, id string, run *engineRun, changes *engineChanges) {
	// Asked again each time: a reconnected agent has a new connection.
	h, api, err := s.Hosts.Get(ctx, id)
	if err != nil || h.Status != hosts.Online || api == nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	opened := make(chan struct{}, 1)
	events, errc := api.Events(ctx, docker.EventFilter{
		Types: engineEventTypes, Actions: engineEventActions,
		Opened: func() { opened <- struct{}{} },
	})
	openLimit := time.NewTimer(s.engines.timing.open)
	defer openLimit.Stop()
	due := time.NewTimer(time.Hour)
	defer due.Stop()
	resume := time.NewTimer(time.Hour)
	defer resume.Stop()
	in := events
	windowStart, count := time.Now(), 0
	for {
		var send <-chan time.Time
		if at, pending := changes.due(); pending {
			due.Reset(time.Until(at))
			send = due.C
		}
		select {
		case <-ctx.Done():
			return
		case <-errc:
			return
		case <-openLimit.C:
			return // never accepted
		case <-opened:
			openLimit.Stop()
			s.setWatching(id, run, true)
			// Whatever happened while nobody was reading.
			changes.addAll(time.Now())
		case <-send:
			ev, disk := changes.take(time.Now())
			if ctx.Err() != nil {
				return
			}
			if disk {
				s.dropDiskUsage(id)
			}
			ev.HostID = id
			s.live.publish(ev)
		case ev := <-in:
			now := time.Now()
			if now.Sub(windowStart) >= time.Second {
				windowStart, count = now, 0
			}
			if count++; count >= engineMaxPerSec {
				// Leave the rest in the connection until the second is over.
				in = nil
				resume.Reset(time.Until(windowStart.Add(time.Second)))
				changes.addAll(now)
				continue
			}
			if c, ok := engineChangeOf(ev); ok {
				changes.add(now, c)
			}
		case <-resume.C:
			in, windowStart, count = events, time.Now(), 0
			// The engine drops events for a reader that is too slow.
			changes.addAll(time.Now())
		}
	}
}

// Kinds of an engine event, as bits; engineKinds has their names.
type kindSet uint8

const (
	kindContainer kindSet = 1 << iota
	kindImage
	kindNetwork
	kindVolume
	kindAll = kindContainer | kindImage | kindNetwork | kindVolume
)

var engineKinds = []struct {
	bit  kindSet
	name string
}{{kindContainer, "container"}, {kindImage, "image"}, {kindNetwork, "network"}, {kindVolume, "volume"}}

// The engine events that change something a page shows, by type. Left out on
// purpose: exec_*, top, attach, resize and volume mounts (they happen all
// the time and change nothing).
var engineActions = map[string][]string{
	"container": {"create", "start", "die", "pause", "unpause", "rename", "update", "destroy", "oom", "commit", "prune"},
	"image":     {"create", "pull", "tag", "untag", "delete", "import", "load", "prune"},
	"network":   {"create", "connect", "disconnect", "destroy", "remove", "prune"},
	"volume":    {"create", "destroy", "prune"},
}

// engineHealth are the health results that matter; the engine also reports
// "running" for every single probe.
var engineHealth = []string{"starting", "healthy", "unhealthy"}

var (
	engineEventTypes   = []string{"container", "image", "network", "volume"}
	engineEventActions = func() []string {
		out := []string{"health_status"}
		for _, actions := range engineActions {
			out = append(out, actions...)
		}
		slices.Sort(out)
		return slices.Compact(out)
	}()
	fullContainerID = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// engineChange is what one engine event means to a page.
type engineChange struct {
	kinds kindSet
	id    string // the container, when kinds has kindContainer; "" = not known
	disk  bool   // the disk use changed
}

// engineChangeOf reads an engine event; ok is false for one that changes
// nothing a page shows. The engine was asked for the useful events only, but
// an agent may send anything.
func engineChangeOf(ev docker.Event) (c engineChange, ok bool) {
	if ev.Type == "container" {
		if health, is := strings.CutPrefix(ev.Action, "health_status: "); is {
			if !slices.Contains(engineHealth, health) {
				return c, false
			}
		} else if !slices.Contains(engineActions["container"], ev.Action) {
			return c, false
		}
	} else if !slices.Contains(engineActions[ev.Type], ev.Action) {
		return c, false
	}
	switch ev.Type {
	case "container":
		// BoxShip's own short-lived helpers come and go with every GPU
		// reading, disk check and folder view.
		if ev.Attributes[docker.HelperLabel] != "" {
			return c, false
		}
		c.kinds, c.id = kindContainer, containerID(ev.ActorID)
		if ev.Action == "commit" {
			c.kinds |= kindImage
		}
		c.disk = ev.Action == "create" || ev.Action == "destroy" || ev.Action == "commit" || ev.Action == "prune"
	case "image":
		c.kinds, c.disk = kindImage, true
	case "volume":
		c.kinds, c.disk = kindVolume, true
	case "network":
		c.kinds = kindNetwork
		if ev.Action == "connect" || ev.Action == "disconnect" {
			// The "none" network: every helper joins it, and nothing shows it.
			if ev.Attributes["type"] == "null" {
				return engineChange{}, false
			}
			c.kinds, c.id = c.kinds|kindContainer, containerID(ev.Attributes["container"])
		}
	}
	return c, true
}

func containerID(s string) string {
	if fullContainerID.MatchString(s) {
		return s
	}
	return ""
}

// engineChanges collects a host's changes into few events. Its size is
// bounded whatever the engine sends.
type engineChanges struct {
	quiet, longest time.Duration

	kinds       kindSet
	ids         []string // at most engineMaxIDs
	anyID       bool     // more, or a container that is not known: send no IDs
	disk        bool
	first, last time.Time // of the pending changes
	sent        time.Time
}

func (c *engineChanges) add(now time.Time, ch engineChange) {
	if c.kinds == 0 {
		c.first = now
	}
	c.last = now
	c.kinds |= ch.kinds
	c.disk = c.disk || ch.disk
	if ch.kinds&kindContainer == 0 || c.anyID || slices.Contains(c.ids, ch.id) {
		return
	}
	if ch.id == "" || len(c.ids) >= engineMaxIDs {
		c.anyID, c.ids = true, nil
		return
	}
	c.ids = append(c.ids, ch.id)
}

// addAll records that anything may have changed.
func (c *engineChanges) addAll(now time.Time) {
	c.add(now, engineChange{kinds: kindAll, disk: true})
}

// due is when the pending changes are to be sent; false without any.
func (c *engineChanges) due() (time.Time, bool) {
	if c.kinds == 0 {
		return time.Time{}, false
	}
	at := c.last.Add(c.quiet)
	if limit := c.first.Add(c.longest); at.After(limit) {
		at = limit
	}
	if !c.sent.IsZero() {
		if next := c.sent.Add(c.longest); at.Before(next) {
			at = next
		}
	}
	return at, true
}

// take returns the pending changes as an event (without its host) and
// starts over; disk says whether the measured disk use is out of date.
func (c *engineChanges) take(now time.Time) (ev liveEvent, disk bool) {
	ev = liveEvent{Type: liveEngine, IDs: c.ids}
	for _, k := range engineKinds {
		if c.kinds&k.bit != 0 {
			ev.Kinds = append(ev.Kinds, k.name)
		}
	}
	disk = c.disk
	*c = engineChanges{quiet: c.quiet, longest: c.longest, sent: now}
	return ev, disk
}
