package updates

import (
	"cmp"
	"context"
	"slices"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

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
	hs := HostSummary{HostID: hostID, Running: st.busy()}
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

// resultSub is one OnResult or OnScheduledResult subscriber.
type resultSub struct {
	fn            func(hostID string, checks []Check)
	scheduledOnly bool
}

// OnResult registers fn, called with a host's results after each check of
// that host (self-update watches BoxShip's own image through it). fn
// runs on the checker's goroutine and must not block for long.
func (c *Checker) OnResult(fn func(hostID string, checks []Check)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subs = append(c.subs, resultSub{fn: fn})
}

// OnScheduledResult is OnResult for the checks of the schedule only: a
// Check now (of a host, of every host or of one image) never calls fn.
// Automatic updates start from it, so a click on Check now only checks.
func (c *Checker) OnScheduledResult(fn func(hostID string, checks []Check)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subs = append(c.subs, resultSub{fn: fn, scheduledOnly: true})
}

func (c *Checker) notify(hostID string, scheduled bool) {
	c.mu.Lock()
	subs := slices.Clone(c.subs)
	checks := c.checksLocked(hostID)
	c.mu.Unlock()
	for _, s := range subs {
		if s.scheduledOnly && !scheduled {
			continue
		}
		s.fn(hostID, slices.Clone(checks))
	}
}
