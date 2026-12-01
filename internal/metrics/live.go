package metrics

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// The live hub: one poller per host while at least one browser watches
// it, shared by all its watchers. The poll period is the server's
// metricsLiveSeconds, never the browser's. Rates come from the poller's
// own consecutive reads. A slow watcher loses frames (its channel holds
// one, the newest), it never holds the poller up.

// Live period bounds (settings allow 1-30 s). minLive is a variable so
// tests can poll faster.
const maxLive = 30 * time.Second

var minLive = time.Second

// errClosed: Live after Run returned.
var errClosed = errors.New("live metrics are stopped")

type liveHub struct {
	mu      sync.Mutex
	total   int
	closed  bool
	pollers map[string]*poller
}

type poller struct {
	subs   map[*liveSub]struct{}
	cancel context.CancelFunc
	linger *time.Timer
}

type liveSub struct {
	ch   chan HostLive
	user int64 // 0: not counted per user
}

// MaxLivePerUser caps one user's live views of one host (on top of
// MaxLivePerHost and MaxLiveTotal), so one account cannot take every slot.
const MaxLivePerUser = 8

// Live subscribes to a host's live frames, sent every metricsLiveSeconds by
// one poller per host shared by all its subscribers. cancel unsubscribes
// (the poller stops 10 s after the last one leaves) and closes frames.
// ErrBusy beyond MaxLivePerHost or MaxLiveTotal subscribers. The caller has
// checked host access.
func (c *Collector) Live(hostID string) (frames <-chan HostLive, cancel func(), err error) {
	return c.LiveUser(hostID, 0)
}

// LiveUser is Live for the user userID (> 0), who may hold at most
// MaxLivePerUser subscriptions of the host; 0 means no per-user cap.
func (c *Collector) LiveUser(hostID string, userID int64) (frames <-chan HostLive, cancel func(), err error) {
	if c == nil {
		return nil, func() {}, errClosed
	}
	h := &c.live
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || c.base.Err() != nil {
		return nil, func() {}, errClosed
	}
	p := h.pollers[hostID]
	if h.total >= MaxLiveTotal || (p != nil && len(p.subs) >= MaxLivePerHost) {
		return nil, func() {}, ErrBusy
	}
	if p != nil && userID != 0 {
		n := 0
		for s := range p.subs {
			if s.user == userID {
				n++
			}
		}
		if n >= MaxLivePerUser {
			return nil, func() {}, ErrBusy
		}
	}
	if p == nil {
		ctx, stop := context.WithCancel(c.base)
		p = &poller{subs: map[*liveSub]struct{}{}, cancel: stop}
		h.pollers[hostID] = p
		go c.poll(ctx, hostID, p)
	}
	if p.linger != nil {
		p.linger.Stop()
		p.linger = nil
	}
	sub := &liveSub{ch: make(chan HostLive, 1), user: userID}
	p.subs[sub] = struct{}{}
	h.total++
	var once sync.Once
	return sub.ch, func() { once.Do(func() { c.unsubscribe(hostID, p, sub) }) }, nil
}

func (c *Collector) unsubscribe(hostID string, p *poller, sub *liveSub) {
	h := &c.live
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := p.subs[sub]; !ok {
		return
	}
	delete(p.subs, sub)
	h.total--
	close(sub.ch)
	if len(p.subs) > 0 || h.pollers[hostID] != p {
		return
	}
	p.linger = time.AfterFunc(c.liveLinger, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.pollers[hostID] == p && len(p.subs) == 0 {
			p.cancel()
			delete(h.pollers, hostID)
		}
	})
}

// closeAll stops every poller and closes every subscriber's channel.
func (h *liveHub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for id, p := range h.pollers {
		p.cancel()
		if p.linger != nil {
			p.linger.Stop()
		}
		for s := range p.subs {
			close(s.ch)
		}
		h.total -= len(p.subs)
		p.subs = map[*liveSub]struct{}{}
		delete(h.pollers, id)
	}
}

// broadcast hands f to every subscriber of p, replacing a frame a slow
// subscriber has not read yet.
func (h *liveHub) broadcast(p *poller, f HostLive) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range p.subs {
		f := f
		f.Notes = append([]string(nil), f.Notes...)
		select {
		case s.ch <- f:
			continue
		default:
		}
		select {
		case <-s.ch:
		default:
		}
		select {
		case s.ch <- f:
		default:
		}
	}
}

// pollers is the number of running pollers (tests).
func (h *liveHub) pollerCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.pollers)
}

func livePeriod(d time.Duration) time.Duration { return min(max(d, minLive), maxLive) }

// poll reads the host every live period until ctx ends.
func (c *Collector) poll(ctx context.Context, hostID string, p *poller) {
	var prev *hostSample
	for {
		period := livePeriod(c.cfg.Settings().MetricsLive())
		f := c.liveFrame(ctx, hostID, &prev, period)
		if ctx.Err() != nil {
			return
		}
		c.live.broadcast(p, f)
		t := time.NewTimer(period)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// liveFrame reads the host once.
func (c *Collector) liveFrame(ctx context.Context, hostID string, prev **hostSample, period time.Duration) HostLive {
	h, _, err := c.cfg.Hosts.Get(ctx, hostID)
	if errors.Is(err, hosts.ErrUnknownHost) {
		return HostLive{Type: FrameError, Message: "this host was removed"}
	}
	if err != nil {
		return HostLive{Type: FrameError, Message: cleanNote(err.Error())}
	}
	if h.Status != hosts.Online && h.Kind != hosts.KindLocal {
		msg := h.Error
		if msg == "" {
			msg = "the host is " + string(h.Status)
		}
		return HostLive{Type: FrameError, Message: cleanNote(msg)}
	}
	pctx, cancel := context.WithTimeout(ctx, min(period+time.Second, 5*time.Second))
	defer cancel()
	now := c.now()
	cnt, err := c.cfg.Probe(h).Counters(pctx)
	if err == nil {
		err = cnt.Check()
	}
	if err != nil {
		return HostLive{Type: FrameError, Message: probeNote(err)}
	}
	cur := hostSample{at: now, c: cnt}
	cpu, rx, tx, _ := hostRates(*prev, cur, period)
	*prev = &cur
	point := hostPoint(now.Unix(), cnt, cpu, rx, tx)
	point.Running = c.runningCount(hostID, interval(c.cfg.Settings()))
	if d := c.dataRootDisk(hostID); d != nil {
		used, total := d.Used, d.Total
		point.DiskUsed, point.DiskTotal = &used, &total
	}
	notes := append([]string{}, cnt.Notes...)
	return HostLive{Type: FrameSample, HostPoint: point, Source: cnt.Source, Notes: notes}
}
