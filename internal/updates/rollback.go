package updates

import (
	"context"
	"errors"
	"fmt"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// ContainerRollback returns the kept rollback of a container (by ID or
// name) after the same checks as an update: ErrNoRollback when none is
// kept, ErrImageGone when its image was removed, ErrChangedSinceUpdate when
// the container no longer runs what the update installed.
func (u *Updater) ContainerRollback(ctx context.Context, hostID, container string) (ContainerTarget, store.RollbackRow, error) {
	h, api, err := u.host(ctx, hostID)
	if err != nil {
		return ContainerTarget{}, store.RollbackRow{}, err
	}
	t, d, err := u.checkContainer(ctx, h, api, container)
	if err != nil && !errors.Is(err, ErrNotCheckable) {
		return t, store.RollbackRow{}, err
	}
	rec, err := u.rollbackRecord(ctx, api, hostID, store.RollbackContainer, t.Name)
	if err != nil {
		return t, rec, err
	}
	return t, rec, unchangedSinceUpdate(d.ImageRef, d.Summary.ImageID, rec)
}

// unchangedSinceUpdate checks a container still runs what rec's update
// installed, from the same reference.
func unchangedSinceUpdate(ref, imageID string, rec store.RollbackRow) error {
	named, err := updateRef(ref, imageID)
	if err != nil || named.String() != rec.ImageRef || imageID != rec.NewImageID {
		return ErrChangedSinceUpdate
	}
	return nil
}

// rollbackRecord returns the record of a container (or ErrNoRollback,
// ErrImageGone).
func (u *Updater) rollbackRecord(ctx context.Context, api docker.API, hostID, kind, target string) (store.RollbackRow, error) {
	if u.cfg.Store == nil {
		return store.RollbackRow{}, ErrNoRollback
	}
	rec, err := u.cfg.Store.RollbackFor(ctx, hostID, kind, target, "")
	if errors.Is(err, store.ErrNotFound) {
		return rec, ErrNoRollback
	}
	if err != nil {
		return rec, err
	}
	if _, err := api.ImageMeta(ctx, rec.OldImageID); errors.Is(err, docker.ErrNotFound) {
		return rec, ErrImageGone
	} else if err != nil {
		return rec, err
	}
	return rec, nil
}

// RollbackContainer restores the kept previous image of a container.
func (u *Updater) RollbackContainer(ctx context.Context, j *JobHandle, hostID, container string) error {
	ctx, cancel := context.WithTimeout(ctx, u.jobTimeout())
	defer cancel()
	status, err := u.rollbackContainer(ctx, j, hostID, container)
	if err == nil {
		u.refreshChecks(hostID)
	}
	return u.finish(j, status, err)
}

func (u *Updater) rollbackContainer(ctx context.Context, j *JobHandle, hostID, container string) (JobStatus, error) {
	h, api, err := u.host(ctx, hostID)
	if err != nil {
		return JobFailed, err
	}
	t, d, err := u.checkContainer(ctx, h, api, container)
	if err != nil && !errors.Is(err, ErrNotCheckable) {
		return JobFailed, err
	}
	rec, err := u.rollbackRecord(ctx, api, h.ID, store.RollbackContainer, t.Name)
	if err != nil {
		return JobFailed, err
	}
	if err := unchangedSinceUpdate(d.ImageRef, d.Summary.ImageID, rec); err != nil {
		return JobFailed, err
	}
	j.Log(LevelInfo, "Rolling %s back to %s (%s)", t.Name, shortDigest(rec.OldImageID), rec.ImageRef)
	done, err := u.beginPlan(ctx, j)
	if err != nil {
		return JobFailed, err
	}
	defer done()
	before, err := tagTarget(ctx, api, rec.ImageRef)
	if err != nil {
		return JobFailed, err
	}
	te := planEntry{Kind: planTag, Ref: rec.ImageRef, Before: before, After: rec.OldImageID}
	ce := planEntry{Kind: planContainer, Name: t.Name, OldID: t.ID, Before: rec.NewImageID, After: rec.OldImageID, WasRunning: isRunning(d)}
	if err := u.addPlan(ctx, j, te); err != nil {
		return JobFailed, err
	}
	if err := u.addPlan(ctx, j, ce); err != nil {
		return JobFailed, err
	}
	if err := moveTag(ctx, api, rec.OldImageID, rec.ImageRef); err != nil {
		return u.undoTag(ctx, j, api, te, JobFailed, err)
	}
	t.Ref = rec.ImageRef
	if _, status, err := u.recreate(ctx, j, api, t, d, rec.OldImageID, false, 1, 2); err != nil {
		return u.undoTag(ctx, j, api, te, status, err)
	}
	rctx, cancel := detached(ctx, undoTimeout)
	defer cancel()
	if err := u.cfg.Store.DeleteRollback(rctx, rec.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		j.Log(LevelWarn, "Could not delete the rollback record: %v", err)
	}
	if err := untagRecorded(rctx, api, rec); err != nil {
		j.Log(LevelWarn, "Could not remove %s: %v", rec.RollbackTag, err)
	}
	u.ignore(rctx, j, h.ID, rec.ImageRef, rec.NewDigest, jobUser(j))
	j.Log(LevelInfo, "%s runs the previous image again", t.Name)
	return JobDone, nil
}

// StackRollbacks returns the rollback records of a stack's last update
// (ErrNoRollback when none is kept, ErrImageGone when one image was
// removed, ErrChangedSinceUpdate when a service no longer runs what the
// update installed).
func (u *Updater) StackRollbacks(ctx context.Context, hostID, stack string) ([]store.RollbackRow, error) {
	_, api, err := u.host(ctx, hostID)
	if err != nil {
		return nil, err
	}
	recs, err := u.stackRecords(ctx, api, hostID, stack)
	if err != nil {
		return nil, err
	}
	services, _, err := stackServices(ctx, api, stack)
	if err != nil {
		return nil, err
	}
	return recs, stackUnchanged(services, recs)
}

// stackUnchanged checks every recorded service still runs what the update
// installed.
func stackUnchanged(services map[string]*stackService, recs []store.RollbackRow) error {
	for _, r := range recs {
		svc := services[r.Service]
		if svc == nil {
			return fmt.Errorf("%w (service %s has no container)", ErrChangedSinceUpdate, r.Service)
		}
		if err := unchangedSinceUpdate(svc.ref, svc.imageID, r); err != nil {
			return fmt.Errorf("%w (service %s)", err, r.Service)
		}
	}
	return nil
}

func (u *Updater) stackRecords(ctx context.Context, api docker.API, hostID, stack string) ([]store.RollbackRow, error) {
	if u.cfg.Store == nil {
		return nil, ErrNoRollback
	}
	all, err := u.cfg.Store.Rollbacks(ctx, hostID)
	if err != nil {
		return nil, err
	}
	var out []store.RollbackRow
	for _, r := range all {
		if r.Kind == store.RollbackStack && r.Target == stack {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, ErrNoRollback
	}
	for _, r := range out {
		if _, err := api.ImageMeta(ctx, r.OldImageID); errors.Is(err, docker.ErrNotFound) {
			return nil, fmt.Errorf("%w (service %s)", ErrImageGone, r.Service)
		} else if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// RollbackStack restores the kept previous images of a stack's last update.
func (u *Updater) RollbackStack(ctx context.Context, j *JobHandle, hostID, stack string, redeploy RedeployFunc) error {
	ctx, cancel := context.WithTimeout(ctx, u.jobTimeout()+u.settings().StackDeployTimeout())
	defer cancel()
	status, err := u.rollbackStack(ctx, j, hostID, stack, redeploy)
	if err == nil {
		u.refreshChecks(hostID)
	}
	return u.finish(j, status, err)
}

func (u *Updater) rollbackStack(ctx context.Context, j *JobHandle, hostID, stack string, redeploy RedeployFunc) (JobStatus, error) {
	_, api, err := u.host(ctx, hostID)
	if err != nil {
		return JobFailed, err
	}
	recs, err := u.stackRecords(ctx, api, hostID, stack)
	if err != nil {
		return JobFailed, err
	}
	services, _, err := stackServices(ctx, api, stack)
	if err != nil {
		return JobFailed, err
	}
	if err := stackUnchanged(services, recs); err != nil {
		return JobFailed, err
	}
	done, err := u.beginPlan(ctx, j)
	if err != nil {
		return JobFailed, err
	}
	defer done()
	var moves []tagMove
	seen := map[string]bool{}
	want := map[string]string{}
	running := map[string]bool{}
	for _, r := range recs {
		want[r.Service] = r.OldImageID
		running[r.Service] = services[r.Service].running
		if seen[r.ImageRef] {
			continue
		}
		seen[r.ImageRef] = true
		before, err := tagTarget(ctx, api, r.ImageRef)
		if err == nil {
			err = u.addPlan(ctx, j, planEntry{Kind: planTag, Ref: r.ImageRef, Before: before, After: r.OldImageID})
		}
		if err != nil {
			return JobFailed, err
		}
		moves = append(moves, tagMove{ref: r.ImageRef, before: before, run: r.NewImageID, to: r.OldImageID})
	}
	j.Log(LevelInfo, "Rolling stack %s back (%d services)", stack, len(want))
	if status, err := u.applyMoves(ctx, j, api, moves); err != nil {
		return status, err
	}
	if status, err := u.deploy(ctx, j, api, stack, moves, want, running, redeploy, true); err != nil {
		return status, err
	}
	rctx, cancel := detached(ctx, undoTimeout)
	defer cancel()
	for _, r := range recs {
		if err := u.cfg.Store.DeleteRollback(rctx, r.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			j.Log(LevelWarn, "Could not delete the rollback record of %s: %v", r.Service, err)
		}
		if err := untagRecorded(rctx, api, r); err != nil {
			j.Log(LevelWarn, "Could not remove %s: %v", r.RollbackTag, err)
		}
	}
	ignored := map[string]bool{}
	for _, r := range recs {
		if key := r.ImageRef + "@" + r.NewDigest; !ignored[key] {
			ignored[key] = true
			u.ignore(rctx, j, hostID, r.ImageRef, r.NewDigest, jobUser(j))
		}
	}
	j.Log(LevelInfo, "Stack %s runs the previous images again", stack)
	return JobDone, nil
}

// ForgetRollback forgets the kept rollback of a container (kind
// store.RollbackContainer, target = its name) or of a stack (kind
// store.RollbackStack): the records are deleted and their pins removed
// (a pin that names another image by now is left alone). ErrNoRollback
// when none is kept; ErrHostBusy while a job runs on the host.
func (u *Updater) ForgetRollback(ctx context.Context, hostID, kind, target string) error {
	release, ok := u.lockHost(hostID)
	if !ok {
		return ErrHostBusy
	}
	defer release()
	_, api, err := u.host(ctx, hostID)
	if err != nil {
		return err
	}
	if u.cfg.Store == nil {
		return ErrNoRollback
	}
	all, err := u.cfg.Store.Rollbacks(ctx, hostID)
	if err != nil {
		return err
	}
	n := 0
	for _, r := range all {
		if r.Kind != kind || r.Target != target {
			continue
		}
		n++
		if err := dropRecorded(ctx, api, r); err != nil && !errors.Is(err, ErrImageInUse) {
			u.cfg.Logger.Warn("forget rollback: untag", "host", hostID, "tag", r.RollbackTag, "err", err)
		}
		if err := u.cfg.Store.DeleteRollback(ctx, r.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	if n == 0 {
		return ErrNoRollback
	}
	return nil
}
