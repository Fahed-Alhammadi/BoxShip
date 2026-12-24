package updates

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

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
	full := onlyRef == ""
	if !c.begin(hostID, full) {
		return errCheckRunning
	}
	defer c.end(hostID)
	if full {
		defer c.lookAgain(hostID)
	}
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
	if err := c.persist(hostID, onlyRef, rows, keys, complete, started); err != nil {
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
	c.notify(hostID, rs.scheduled)
	if !complete && ctx.Err() != nil {
		return fmt.Errorf("check stopped before the end: %w", ctx.Err())
	}
	return nil
}

func (c *Checker) begin(hostID string, full bool) bool {
	ok := true
	c.track([]string{hostID}, func(st *hostState) {
		if full {
			if st.full {
				ok = false
				return
			}
			st.full = true
			st.lastStart = c.now()
		}
		st.running++
	})
	return ok
}

func (c *Checker) end(hostID string) {
	c.track([]string{hostID}, func(st *hostState) { st.running-- })
}

// refreshLater reports whether a full check of hostID is running, and makes
// it look at the containers again before it ends: it may have listed them
// before the change its caller just made.
func (c *Checker) refreshLater(hostID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state(hostID)
	if st.full {
		st.again = true
	}
	return st.full
}

// maxLookAgain bounds the second looks of one check.
const maxLookAgain = 5

// lookAgain ends a full check: while containers changed during it
// (refreshLater), the images it has not seen are checked now.
func (c *Checker) lookAgain(hostID string) {
	for try := 1; ; try++ {
		c.mu.Lock()
		st := c.state(hostID)
		if !st.again || try > maxLookAgain {
			st.again, st.full = false, false // together: a later change starts its own check
			c.mu.Unlock()
			return
		}
		st.again = false
		seen := make(map[rowKey]bool, len(st.groups))
		for k := range st.groups {
			if _, ok := st.rows[k]; ok {
				seen[k] = true
			}
		}
		c.mu.Unlock()
		// The check's own deadline may be over: this is a new, short one.
		ctx, cancel := context.WithTimeout(c.baseCtx(), min(c.deadline(), 5*time.Minute))
		if err := c.checkUnseen(ctx, hostID, seen); err != nil {
			c.cfg.Logger.Debug("check again after a change", "host", hostID, "err", err)
		}
		cancel()
	}
}

// checkUnseen checks the image references that containers of hostID use
// with an image that is not in seen.
func (c *Checker) checkUnseen(ctx context.Context, hostID string, seen map[rowKey]bool) error {
	h, api, err := c.cfg.Hosts.Get(ctx, hostID)
	if err != nil {
		return err
	}
	if h.Status != hosts.Online {
		return ErrHostOffline
	}
	groups, err := c.collect(ctx, h, api)
	if err != nil {
		return err
	}
	refs := map[string]bool{}
	for k := range groups {
		if !seen[k] {
			refs[k.ref] = true
		}
	}
	for _, ref := range sortedKeys(refs) {
		if err := c.checkHost(ctx, hostID, ref, newRunState(false)); err != nil {
			return err
		}
	}
	return nil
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
