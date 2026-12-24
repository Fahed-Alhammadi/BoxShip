package updates

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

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
	u.recoverFirst(ctx, h.ID, container)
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
	ce := planEntry{Kind: planContainer, Name: t.Name, OldID: t.ID, Before: rec.NewImageID, After: rec.OldImageID, WasRunning: isRunning(d), StartedAt: startedAt(d)}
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

// StackRollbackService is a service that Roll back takes to another image.
type StackRollbackService struct {
	Service   string `json:"service"`
	ImageRef  string `json:"imageRef"`
	FromImage string `json:"fromImageId"` // what it runs now
	ToImage   string `json:"toImageId"`   // what it runs after the rollback
}

// StackRollback is what Roll back does to a stack: it undoes its last
// update, and only that one.
type StackRollback struct {
	Stack    string                 `json:"stack"`
	At       time.Time              `json:"at"`
	Expires  time.Time              `json:"expires"`
	Services []StackRollbackService `json:"services"` // by name

	records []store.RollbackRow
	targets map[string]store.RollbackRow // image reference → the record its tag goes back to
}

// ServiceNames are the services that go back, in order.
func (r StackRollback) ServiceNames() []string {
	out := make([]string, len(r.Services))
	for i, s := range r.Services {
		out[i] = s.Service
	}
	return out
}

// LastRollbacks drops the stack records Roll back would not use now: those
// of an update of the stack before its last one. Other records stay.
func LastRollbacks(all []store.RollbackRow) []store.RollbackRow {
	newest := map[string]store.RollbackRow{} // stack → its newest record
	for _, r := range all {
		if r.Kind != store.RollbackStack {
			continue
		}
		n, ok := newest[r.Target]
		if !ok || r.CreatedAt.After(n.CreatedAt) || (r.CreatedAt.Equal(n.CreatedAt) && r.ID > n.ID) {
			newest[r.Target] = r
		}
	}
	out := make([]store.RollbackRow, 0, len(all))
	for _, r := range all {
		// Records from before the job was stored have "" and stay together.
		if r.Kind != store.RollbackStack || r.JobID == newest[r.Target].JobID {
			out = append(out, r)
		}
	}
	return out
}

// stackRollback works out what a rollback with recs (the records of one
// update) does to a stack whose services run as given. A service on the
// same image reference as a recorded one goes back with it: the tag they
// share moves, and the deploy recreates both. ErrChangedSinceUpdate when a
// service of either kind no longer runs what the update installed; the
// services are filled in all the same.
func stackRollback(stack string, recs []store.RollbackRow, services map[string]*stackService) (StackRollback, error) {
	out := StackRollback{Stack: stack, Services: []StackRollbackService{}, records: recs, targets: map[string]store.RollbackRow{}}
	var changed error
	recorded := map[string]bool{}
	for _, r := range recs {
		if r.CreatedAt.After(out.At) {
			out.At = r.CreatedAt
		}
		recorded[r.Service] = true
		if _, ok := out.targets[r.ImageRef]; !ok {
			out.targets[r.ImageRef] = r
		}
		to := out.targets[r.ImageRef].OldImageID
		svc := services[r.Service]
		if svc == nil {
			changed = cmp.Or(changed, fmt.Errorf("%w (service %s has no container)", ErrChangedSinceUpdate, r.Service))
			continue
		}
		if err := unchangedSinceUpdate(svc.ref, svc.imageID, r); err != nil {
			changed = cmp.Or(changed, fmt.Errorf("%w (service %s)", err, r.Service))
		}
		out.Services = append(out.Services, StackRollbackService{Service: r.Service, ImageRef: r.ImageRef, FromImage: svc.imageID, ToImage: to})
	}
	for _, name := range sortedKeys(services) {
		if recorded[name] {
			continue
		}
		svc := services[name]
		named, err := updateRef(svc.ref, svc.imageID)
		if err != nil {
			continue
		}
		r, ok := out.targets[named.String()]
		if !ok || svc.imageID == r.OldImageID {
			continue
		}
		if svc.imageID != r.NewImageID {
			changed = cmp.Or(changed, fmt.Errorf("%w (service %s uses the same image reference)", ErrChangedSinceUpdate, name))
		}
		out.Services = append(out.Services, StackRollbackService{Service: name, ImageRef: r.ImageRef, FromImage: svc.imageID, ToImage: r.OldImageID})
	}
	slices.SortFunc(out.Services, func(a, b StackRollbackService) int { return cmp.Compare(a.Service, b.Service) })
	return out, changed
}

// StackRollbackOffers is what Roll back would do to each stack of a host,
// by name: from the containers of targets (HostUpdates) and the host's
// records. A stack none of whose updated services still runs what its last
// update installed is left out: nothing can be rolled back there.
func StackRollbackOffers(targets []Target, all []store.RollbackRow, keep time.Duration) []StackRollback {
	recs := map[string][]store.RollbackRow{}
	for _, r := range LastRollbacks(all) {
		if r.Kind == store.RollbackStack {
			recs[r.Target] = append(recs[r.Target], r)
		}
	}
	running := map[string]map[string]*stackService{}
	for _, t := range targets {
		for _, c := range t.Containers {
			if !c.Managed || c.Stack == "" || c.Service == "" || recs[c.Stack] == nil {
				continue
			}
			if running[c.Stack] == nil {
				running[c.Stack] = map[string]*stackService{}
			}
			if running[c.Stack][c.Service] == nil {
				running[c.Stack][c.Service] = &stackService{name: c.Service, ref: t.ImageRef, imageID: t.ImageID}
			}
		}
	}
	out := []StackRollback{}
	for _, stack := range sortedKeys(recs) {
		services := running[stack]
		if !slices.ContainsFunc(recs[stack], func(r store.RollbackRow) bool {
			return services[r.Service] != nil && services[r.Service].imageID == r.NewImageID
		}) {
			continue
		}
		rb, _ := stackRollback(stack, recs[stack], services)
		rb.Expires = rb.At.Add(keep)
		out = append(out, rb)
	}
	return out
}

// StackRollbacks returns what rolling a stack's last update back does
// (ErrNoRollback when none is kept, ErrImageGone when one image was
// removed, ErrChangedSinceUpdate when a service no longer runs what the
// update installed).
func (u *Updater) StackRollbacks(ctx context.Context, hostID, stack string) (StackRollback, error) {
	_, api, err := u.host(ctx, hostID)
	if err != nil {
		return StackRollback{}, err
	}
	rb, _, err := u.stackRollbackNow(ctx, api, hostID, stack)
	return rb, err
}

// stackRollbackNow is StackRollbacks with the stack's services as they run.
func (u *Updater) stackRollbackNow(ctx context.Context, api docker.API, hostID, stack string) (StackRollback, map[string]*stackService, error) {
	recs, err := u.stackRecords(ctx, api, hostID, stack)
	if err != nil {
		return StackRollback{}, nil, err
	}
	services, _, err := stackServices(ctx, api, stack)
	if err != nil {
		return StackRollback{}, nil, err
	}
	rb, err := stackRollback(stack, recs, services)
	return rb, services, err
}

// stackRecords returns the records of a stack's last update.
func (u *Updater) stackRecords(ctx context.Context, api docker.API, hostID, stack string) ([]store.RollbackRow, error) {
	if u.cfg.Store == nil {
		return nil, ErrNoRollback
	}
	all, err := u.cfg.Store.Rollbacks(ctx, hostID)
	if err != nil {
		return nil, err
	}
	out := slices.DeleteFunc(LastRollbacks(all), func(r store.RollbackRow) bool {
		return r.Kind != store.RollbackStack || r.Target != stack
	})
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

// RollbackStack undoes a stack's last update: exactly the services of
// StackRollbacks go back to their previous images. The kept images of
// earlier updates stay, and are offered next.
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
	u.recoverFirst(ctx, hostID, "")
	rb, services, err := u.stackRollbackNow(ctx, api, hostID, stack)
	if err != nil {
		return JobFailed, err
	}
	done, err := u.beginPlan(ctx, j)
	if err != nil {
		return JobFailed, err
	}
	defer done()
	var moves []tagMove
	want := map[string]string{}
	running := map[string]bool{}
	for _, s := range rb.Services {
		want[s.Service] = s.ToImage
		running[s.Service] = services[s.Service].running
	}
	for _, ref := range sortedKeys(rb.targets) {
		r := rb.targets[ref]
		before, err := tagTarget(ctx, api, ref)
		if err == nil {
			err = u.addPlan(ctx, j, planEntry{Kind: planTag, Ref: ref, Before: before, After: r.OldImageID})
		}
		if err != nil {
			return JobFailed, err
		}
		moves = append(moves, tagMove{ref: ref, before: before, run: r.NewImageID, to: r.OldImageID})
	}
	j.Log(LevelInfo, "Rolling back the last update of stack %s: %s", stack, strings.Join(rb.ServiceNames(), ", "))
	if status, err := u.applyMoves(ctx, j, api, moves); err != nil {
		return status, err
	}
	if status, err := u.deploy(ctx, j, api, stack, moves, want, running, redeploy, true); err != nil {
		return status, err
	}
	rctx, cancel := detached(ctx, undoTimeout)
	defer cancel()
	for _, r := range rb.records {
		if err := u.cfg.Store.DeleteRollback(rctx, r.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			j.Log(LevelWarn, "Could not delete the rollback record of %s: %v", r.Service, err)
		}
		if err := untagRecorded(rctx, api, r); err != nil {
			j.Log(LevelWarn, "Could not remove %s: %v", r.RollbackTag, err)
		}
	}
	ignored := map[string]bool{}
	for _, r := range rb.records {
		if key := r.ImageRef + "@" + r.NewDigest; !ignored[key] {
			ignored[key] = true
			u.ignore(rctx, j, hostID, r.ImageRef, r.NewDigest, jobUser(j))
		}
	}
	j.Log(LevelInfo, "Rolled back: %s", strings.Join(rb.ServiceNames(), ", "))
	return JobDone, nil
}

// ForgetRollback forgets the kept rollback of a container (kind
// store.RollbackContainer, target = its name) or of a stack (kind
// store.RollbackStack: of its last update only, what Roll back would undo):
// the records are deleted and their pins removed
// (a pin that names another image by now is left alone). ErrNoRollback
// when none is kept; ErrHostBusy while a job runs on the host.
func (u *Updater) ForgetRollback(ctx context.Context, hostID, kind, target string) error {
	release, ok := u.lockHost(hostID, maintenanceLock)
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
	for _, r := range LastRollbacks(all) {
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
