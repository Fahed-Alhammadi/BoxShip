package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// Sweep and recovery bounds.
const (
	// orphanPinAge: a pin without a rollback record (a crash between pin
	// and record) is removed this long after the job that made it ended.
	orphanPinAge = 24 * time.Hour
	// sweepJobs is how many recent jobs per host are read for their pins.
	sweepJobs = 200
	// sweepHostTimeout bounds the sweep (or recovery) of one host.
	sweepHostTimeout = 2 * time.Minute
	// recoverWithin: interrupted jobs older than this are not recovered.
	recoverWithin = 30 * 24 * time.Hour
	// recoveryPrefix starts the steps recovery adds to an interrupted job
	// (and marks it as handled).
	recoveryPrefix = "Recovery: "
)

// Plan markers: an update (or rollback) writes planBegin before its first
// change and planDone once it has finished or undone its changes itself.
// Recovery only looks at a segment that began and never got done.
const (
	planBegin = "begin"
	planDone  = "done"
)

// beginPlan marks the start of one update's changes in j's plan; the
// returned func marks its end (call it when the update has finished or
// undone everything itself; a crash never calls it).
func (u *Updater) beginPlan(ctx context.Context, j *JobHandle) (func(), error) {
	if err := u.addPlan(ctx, j, planEntry{Kind: planBegin}); err != nil {
		return func() {}, err
	}
	return func() {
		dctx, cancel := detached(ctx, undoTimeout)
		defer cancel()
		if err := u.addPlan(dctx, j, planEntry{Kind: planDone}); err != nil {
			u.cfg.Logger.Warn("update plan: mark done", "job", j.ID(), "err", err)
		}
	}, nil
}

// lockHost takes a host's job lock for maintenance (sweep, forget,
// recovery) without a job, so no update can start on the host meanwhile.
// false when a job (or a global one) runs.
func (u *Updater) lockHost(hostID string) (release func(), ok bool) {
	js := u.cfg.Jobs
	if js == nil {
		return func() {}, true
	}
	js.mu.Lock()
	defer js.mu.Unlock()
	if js.global != "" || js.hosts[hostID] != "" {
		return nil, false
	}
	key := "maintenance-" + newJobID()
	js.hosts[hostID] = key
	return func() {
		js.mu.Lock()
		if js.hosts[hostID] == key {
			delete(js.hosts, hostID)
		}
		js.mu.Unlock()
	}, true
}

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
		release, ok := u.lockHost(h.ID)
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

// Recover handles the update jobs a stop of the server interrupted (they
// are "interrupted" since Jobs.Init): for the update that was in progress
// (its plan began and never got done), a container whose new version does
// not run is restored automatically (the new one removed, the old one
// renamed back and started) and the tags and pins go back to what the
// plan saw; otherwise the job's error gets the exact steps to finish by
// hand. Each job is handled once (a "Recovery:" step marks it). Hosts that
// are offline or busy are tried again later.
func (u *Updater) Recover(ctx context.Context) error {
	if u.cfg.Store == nil || u.cfg.Hosts == nil {
		return nil
	}
	recs, err := u.cfg.Store.JobsWithStatus(ctx, string(JobInterrupted))
	if err != nil {
		return err
	}
	now := u.cfg.Now()
	var errs []error
	for _, rec := range recs {
		switch JobKind(rec.Kind) {
		case JobContainer, JobRollbackContainer, JobStack, JobRollbackStack, JobHostAll:
		default:
			continue
		}
		if rec.HostID == "" || now.Sub(rec.StartedAt) > recoverWithin || recovered(rec) {
			continue
		}
		open := openSegment(planOf(rec))
		if len(open) == 0 {
			continue
		}
		release, ok := u.lockHost(rec.HostID)
		if !ok {
			continue
		}
		hctx, cancel := context.WithTimeout(ctx, sweepHostTimeout)
		_, api, err := u.host(hctx, rec.HostID)
		if err == nil {
			notes := u.recoverSegment(hctx, api, rec, open)
			err = u.saveRecovery(hctx, rec, notes)
		}
		cancel()
		release()
		if err != nil && !errors.Is(err, ErrHostOffline) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// recovered reports whether recovery already handled a job.
func recovered(rec store.JobRecord) bool {
	var d struct {
		Steps []Step `json:"steps"`
	}
	_ = json.Unmarshal(rec.Detail, &d)
	for _, s := range d.Steps {
		if strings.HasPrefix(s.Text, recoveryPrefix) {
			return true
		}
	}
	return false
}

// openSegment returns the entries of the last update that began and never
// got done (nil when every update ended on its own).
func openSegment(plan []planEntry) []planEntry {
	start := -1
	for i, e := range plan {
		switch e.Kind {
		case planBegin:
			start = i + 1
		case planDone:
			start = -1
		}
	}
	if start < 0 {
		return nil
	}
	return plan[start:]
}

// recoverSegment undoes (or explains) an interrupted update.
func (u *Updater) recoverSegment(ctx context.Context, api docker.API, rec store.JobRecord, plan []planEntry) []string {
	var ce *planEntry
	var tags, pins []planEntry
	for i := range plan {
		switch plan[i].Kind {
		case planContainer:
			ce = &plan[i]
		case planTag:
			tags = append(tags, plan[i])
		case planPin:
			pins = append(pins, plan[i])
		}
	}
	undoTags := func(notes []string) []string {
		for i := len(tags) - 1; i >= 0; i-- {
			if err := restoreTag(ctx, api, tags[i].Ref, tags[i].Before, tags[i].After); err != nil {
				notes = append(notes, fmt.Sprintf("%s could not be put back: %v", tags[i].Ref, err))
			} else {
				notes = append(notes, fmt.Sprintf("%s was put back", tags[i].Ref))
			}
		}
		for i := len(pins) - 1; i >= 0; i-- {
			_ = restoreTag(ctx, api, pins[i].Ref, pins[i].Before, pins[i].After)
		}
		return notes
	}
	if ce == nil {
		notes := undoTags([]string{"the update was interrupted before any container was replaced"})
		if JobKind(rec.Kind) == JobStack || JobKind(rec.Kind) == JobRollbackStack || len(tags) > 0 && rec.Kind == string(JobHostAll) {
			notes = append(notes, "the stack's containers may still run the new images: deploy the stack again to run the previous ones")
		}
		return notes
	}

	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return []string{"the containers could not be listed: " + err.Error()}
	}
	var old, cur *docker.ContainerSummary
	for i := range list {
		c := &list[i]
		switch {
		case c.ID == ce.OldID && strings.HasPrefix(c.Name, ce.Name+recreateMarkerName):
			old = c
		case c.Name == ce.Name:
			cur = c
		}
	}
	ref := ce.Name
	if len(tags) > 0 {
		ref = tags[len(tags)-1].Ref
	}
	switch {
	case old != nil && cur != nil && cur.State == "running" && cur.ImageID == ce.After:
		// The new container runs: the user decides.
		return []string{fmt.Sprintf("the update of %s was interrupted after the new container started; the previous container is kept stopped as %s. "+
			"To keep the new version: docker rm %s. To go back: docker rm -f %s && docker rename %s %s && docker start %s && docker tag %s %s",
			ce.Name, old.Name, old.Name, ce.Name, old.Name, ce.Name, ce.Name, ce.Before, ref)}
	case old != nil:
		var notes []string
		if cur != nil {
			if err := api.RemoveContainer(ctx, cur.ID, true, false); err != nil {
				return []string{fmt.Sprintf("the new container %s could not be removed (%v); the previous one is kept as %s. "+
					"To go back: docker rm -f %s && docker rename %s %s && docker start %s", ce.Name, err, old.Name, ce.Name, old.Name, ce.Name, ce.Name)}
			}
		}
		if err := api.RenameContainer(ctx, old.ID, ce.Name); err != nil {
			return []string{fmt.Sprintf("the previous container is kept as %s and could not be renamed back (%v): docker rename %s %s && docker start %s",
				old.Name, err, old.Name, ce.Name, ce.Name)}
		}
		if ce.WasRunning {
			if err := api.ContainerAction(ctx, old.ID, docker.Start); err != nil {
				notes = append(notes, fmt.Sprintf("the previous container %s is back but did not start: %v", ce.Name, err))
			}
		}
		notes = append(notes, fmt.Sprintf("the previous container %s was restored", ce.Name))
		return undoTags(notes)
	case cur != nil && cur.ID == ce.OldID:
		return undoTags([]string{fmt.Sprintf("%s had not been replaced yet", ce.Name)})
	case cur != nil && cur.ImageID == ce.After:
		return []string{fmt.Sprintf("the update of %s had finished; no rollback is kept for it", ce.Name)}
	}
	return []string{fmt.Sprintf("the state of %s is unclear: check it, and point %s back to %s if needed (docker tag %s %s)",
		ce.Name, ref, ce.Before, ce.Before, ref)}
}

// recreateMarkerName is the part docker.Recreate inserts into the old
// container's name while it works ("<name>-bs-old-<8hex>").
const recreateMarkerName = "-bs-old-"

// saveRecovery adds the recovery notes to the job (steps and error).
func (u *Updater) saveRecovery(ctx context.Context, rec store.JobRecord, notes []string) error {
	var d map[string]json.RawMessage
	if json.Unmarshal(rec.Detail, &d) != nil || d == nil {
		d = map[string]json.RawMessage{}
	}
	var steps []Step
	_ = json.Unmarshal(d["steps"], &steps)
	at := u.cfg.Now().UTC()
	for _, n := range notes {
		steps = append(steps, Step{At: at, Level: LevelWarn, Text: truncateText(recoveryPrefix + n)})
	}
	raw, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	d["steps"] = raw
	if rec.Detail, err = json.Marshal(d); err != nil {
		return err
	}
	msg := "the server stopped during the update; " + strings.Join(notes, "; ")
	if rec.Error != "" {
		msg = rec.Error + "; " + msg
	}
	rec.Error = truncateText(msg)
	return u.cfg.Store.SaveJob(ctx, rec)
}
