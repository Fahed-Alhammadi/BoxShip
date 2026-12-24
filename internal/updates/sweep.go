package updates

import (
	"context"
	"errors"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// Sweep bounds.
const (
	// orphanPinAge: a pin without a rollback record (a crash between pin
	// and record) is removed this long after the job that made it ended.
	orphanPinAge = 24 * time.Hour
	// sweepJobs is how many recent jobs per host are read for their pins.
	sweepJobs = 200
	// sweepHostTimeout bounds the sweep of one host.
	sweepHostTimeout = 2 * time.Minute
)

// Sweep removes the kept rollback images whose time is up: records older
// than updatesKeepRollbackDays lose their pin (untagged without force, and
// only while the pin still names the record's image) and are deleted;
// pins this server's jobs planned but never recorded (a crash in between)
// are untagged a day after their job ended. Other boxship-rollback
// tags are never touched. Each host is swept under its job lock; hosts
// that are offline or busy are left for the next sweep.
func (u *Updater) Sweep(ctx context.Context) error {
	if u.cfg.Store == nil || u.cfg.Hosts == nil {
		return nil
	}
	now := u.cfg.Now()
	keep := u.settings().UpdatesKeepRollback()
	expired, err := u.cfg.Store.ExpiredRollbacks(ctx, now.Add(-keep).Unix())
	if err != nil {
		return err
	}
	byHost := map[string][]store.RollbackRow{}
	for _, r := range expired {
		byHost[r.HostID] = append(byHost[r.HostID], r)
	}
	var errs []error
	for _, h := range u.cfg.Hosts.List(ctx) {
		if h.Status != hosts.Online {
			continue
		}
		release, ok := u.lockHost(h.ID, maintenanceLock)
		if !ok {
			continue
		}
		hctx, cancel := context.WithTimeout(ctx, sweepHostTimeout)
		if err := u.sweepExpired(hctx, h.ID, byHost[h.ID]); err != nil {
			errs = append(errs, err)
		}
		if err := u.sweepOrphans(hctx, h.ID, now); err != nil && ctx.Err() == nil {
			u.cfg.Logger.Debug("rollback sweep: orphan pins", "host", h.ID, "err", err)
		}
		cancel()
		release()
	}
	return errors.Join(errs...)
}

// sweepExpired removes the expired records of one host.
func (u *Updater) sweepExpired(ctx context.Context, hostID string, recs []store.RollbackRow) error {
	if len(recs) == 0 {
		return nil
	}
	_, api, err := u.host(ctx, hostID)
	if err != nil {
		return nil // offline: next sweep
	}
	var errs []error
	for _, r := range recs {
		err := untagRecorded(ctx, api, r)
		switch {
		case errors.Is(err, errPinMoved):
			u.cfg.Logger.Info("rollback sweep: the tag names another image now; record dropped", "host", hostID, "tag", r.RollbackTag)
		case err != nil:
			u.cfg.Logger.Warn("rollback sweep: the previous image is still in use", "host", hostID, "tag", r.RollbackTag, "err", err)
			continue
		default:
			// The pin is gone; the image itself goes too unless something
			// still names or uses it (its digest alone would keep it).
			if err := removeUnnamed(ctx, api, r.OldImageID); err != nil {
				u.cfg.Logger.Info("rollback sweep: the previous image stays", "host", hostID, "image", shortID(r.OldImageID), "err", err)
			}
		}
		if err := u.cfg.Store.DeleteRollback(ctx, r.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, err)
			continue
		}
		u.cfg.Logger.Info("rollback image expired", "host", hostID, "tag", r.RollbackTag)
	}
	return errors.Join(errs...)
}

// sweepOrphans untags pins without a record that this server's finished
// jobs planned more than a day ago, while they still name the pinned
// image.
func (u *Updater) sweepOrphans(ctx context.Context, hostID string, now time.Time) error {
	recs, err := u.cfg.Store.HostJobs(ctx, hostID, sweepJobs)
	if err != nil {
		return err
	}
	recorded, err := u.cfg.Store.RollbackTags(ctx, hostID)
	if err != nil {
		return err
	}
	type orphan struct {
		image string
		ended time.Time
	}
	seen := map[string]bool{}
	var candidates []struct {
		tag string
		orphan
	}
	for _, rec := range recs { // newest first: the newest plan of a tag decides
		for _, e := range planOf(rec) {
			if e.Kind != planPin || seen[e.Ref] {
				continue
			}
			seen[e.Ref] = true
			if rec.EndedAt == nil || recorded[e.Ref] || now.Sub(*rec.EndedAt) < orphanPinAge {
				continue
			}
			candidates = append(candidates, struct {
				tag string
				orphan
			}{e.Ref, orphan{e.After, *rec.EndedAt}})
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	_, api, err := u.host(ctx, hostID)
	if err != nil {
		return err
	}
	for _, c := range candidates {
		cur, err := tagTarget(ctx, api, c.tag)
		if err != nil || cur == "" || cur != c.image {
			continue // gone, or named another image by now
		}
		if err := untag(ctx, api, c.tag); err != nil {
			u.cfg.Logger.Warn("rollback sweep: orphan pin kept", "host", hostID, "tag", c.tag, "err", err)
			continue
		}
		u.cfg.Logger.Info("rollback sweep: removed an unrecorded pin", "host", hostID, "tag", c.tag)
	}
	return nil
}
