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
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// ErrTooSoon refuses a Check now within a minute of the last check (429).
// The error returned is a *TooSoonError, which says when to try again.
var ErrTooSoon = errors.New("checked less than a minute ago")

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
	subs      []func(hostID string, checks []Check)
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
			if err := c.checkHost(ctx, id, "", rs); err != nil && !errors.Is(err, ErrHostOffline) {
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
// within a minute of the host's last check, ErrHostOffline).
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
	return c.checkHost(ctx, hostID, "", newRunState(false))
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

// CheckAll checks every online host now and returns when it is done
// (ErrTooSoon within a minute of the last CheckAll).
func (c *Checker) CheckAll(ctx context.Context) error {
	if err := c.reserveAll(); err != nil {
		return err
	}
	c.runHosts(ctx, c.onlineHosts(ctx), false)
	return nil
}

// StartCheckAll is CheckAll in the background.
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
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range hostIDs {
		c.state(id).queued++
	}
}

func (c *Checker) unqueue(hostIDs ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range hostIDs {
		if st := c.state(id); st.queued > 0 {
			st.queued--
		}
	}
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

// checkImageEvery limits CheckImage per host and image reference.
const checkImageEvery = 10 * time.Second

// CheckImage is Check now for one image reference of a host (the
// containers using it): ErrUnknownRef when no container of the host uses
// it, ErrTooSoon (a *TooSoonError) within checkImageEvery of the last
// check of that reference, ErrHostOffline. It returns when the check is
// done.
func (c *Checker) CheckImage(ctx context.Context, hostID, ref string) ([]Check, error) {
	key := NormalizeRef(ref)
	now := c.now()
	c.mu.Lock()
	st := c.state(hostID)
	if st.refStart == nil {
		st.refStart = map[string]time.Time{}
	}
	if last, ok := st.refStart[key]; ok {
		if wait := last.Add(checkImageEvery).Sub(now); wait > 0 {
			c.mu.Unlock()
			return nil, &TooSoonError{RetryAfter: wait}
		}
	}
	for k, t := range st.refStart {
		if now.Sub(t) >= checkImageEvery {
			delete(st.refStart, k)
		}
	}
	st.refStart[key] = now
	c.mu.Unlock()
	checks, err := c.CheckRef(ctx, hostID, key)
	if err != nil {
		return nil, err
	}
	if len(checks) == 0 {
		return nil, ErrUnknownRef
	}
	return checks, nil
}

// CheckRef checks one image reference on a host now (not limited by
// ErrTooSoon; the registry backoff applies) and returns its results, one
// per image ID that containers run with it. The update engine uses it for
// a fresh answer before an update and to refresh the row after one.
func (c *Checker) CheckRef(ctx context.Context, hostID, ref string) ([]Check, error) {
	key := NormalizeRef(ref)
	ctx, cancel := context.WithTimeout(ctx, min(c.deadline(), 5*time.Minute))
	defer cancel()
	if err := c.checkHost(ctx, hostID, key, newRunState(false)); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state(hostID)
	var out []Check
	for k, chk := range st.rows {
		if k.ref == key {
			out = append(out, st.view(chk))
		}
	}
	sortChecks(out)
	return out, nil
}

// checkHost checks hostID: every row, or only the rows of onlyRef.
func (c *Checker) checkHost(ctx context.Context, hostID, onlyRef string, rs *runState) error {
	h, api, err := c.cfg.Hosts.Get(ctx, hostID)
	if err != nil {
		return err
	}
	if h.Status != hosts.Online {
		return ErrHostOffline
	}
	if !c.begin(hostID, onlyRef == "") {
		return nil // a full check of this host is already running
	}
	defer c.end(hostID, onlyRef == "")
	c.ensureLoaded(ctx, hostID)
	started := c.now()

	groups, err := c.collect(ctx, h, api)
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	c.refreshIgnores(ctx, hostID)
	keys := make([]rowKey, 0, len(groups))
	for k := range groups {
		if onlyRef == "" || k.ref == onlyRef {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b rowKey) int { return cmp.Or(cmp.Compare(a.ref, b.ref), cmp.Compare(a.imageID, b.imageID)) })

	s := c.cfg.Settings()
	results := make([]Check, len(keys))
	done := make([]bool, len(keys))
	work := make(chan int)
	var wg sync.WaitGroup
	for range c.enginePerHost {
		wg.Go(func() {
			for i := range work {
				results[i] = c.checkGroup(ctx, hostID, api, keys[i], s, rs)
				done[i] = ctx.Err() == nil
			}
		})
	}
feed:
	for i := range keys {
		select {
		case work <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(work)
	wg.Wait()

	complete := ctx.Err() == nil
	var rows []Check
	for i := range keys {
		if done[i] {
			rows = append(rows, results[i])
		} else {
			complete = false
		}
	}
	if err := c.persist(hostID, onlyRef, rows, keys, complete); err != nil {
		c.cfg.Logger.Error("save update checks", "host", hostID, "err", err)
	}
	c.mu.Lock()
	st := c.state(hostID)
	if onlyRef == "" {
		st.groups = groups
	} else if st.groups != nil {
		for k := range st.groups {
			if k.ref == onlyRef {
				delete(st.groups, k)
			}
		}
		for _, k := range keys {
			st.groups[k] = groups[k]
		}
	}
	if complete && onlyRef == "" {
		end := c.now()
		st.lastRun = &end
	}
	c.mu.Unlock()

	errs := 0
	for _, r := range rows {
		if r.Status == StatusError {
			errs++
		}
	}
	c.cfg.Logger.Info("update check", "host", hostID, "images", len(rows), "errors", errs, "complete", complete,
		"took", c.now().Sub(started).Round(time.Millisecond))
	c.notify(hostID)
	if !complete && ctx.Err() != nil {
		return fmt.Errorf("check stopped before the end: %w", ctx.Err())
	}
	return nil
}

func (c *Checker) begin(hostID string, full bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state(hostID)
	if full {
		if st.full {
			return false
		}
		st.full = true
		st.lastStart = c.now()
	}
	st.running++
	return true
}

func (c *Checker) end(hostID string, full bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state(hostID)
	st.running--
	if full {
		st.full = false
	}
}

// timed runs fn with the per-call timeout.
func timed[T any](ctx context.Context, d time.Duration, fn func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return fn(ctx)
}

// collect lists the containers to check on a host and groups them by
// (normalised reference, image ID): running containers and every container
// of a BoxShip stack, at most maxContainers.
func (c *Checker) collect(ctx context.Context, h hosts.Host, api docker.API) (map[rowKey][]rowContainer, error) {
	list, err := timed(ctx, c.callTimeout, func(ctx context.Context) ([]docker.ContainerSummary, error) {
		return api.ListContainers(ctx, true)
	})
	if err != nil {
		return nil, err
	}
	managed := map[string]bool{}
	if c.cfg.Store != nil {
		rows, err := c.cfg.Store.ListStacks(ctx, h.ID)
		if err != nil {
			return nil, fmt.Errorf("stacks: %w", err)
		}
		for _, r := range rows {
			managed[r.Name] = true
		}
	}
	out := map[rowKey][]rowContainer{}
	n := 0
	for _, cs := range list {
		project := cs.ComposeProject
		if cs.State != "running" && (project == "" || !managed[project]) {
			continue
		}
		if n >= c.maxContainers {
			c.cfg.Logger.Warn("update check: too many containers, the rest are not checked", "host", h.ID, "limit", c.maxContainers)
			break
		}
		n++
		if !validate.FullImageID(cs.ImageID) || cs.ID == "" || len(cs.ID) > 64 {
			continue
		}
		ref := cs.Image
		if needsInspect(ref, cs.ImageID) {
			d, err := timed(ctx, c.callTimeout, func(ctx context.Context) (docker.ContainerDetails, error) {
				return api.InspectContainer(ctx, cs.ID)
			})
			if err != nil {
				continue
			}
			ref = d.ImageRef
		}
		key, _, _ := parseRef(ref, cs.ImageID)
		k := rowKey{key, cs.ImageID}
		out[k] = append(out[k], rowContainer{
			ID: cs.ID, Name: boundText(cs.Name, maxNameText), State: boundText(cs.State, 32),
			Stack: boundText(project, maxNameText), Service: boundText(cs.Labels[stacks.LabelService], maxNameText),
			Managed: project != "" && managed[project],
		})
	}
	return out, nil
}

// needsInspect reports whether a list entry's image is shown as an image
// ID (the engine does that when the tag no longer points to the
// container's image), so the reference has to come from the inspect.
func needsInspect(ref, imageID string) bool {
	_, _, kind := parseRef(ref, imageID)
	return ref == "" || kind == refID
}

// checkGroup checks one (reference, image ID) of a host.
func (c *Checker) checkGroup(ctx context.Context, hostID string, api docker.API, k rowKey, s settings.Server, rs *runState) Check {
	chk := Check{HostID: hostID, ImageRef: k.ref, ImageID: k.imageID, CheckedAt: c.now()}
	l := Local{Ref: k.ref, ImageID: k.imageID}
	if _, _, kind := parseRef(k.ref, k.imageID); kind == refTagged {
		meta, err := timed(ctx, c.callTimeout, func(ctx context.Context) (docker.ImageMeta, error) {
			return api.ImageMeta(ctx, k.imageID)
		})
		if err != nil {
			chk.Status, chk.Reason = StatusError, "the host did not describe the image: "+shortNetError(err)
			return chk
		}
		l.Meta = meta
		if p := Classify(l); p.Checkable {
			if tag, err := timed(ctx, c.callTimeout, func(ctx context.Context) (docker.ImageMeta, error) {
				return api.ImageMeta(ctx, p.Ref)
			}); err == nil {
				l.Tag = &tag
			}
		}
	}
	p := Classify(l)
	if !p.Checkable {
		chk.Status, chk.Reason = StatusNotCheckable, p.Reason
		return chk
	}
	if len(p.Local) > 0 {
		chk.LocalDigest = p.Local[0]
	}
	remote, src, err := c.remote(ctx, hostID, api, p, s, rs)
	chk.Source = src
	chk.CheckedAt = c.now()
	if err != nil {
		chk.Status, chk.Reason = StatusError, err.Error()
		return chk
	}
	chk.Status, chk.LocalDigest = Compare(p, remote)
	chk.RemoteDigest = remote
	return chk
}

// remote asks the registry of p for its tag's digest: Docker Hub from the
// server (shared across the run's hosts), anything else through the host's
// engine (shared only within that host).
func (c *Checker) remote(ctx context.Context, hostID string, api docker.API, p Plan, s settings.Server, rs *runState) (string, string, error) {
	if p.Registry == validate.DockerHubAddress && !s.UpdatesHubThroughEngine && c.cfg.Hub != nil {
		login, lerr := c.hubLogin(ctx, hostID, p)
		// The answer depends on who asks: share it only between hosts that
		// ask with the same login.
		who := "anonymous"
		switch {
		case login != nil:
			who = "user:" + login.Username
		case errors.Is(lerr, ErrSharedLoginNeeded):
			who = "anonymous, shared login needed"
		}
		limit := c.maxHub
		if !rs.scheduled {
			limit = min(limit, c.maxHubNow)
		}
		d, err := rs.hub(hostID, p.Path+":"+p.Tag+"\x00"+who, limit, func() (string, error) {
			return c.askHub(ctx, hostID, p, login, lerr, rs.scheduled)
		})
		return d, SourceHub, err
	}
	d, err := rs.once("engine\x00"+hostID+"\x00"+p.Ref, func() (string, error) { return c.askEngine(ctx, hostID, api, p) })
	return d, SourceEngine, err
}

// hubBackoffKey is the backoff key of the server's own Docker Hub requests
// (a rate limit after a scheduled run's request pauses Hub checks for every
// host); a rate limit after a Check now request backs off only that host
// (hubBackoffKey + "\x00" + host ID), so check-now traffic cannot pause the
// checks of other hosts.
const hubBackoffKey = "hub"

// hubLogin returns the saved Docker Hub login a check of p for hostID may
// use. The local host may use any saved login (it never leaves the
// server). Other hosts get shared logins only, except that the unshared
// login also answers for a repository the local host itself uses and has
// checked with Hub, so an agent host cannot use the admin's login to probe
// which private repositories exist. Without one, lerr is
// ErrSharedLoginNeeded and a refusal says so.
func (c *Checker) hubLogin(ctx context.Context, hostID string, p Plan) (*stacks.Auth, error) {
	if hostID == hosts.LocalID {
		return c.login(ctx, validate.DockerHubAddress, hosts.LocalID)
	}
	login, lerr := c.login(ctx, validate.DockerHubAddress, hostID)
	if errors.Is(lerr, ErrSharedLoginNeeded) && c.localUsesHubRepo(p.Repo) {
		return c.login(ctx, validate.DockerHubAddress, hosts.LocalID)
	}
	return login, lerr
}

// localUsesHubRepo reports whether a container on the local host runs an
// image of repo whose check by Docker Hub succeeded.
func (c *Checker) localUsesHubRepo(repo string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.hosts[hosts.LocalID]
	if !ok {
		return false
	}
	for k, chk := range st.rows {
		if chk.Source != SourceHub || !(chk.Status == StatusCurrent || chk.Status.HasUpdate()) {
			continue
		}
		if st.groups != nil && len(st.groups[k]) == 0 {
			continue
		}
		if _, named, kind := parseRef(k.ref, k.imageID); kind == refTagged {
			if reg, path := canonRepo(named); reg+"/"+path == repo {
				return true
			}
		}
	}
	return false
}

func (c *Checker) askHub(ctx context.Context, hostID string, p Plan, login *stacks.Auth, lerr error, scheduled bool) (string, error) {
	hostKey := hubBackoffKey + "\x00" + hostID
	now := c.now()
	for _, key := range []string{hubBackoffKey, hostKey} {
		if ok, at := c.backoff.Allow(key, now); !ok {
			return "", rateLimited("Docker Hub", at)
		}
	}
	d, err := timed(ctx, c.callTimeout, func(ctx context.Context) (string, error) {
		return c.cfg.Hub.Digest(ctx, p.Path, p.Tag, login)
	})
	key := hostKey
	if scheduled {
		key = hubBackoffKey
	}
	return c.result(key, "Docker Hub", d, err, lerr)
}

func (c *Checker) askEngine(ctx context.Context, hostID string, api docker.API, p Plan) (string, error) {
	key := "engine\x00" + hostID + "\x00" + p.Registry
	if ok, at := c.backoff.Allow(key, c.now()); !ok {
		return "", rateLimited(p.Registry, at)
	}
	login, lerr := c.login(ctx, p.Registry, hostID)
	auth, err := encodeRegistryAuth(p.Registry, login)
	if err != nil {
		return "", errors.New("the saved login cannot be used")
	}
	info, err := timed(ctx, c.callTimeout, func(ctx context.Context) (docker.DistributionInfo, error) {
		return api.DistributionInspect(ctx, p.Ref, docker.PullOptions{RegistryAuth: auth})
	})
	if err == nil && !validate.Digest(info.Digest) {
		err = errors.New("the host's answer has no valid digest")
	}
	return c.result(key, p.Registry, info.Digest, err, lerr)
}

// login returns the saved login for registry when checking hostID (nil:
// anonymous). lerr is ErrSharedLoginNeeded when an unshared login exists
// that may not be used there.
func (c *Checker) login(ctx context.Context, registry, hostID string) (*stacks.Auth, error) {
	if c.cfg.Logins == nil {
		return nil, nil
	}
	a, err := c.cfg.Logins(ctx, registry, hostID)
	if err != nil {
		if !errors.Is(err, ErrSharedLoginNeeded) {
			c.cfg.Logger.Warn("update check: registry login lookup failed, checking anonymously", "registry", registry, "err", err)
		}
		return nil, err
	}
	return a, nil
}

// checkError is an error whose text is shown to users as the reason.
type checkError struct{ msg string }

func (e *checkError) Error() string { return e.msg }

func rateLimited(registry string, at time.Time) error {
	return &checkError{fmt.Sprintf("rate limited by %s; next try at %s", registry, at.UTC().Format(time.RFC3339))}
}

// result turns a registry answer into a digest or a reason, and keeps the
// backoff of key.
func (c *Checker) result(key, registry, digest string, err, lerr error) (string, error) {
	if err == nil {
		c.backoff.OK(key)
		return digest, nil
	}
	switch {
	case errors.Is(err, docker.ErrRateLimited):
		var re *RegistryError
		var ra time.Duration
		if errors.As(err, &re) {
			ra = re.RetryAfter
		}
		now := c.now()
		c.backoff.Fail(key, now, ra)
		_, at := c.backoff.Allow(key, now)
		return "", rateLimited(registry, at)
	case errors.Is(err, docker.ErrUnauthorized):
		if errors.Is(lerr, ErrSharedLoginNeeded) {
			return "", &checkError{"sign-in needed: the saved login for " + registry +
				" is not shared, and only shared logins are used on agent hosts (Settings → Registries)"}
		}
		return "", &checkError{"sign-in needed: add the registry in Settings → Registries"}
	case errors.Is(err, docker.ErrNotFound):
		return "", &checkError{"the tag does not exist in the registry"}
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		return "", &checkError{"the check timed out"}
	}
	var re *RegistryError
	if errors.As(err, &re) {
		return "", &checkError{boundText(re.Msg, 300)}
	}
	return "", &checkError{"check failed: " + boundText(err.Error(), 300)}
}

// persist stores a host's results and reloads them (the store keeps the
// last good result beside an error). seen are all the (reference, image
// ID) pairs the run collected, finished or not: rows of other pairs are
// deleted even when the run stopped early, so an engine that lists new
// images every run while stalling the checks cannot grow the results
// (the store also caps them per host).
func (c *Checker) persist(hostID, onlyRef string, rows []Check, seen []rowKey, complete bool) error {
	if c.cfg.Store == nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		st := c.state(hostID)
		keep := make(map[rowKey]bool, len(seen))
		for _, k := range seen {
			keep[k] = true
		}
		for k := range st.rows {
			if (onlyRef == "" || k.ref == onlyRef) && !keep[k] {
				delete(st.rows, k)
			}
		}
		for _, r := range rows {
			st.rows[rowKey{r.ImageRef, r.ImageID}] = r
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkSaveTimeout)
	defer cancel()
	srows := make([]store.UpdateCheckRow, 0, len(rows))
	for _, r := range rows {
		srows = append(srows, toRow(r))
	}
	var err error
	switch {
	case onlyRef == "":
		pairs := make([][2]string, 0, len(seen))
		for _, k := range seen {
			pairs = append(pairs, [2]string{k.ref, k.imageID})
		}
		err = c.cfg.Store.PutCheckRun(ctx, hostID, srows, pairs)
	case complete:
		err = c.cfg.Store.PutRefChecks(ctx, hostID, onlyRef, srows)
	default:
		err = c.cfg.Store.PutChecks(ctx, hostID, srows, false)
	}
	if err != nil {
		return err
	}
	return c.reload(ctx, hostID)
}

// reload reads a host's results from the store.
func (c *Checker) reload(ctx context.Context, hostID string) error {
	stored, err := c.cfg.Store.Checks(ctx, hostID)
	if err != nil {
		return err
	}
	rows := make(map[rowKey]Check, len(stored))
	for _, r := range stored {
		chk := fromRow(r)
		rows[rowKey{chk.ImageRef, chk.ImageID}] = chk
	}
	c.mu.Lock()
	c.state(hostID).rows = rows
	c.mu.Unlock()
	return nil
}

// ensureLoaded reads a host's stored results and ignores once.
func (c *Checker) ensureLoaded(ctx context.Context, hostID string) {
	c.mu.Lock()
	loaded := c.state(hostID).loaded
	c.mu.Unlock()
	if loaded || c.cfg.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), checkSaveTimeout)
	defer cancel()
	if err := c.reload(ctx, hostID); err != nil {
		c.cfg.Logger.Error("load update checks", "host", hostID, "err", err)
		return
	}
	ig, err := c.cfg.Store.Ignored(ctx, hostID)
	if err != nil {
		c.cfg.Logger.Error("load ignored updates", "host", hostID, "err", err)
		return
	}
	c.mu.Lock()
	st := c.state(hostID)
	st.ignores = ig
	st.loaded = true
	c.mu.Unlock()
}

// refreshIgnores re-reads a host's ignored digests from the store, so an
// ignore written there directly (the update engine does after a manual
// rollback) applies at once.
func (c *Checker) refreshIgnores(ctx context.Context, hostID string) {
	if c.cfg.Store == nil {
		return
	}
	ig, err := c.cfg.Store.Ignored(ctx, hostID)
	if err != nil {
		c.cfg.Logger.Error("load ignored updates", "host", hostID, "err", err)
		return
	}
	c.mu.Lock()
	c.state(hostID).ignores = ig
	c.mu.Unlock()
}

// recount looks at the containers of every online host (no registry
// request), so the counts are right before the first check after a start.
func (c *Checker) recount(ctx context.Context) {
	var wg sync.WaitGroup
	for _, id := range c.onlineHosts(ctx) {
		wg.Go(func() {
			if !c.acquire(ctx) {
				return
			}
			defer c.release()
			c.ensureLoaded(ctx, id)
			h, api, err := c.cfg.Hosts.Get(ctx, id)
			if err != nil || h.Status != hosts.Online {
				return
			}
			groups, err := c.collect(ctx, h, api)
			if err != nil {
				return
			}
			c.mu.Lock()
			c.state(id).groups = groups
			c.mu.Unlock()
		})
	}
	wg.Wait()
}

func toRow(c Check) store.UpdateCheckRow {
	return store.UpdateCheckRow{
		ImageRef: c.ImageRef, ImageID: c.ImageID, Status: string(c.Status), Reason: c.Reason,
		LocalDigest: c.LocalDigest, RemoteDigest: c.RemoteDigest, Source: c.Source, CheckedAt: c.CheckedAt, LastOKAt: c.LastOKAt,
	}
}

func fromRow(r store.UpdateCheckRow) Check {
	return Check{
		HostID: r.HostID, ImageRef: r.ImageRef, ImageID: r.ImageID, Status: Status(r.Status), Reason: r.Reason,
		LocalDigest: r.LocalDigest, RemoteDigest: r.RemoteDigest, Source: r.Source, CheckedAt: r.CheckedAt, LastOKAt: r.LastOKAt,
	}
}

func sortChecks(cs []Check) {
	slices.SortFunc(cs, func(a, b Check) int {
		return cmp.Or(cmp.Compare(a.ImageRef, b.ImageRef), cmp.Compare(a.ImageID, b.ImageID))
	})
}

// Result returns the latest result for (host, ref, image ID), ignores
// applied. Results are keyed by the normalised tagged reference
// (validate.UpdateRef(ref).String(), "docker.io/library/nginx:1.27") and
// the full image ID; ref may be given in any form ("nginx:1.27").
func (c *Checker) Result(hostID, ref, imageID string) (Check, bool) {
	ctx := context.Background()
	c.ensureLoaded(ctx, hostID)
	c.refreshIgnores(ctx, hostID)
	key, _, _ := parseRef(ref, imageID)
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state(hostID)
	chk, ok := st.rows[rowKey{key, imageID}]
	if !ok {
		return Check{}, false
	}
	return st.view(chk), true
}

// Checks returns a host's results (ignores applied), by reference.
func (c *Checker) Checks(hostID string) []Check {
	c.ensureLoaded(context.Background(), hostID)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checksLocked(hostID)
}

func (c *Checker) checksLocked(hostID string) []Check {
	st := c.state(hostID)
	out := make([]Check, 0, len(st.rows))
	for _, chk := range st.rows {
		out = append(out, st.view(chk))
	}
	sortChecks(out)
	return out
}

// Summary returns the update counts of the given hosts, in that order.
// Counts are containers, not images.
func (c *Checker) Summary(hostIDs []string) []HostSummary {
	for _, id := range hostIDs {
		c.ensureLoaded(context.Background(), id)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]HostSummary, 0, len(hostIDs))
	for _, id := range hostIDs {
		out = append(out, c.summaryLocked(id))
	}
	return out
}

func (c *Checker) summaryLocked(hostID string) HostSummary {
	st := c.state(hostID)
	hs := HostSummary{HostID: hostID, Running: st.running > 0 || st.queued > 0}
	if st.lastRun != nil {
		t := *st.lastRun
		hs.LastRun = &t
	}
	if c.next != nil {
		t := *c.next
		hs.NextRun = &t
	}
	stacksWith := map[string]bool{}
	for k, chk := range st.rows {
		n := 1
		var ms []rowContainer
		if st.groups != nil {
			ms = st.groups[k]
			n = len(ms)
		}
		switch chk = st.view(chk); {
		case chk.Status.HasUpdate():
			hs.Available += n
			for _, m := range ms {
				if m.Stack != "" {
					stacksWith[m.Stack] = true
				}
			}
		case chk.Status == StatusNotCheckable:
			hs.NotCheckable += n
		case chk.Status == StatusError:
			hs.Errors += n
		}
	}
	hs.Stacks = len(stacksWith)
	return hs
}

// HostUpdates returns a host's results joined with its containers now
// (GET /api/hosts/{h}/updates without rollbacks, which the server adds).
// For a host that is not online, the containers seen at the last check
// are used. Protected marks BoxShip's own containers.
func (c *Checker) HostUpdates(ctx context.Context, h hosts.Host, api docker.API) (HostUpdates, error) {
	c.ensureLoaded(ctx, h.ID)
	c.refreshIgnores(ctx, h.ID)
	var live map[rowKey][]rowContainer
	if h.Status == hosts.Online && api != nil {
		g, err := c.collect(ctx, h, api)
		if err != nil {
			c.cfg.Logger.Warn("update status: list containers", "host", h.ID, "err", err)
		} else {
			live = g
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state(h.ID)
	if live != nil {
		st.groups = live
	}
	groups := st.groups
	targets := []Target{}
	for k, chk := range st.rows {
		ms := groups[k]
		if groups != nil && len(ms) == 0 {
			continue // no container runs it any more
		}
		t := Target{Check: st.view(chk), Containers: make([]ContainerRef, 0, len(ms))}
		for _, m := range ms {
			t.Containers = append(t.Containers, ContainerRef{
				ID: m.ID, Name: m.Name, Stack: m.Stack, Service: m.Service, Managed: m.Managed,
				Protected: h.IsProtected(m.ID), State: m.State,
			})
		}
		slices.SortFunc(t.Containers, func(a, b ContainerRef) int { return cmp.Compare(a.Name, b.Name) })
		targets = append(targets, t)
	}
	slices.SortFunc(targets, func(a, b Target) int {
		return cmp.Or(cmp.Compare(a.ImageRef, b.ImageRef), cmp.Compare(a.ImageID, b.ImageID))
	})
	return HostUpdates{Summary: c.summaryLocked(h.ID), Targets: targets}, nil
}

// Ignore hides "update available" for digest of ref on a host until
// Unignore (ErrUnknownRef when no result of the host has that reference).
func (c *Checker) Ignore(ctx context.Context, hostID, ref, digest string, by int64) error {
	key, err := c.knownRef(ctx, hostID, ref)
	if err != nil {
		return err
	}
	if c.cfg.Store != nil {
		if err := c.cfg.Store.Ignore(ctx, hostID, key, digest, by); err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.state(hostID).ignores[[2]string{key, digest}] = true
	c.mu.Unlock()
	return nil
}

// Unignore shows "update available" for digest of ref again
// (store.ErrNotFound when it was not ignored).
func (c *Checker) Unignore(ctx context.Context, hostID, ref, digest string) error {
	key, err := c.knownRef(ctx, hostID, ref)
	if err != nil {
		return err
	}
	if c.cfg.Store != nil {
		if err := c.cfg.Store.Unignore(ctx, hostID, key, digest); err != nil {
			return err
		}
	}
	c.mu.Lock()
	delete(c.state(hostID).ignores, [2]string{key, digest})
	c.mu.Unlock()
	return nil
}

// knownRef normalises ref and checks the host has a result for it.
func (c *Checker) knownRef(ctx context.Context, hostID, ref string) (string, error) {
	c.ensureLoaded(ctx, hostID)
	key := NormalizeRef(ref)
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.state(hostID).rows {
		if k.ref == key {
			return key, nil
		}
	}
	return "", ErrUnknownRef
}

// OnResult registers fn, called with a host's results after each check of
// that host (self-update watches BoxShip's own image through it). fn
// runs on the checker's goroutine and must not block for long.
func (c *Checker) OnResult(fn func(hostID string, checks []Check)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subs = append(c.subs, fn)
}

func (c *Checker) notify(hostID string) {
	c.mu.Lock()
	subs := slices.Clone(c.subs)
	checks := c.checksLocked(hostID)
	c.mu.Unlock()
	for _, fn := range subs {
		fn(hostID, slices.Clone(checks))
	}
}

// runState is shared by the hosts of one run: registry answers by key, so
// each distinct question is asked once.
type runState struct {
	mu    sync.Mutex
	calls map[string]*registryAnswer
	hubN  map[string]int // Docker Hub questions per host
	// scheduled: a run of the schedule (not Check now).
	scheduled bool
}

type registryAnswer struct {
	done   chan struct{}
	digest string
	err    error
}

func newRunState(scheduled bool) *runState {
	return &runState{calls: map[string]*registryAnswer{}, hubN: map[string]int{}, scheduled: scheduled}
}

// once runs fn once per key in the run; later callers get its answer.
func (rs *runState) once(key string, fn func() (string, error)) (string, error) {
	rs.mu.Lock()
	if p, ok := rs.calls[key]; ok {
		rs.mu.Unlock()
		<-p.done
		return p.digest, p.err
	}
	p := &registryAnswer{done: make(chan struct{})}
	rs.calls[key] = p
	rs.mu.Unlock()
	p.digest, p.err = fn()
	close(p.done)
	return p.digest, p.err
}

// hub is once for a Docker Hub question asked for hostID: a host may add
// at most limit new questions per run (an agent listing thousands of Hub
// images cannot make the server spend its Hub allowance).
func (rs *runState) hub(hostID, key string, limit int, fn func() (string, error)) (string, error) {
	key = "hub\x00" + key
	rs.mu.Lock()
	if _, ok := rs.calls[key]; !ok {
		if rs.hubN[hostID] >= limit {
			rs.mu.Unlock()
			return "", &checkError{fmt.Sprintf("not checked: more than %d Docker Hub images on this host in one check", limit)}
		}
		rs.hubN[hostID]++
	}
	rs.mu.Unlock()
	return rs.once(key, fn)
}
