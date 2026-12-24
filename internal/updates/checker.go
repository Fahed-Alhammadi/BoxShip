package updates

// The background digest checker (Milestone 6, spec §5.6 and §5.12). For
// each online host it groups the running containers (and every container
// of a BoxShip stack) by image reference and image ID, and compares
// the image's repo digests with the digest the registry has for the tag
// now:
//
//   - Docker Hub is asked by the server with HEAD requests only (Hub),
//     deduplicated across hosts within one run, unless the admin sends Hub
//     checks through each host's engine (settings.UpdatesHubThroughEngine).
//   - Every other registry is asked through the host's own engine
//     (GET /distribution/{ref}/json), so its daemon settings apply.
//
// Request discipline: two hosts at a time, two engine calls at a time per
// host, four Hub requests at a time (Hub), 20 s per call, a deadline per
// run, and a per-registry backoff after a rate limit. What one host's
// engine answers only ever changes that host's results: engine answers are
// never shared between hosts and the backoff of an engine path is kept per
// host, so a compromised agent cannot hold back or poison the checks of
// other hosts. Everything an engine returns is bounded and validated.

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// ErrTooSoon refuses a Check now within a minute of the last check (429).
// The error returned is a *TooSoonError, which says when to try again.
var ErrTooSoon = errors.New("checked less than a minute ago")

// errCheckRunning: a full check of the host is running already.
var errCheckRunning = errors.New("a check of this host is already running")

// ErrUnknownRef: no container on the host uses that image reference.
var ErrUnknownRef = errors.New("no container on this host uses that image")

// TooSoonError is ErrTooSoon with the time left until a check is allowed.
type TooSoonError struct{ RetryAfter time.Duration }

func (e *TooSoonError) Error() string        { return ErrTooSoon.Error() }
func (e *TooSoonError) Is(target error) bool { return target == ErrTooSoon }

// LoginsFunc returns the saved login the checker may use for registry
// (a normalised address: "docker.io", "ghcr.io", host[:port]) when
// checking hostID, or nil for anonymous. Owner decision 5: unshared
// (admin-only) logins only for the local host and the server's own Docker
// Hub requests (which the checker asks for as hosts.LocalID); agent hosts
// get shared logins only (ErrSharedLoginNeeded otherwise). Built by
// server.CheckerLogins.
type LoginsFunc func(ctx context.Context, registry, hostID string) (*stacks.Auth, error)

// Config configures the checker.
type Config struct {
	Store    *store.Store
	Hosts    hosts.Registry
	Hub      *Hub
	Logins   LoginsFunc
	Settings func() settings.Server
	Logger   *slog.Logger
	Now      func() time.Time // nil: time.Now
}

// Limits of the checker.
const (
	firstRunDelay        = 2 * time.Minute
	checkNowEvery        = time.Minute
	settingsPoll         = time.Minute
	hostsAtOnce          = 2
	engineCallsPerHost   = 2
	defaultCallTimeout   = 20 * time.Second
	maxRunDeadline       = 30 * time.Minute
	maxContainersPerHost = 1000
	maxHubPerHost        = 250
	maxHubPerHostNow     = 50 // in a Check now run
	checkSaveTimeout     = 30 * time.Second
	maxNameText          = 256
)

// Checker runs the background digest checks and keeps their results.
type Checker struct {
	cfg     Config
	backoff Backoff
	slots   chan struct{} // hosts checked at once

	// Overridable by tests.
	callTimeout   time.Duration
	runDeadline   time.Duration // 0: min(interval/2, 30 min)
	maxContainers int
	maxHub        int
	maxHubNow     int
	enginePerHost int // engine calls at once per host

	wg sync.WaitGroup // checks started by Start*

	mu        sync.Mutex
	hosts     map[string]*hostState
	subs      []resultSub
	activity  []func(hostID string, checking bool)
	base      context.Context
	started   time.Time  // when Run started
	lastSched time.Time  // start of the last scheduled run
	jitter    float64    // of the next scheduled run
	next      *time.Time // next scheduled run; nil when checks are off
	lastAll   time.Time  // last Check now of every host
}

// rowKey is one result: a normalised image reference and an image ID.
type rowKey struct{ ref, imageID string }

// rowContainer is a container that runs a row's image.
type rowContainer struct {
	ID, Name, Stack, Service, State string
	Managed                         bool
}

type hostState struct {
	loaded    bool
	rows      map[rowKey]Check          // as stored (ignores not applied)
	groups    map[rowKey][]rowContainer // containers at the last look; nil = not looked yet
	ignores   map[[2]string]bool        // (image ref, digest)
	lastRun   *time.Time                // end of the last complete check
	lastStart time.Time                 // start of the last check (Check now limit)
	running   int                       // checks in progress
	queued    int                       // checks accepted (Check now), not yet ended
	refStart  map[string]time.Time      // last CheckImage per image reference
	full      bool                      // a full check is in progress
	again     bool                      // containers changed during it: it looks again at its end
}

// view applies the ignore list to a stored result.
func (st *hostState) view(c Check) Check {
	if c.Status.HasUpdate() && st.ignores[[2]string{c.ImageRef, c.RemoteDigest}] {
		c.Status = StatusIgnored
	}
	return c
}

// New returns a checker; Run starts it.
func New(c Config) *Checker {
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
	return &Checker{
		cfg: c, slots: make(chan struct{}, hostsAtOnce),
		callTimeout: defaultCallTimeout, maxContainers: maxContainersPerHost, maxHub: maxHubPerHost, maxHubNow: maxHubPerHostNow, enginePerHost: engineCallsPerHost,
		hosts: map[string]*hostState{}, jitter: newJitter(),
	}
}

// newJitter is ±5 % around the interval.
func newJitter() float64 { return 0.95 + rand.Float64()*0.1 }

func (c *Checker) now() time.Time { return c.cfg.Now() }

// state returns hostID's state. Caller holds c.mu.
func (c *Checker) state(hostID string) *hostState {
	st, ok := c.hosts[hostID]
	if !ok {
		st = &hostState{rows: map[rowKey]Check{}, ignores: map[[2]string]bool{}}
		c.hosts[hostID] = st
	}
	return st
}

// baseCtx is the context checks started by Start* run under.
func (c *Checker) baseCtx() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.base != nil {
		return c.base
	}
	return context.Background()
}

// Run checks every online host on the schedule until ctx ends: the first
// run two minutes after the start, then every UpdatesInterval (±5 %
// jitter). Settings are re-read at least once a minute, so a changed
// interval or switch applies after the current run.
func (c *Checker) Run(ctx context.Context) {
	c.mu.Lock()
	c.base = ctx
	c.started = c.now()
	c.mu.Unlock()
	defer c.wg.Wait()
	c.recount(ctx)
	for {
		wait := c.step(ctx)
		if ctx.Err() != nil {
			return
		}
		if wait <= 0 {
			continue
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// step runs a scheduled check when one is due and returns how long to
// wait before the next step.
func (c *Checker) step(ctx context.Context) time.Duration {
	s := c.cfg.Settings()
	now := c.now()
	c.mu.Lock()
	if !s.UpdatesCheckEnabled {
		c.next = nil
		c.mu.Unlock()
		return settingsPoll
	}
	due := c.started.Add(firstRunDelay)
	if !c.lastSched.IsZero() {
		due = c.lastSched.Add(time.Duration(float64(s.UpdatesInterval()) * c.jitter))
	}
	c.next = &due
	if now.Before(due) {
		c.mu.Unlock()
		return min(due.Sub(now), settingsPoll)
	}
	c.lastSched = now
	c.jitter = newJitter()
	c.mu.Unlock()
	c.runHosts(ctx, c.onlineHosts(ctx), true)
	return 0
}

// deadline is the longest one run may take.
func (c *Checker) deadline() time.Duration {
	if c.runDeadline > 0 {
		return c.runDeadline
	}
	return min(c.cfg.Settings().UpdatesInterval()/2, maxRunDeadline)
}

// onlineHosts returns the IDs of the online hosts.
func (c *Checker) onlineHosts(ctx context.Context) []string {
	var ids []string
	for _, h := range c.cfg.Hosts.List(ctx) {
		if h.Status == hosts.Online {
			ids = append(ids, h.ID)
		}
	}
	return ids
}

// runHosts checks the hosts, two at a time, under one deadline; Docker
// Hub answers are shared between them.
func (c *Checker) runHosts(ctx context.Context, ids []string, scheduled bool) {
	ctx, cancel := context.WithTimeout(ctx, c.deadline())
	defer cancel()
	rs := newRunState(scheduled)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			if !c.acquire(ctx) {
				return
			}
			defer c.release()
			if err := c.checkHost(ctx, id, "", rs); err != nil && !errors.Is(err, ErrHostOffline) && !errors.Is(err, errCheckRunning) {
				c.cfg.Logger.Warn("update check", "host", id, "err", err)
			}
		})
	}
	wg.Wait()
}

func (c *Checker) acquire(ctx context.Context) bool {
	select {
	case c.slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *Checker) release() { <-c.slots }

// CheckHost checks one host now and returns when it is done (ErrTooSoon
// within a minute of the host's last check, ErrHostOffline). It returns at
// once, without an error, when a full check of the host is running.
func (c *Checker) CheckHost(ctx context.Context, hostID string) error {
	if err := c.reserveHost(ctx, hostID); err != nil {
		return err
	}
	return c.runOne(ctx, hostID)
}

// StartCheckHost is CheckHost in the background: the limits are checked
// now, the check runs on.
func (c *Checker) StartCheckHost(ctx context.Context, hostID string) error {
	if err := c.reserveHost(ctx, hostID); err != nil {
		return err
	}
	base := c.baseCtx()
	c.queue(hostID)
	c.wg.Go(func() {
		defer c.unqueue(hostID)
		if err := c.runOne(base, hostID); err != nil && !errors.Is(err, ErrHostOffline) {
			c.cfg.Logger.Warn("update check", "host", hostID, "err", err)
		}
	})
	return nil
}

// runOne checks one host under a run deadline.
func (c *Checker) runOne(ctx context.Context, hostID string) error {
	ctx, cancel := context.WithTimeout(ctx, c.deadline())
	defer cancel()
	if !c.acquire(ctx) {
		return ctx.Err()
	}
	defer c.release()
	if err := c.checkHost(ctx, hostID, "", newRunState(false)); !errors.Is(err, errCheckRunning) {
		return err
	}
	return nil
}

// reserveHost applies the Check now limit of a host.
func (c *Checker) reserveHost(ctx context.Context, hostID string) error {
	h, _, err := c.cfg.Hosts.Get(ctx, hostID)
	if err != nil {
		return err
	}
	if h.Status != hosts.Online {
		return ErrHostOffline
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state(hostID)
	if wait := st.lastStart.Add(checkNowEvery).Sub(now); !st.lastStart.IsZero() && wait > 0 {
		return &TooSoonError{RetryAfter: wait}
	}
	st.lastStart = now
	return nil
}

// StartCheckAll starts a check of every online host in the background
// (ErrTooSoon within a minute of the last one).
func (c *Checker) StartCheckAll(ctx context.Context) error {
	if err := c.reserveAll(); err != nil {
		return err
	}
	base := c.baseCtx()
	ids := c.onlineHosts(base)
	c.queue(ids...)
	c.wg.Go(func() {
		defer c.unqueue(ids...)
		c.runHosts(base, ids, false)
	})
	return nil
}

// queue counts an accepted check of each host as running until unqueue,
// so a page that asks right after Check now sees it running (the check
// itself starts a moment later).
func (c *Checker) queue(hostIDs ...string) {
	c.track(hostIDs, func(st *hostState) { st.queued++ })
}

func (c *Checker) unqueue(hostIDs ...string) {
	c.track(hostIDs, func(st *hostState) {
		if st.queued > 0 {
			st.queued--
		}
	})
}

// busy is what HostSummary.Running reports for a host.
func (st *hostState) busy() bool { return st.running > 0 || st.queued > 0 }

// track applies change to each host's state and tells the OnActivity
// subscribers about every host whose busy state flipped.
func (c *Checker) track(hostIDs []string, change func(st *hostState)) {
	var flipped []string
	var now []bool
	c.mu.Lock()
	for _, id := range hostIDs {
		st := c.state(id)
		was := st.busy()
		change(st)
		if is := st.busy(); is != was {
			flipped = append(flipped, id)
			now = append(now, is)
		}
	}
	subs := slices.Clone(c.activity)
	c.mu.Unlock()
	for i, id := range flipped {
		for _, fn := range subs {
			fn(id, now[i])
		}
	}
}

// OnActivity registers fn, called when a host starts being checked
// (checking true: Check now accepted, or a check began) and when its last
// check ends. It runs on the checker's goroutines and must not block.
func (c *Checker) OnActivity(fn func(hostID string, checking bool)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.activity = append(c.activity, fn)
}

func (c *Checker) reserveAll() error {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if wait := c.lastAll.Add(checkNowEvery).Sub(now); !c.lastAll.IsZero() && wait > 0 {
		return &TooSoonError{RetryAfter: wait}
	}
	c.lastAll = now
	return nil
}
