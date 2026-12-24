package updates

import (
	"context"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// persist stores a host's results and reloads them (the store keeps the
// last good result beside an error). seen are all the (reference, image
// ID) pairs the run collected, finished or not: rows of other pairs are
// deleted even when the run stopped early, so an engine that lists new
// images every run while stalling the checks cannot grow the results
// (the store also caps them per host). Results newer than started, the
// start of the run, stay: another check wrote them meanwhile.
func (c *Checker) persist(hostID, onlyRef string, rows []Check, seen []rowKey, complete bool, started time.Time) error {
	if c.cfg.Store == nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		st := c.state(hostID)
		keep := make(map[rowKey]bool, len(seen))
		for _, k := range seen {
			keep[k] = true
		}
		for k, chk := range st.rows {
			if onlyRef == "" && chk.CheckedAt.After(started) {
				continue
			}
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
		err = c.cfg.Store.PutCheckRun(ctx, hostID, srows, pairs, started)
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
