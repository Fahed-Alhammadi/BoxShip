package updates

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// ContainerTarget is a container that may be updated or rolled back.
type ContainerTarget struct {
	ID      string // full container ID
	Name    string
	Ref     string // normalized tagged reference ("docker.io/library/nginx:1.27")
	ImageID string // the image the container runs
	Project string // its compose project ("" = none)
}

// CheckContainer resolves container on hostID and refuses what this path
// never updates: BoxShip's own containers (ErrProtected; their compose
// neighbours are fine), containers
// of a BoxShip stack (ErrManagedStack) and images that cannot be
// updated (ErrNotCheckable). Errors from the engine (docker.ErrNotFound…)
// are returned as they are.
func (u *Updater) CheckContainer(ctx context.Context, hostID, container string) (ContainerTarget, error) {
	h, api, err := u.host(ctx, hostID)
	if err != nil {
		return ContainerTarget{}, err
	}
	t, _, err := u.checkContainer(ctx, h, api, container)
	return t, err
}

func (u *Updater) checkContainer(ctx context.Context, h hosts.Host, api docker.API, container string) (ContainerTarget, docker.ContainerDetails, error) {
	d, err := api.InspectContainer(ctx, container)
	if err != nil {
		return ContainerTarget{}, d, err
	}
	t := ContainerTarget{ID: d.Summary.ID, Name: strings.TrimPrefix(d.Summary.Name, "/"), ImageID: d.Summary.ImageID,
		Project: d.Summary.Labels[stacks.LabelProject]}
	if isProtected(h, d) {
		return t, d, ErrProtected
	}
	if project := t.Project; project != "" {
		// Other containers of BoxShip's own compose project are updated
		// like any other: only this container is recreated. Only stack
		// operations on that project are refused (apply_stack.go).
		managed, err := u.managedStack(ctx, h.ID, project)
		if err != nil {
			return t, d, err
		}
		if managed {
			return t, d, ErrManagedStack
		}
	}
	named, err := updateRef(d.ImageRef, d.Summary.ImageID)
	if err != nil {
		return t, d, err
	}
	t.Ref = named.String()
	return t, d, nil
}

// UpdateContainer pulls r.Digest, moves the tag and recreates the
// container, rolling back when it does not run (and become healthy).
func (u *Updater) UpdateContainer(ctx context.Context, j *JobHandle, r ContainerRequest) error {
	ctx, cancel := context.WithTimeout(ctx, u.updateTimeout())
	defer cancel()
	status, err := u.updateContainer(ctx, j, r, nil)
	if err == nil {
		u.refreshChecks(r.HostID)
	}
	return u.finish(j, status, err)
}

// itemImages is what one Update-all item changed (JobItem's images).
type itemImages struct {
	previous, next string // a container's image IDs; next only once done
	services       []JobService
}

// updateContainer is UpdateContainer without the job's end. out (when not
// nil) receives the image IDs before and after.
func (u *Updater) updateContainer(ctx context.Context, j *JobHandle, r ContainerRequest, out *itemImages) (JobStatus, error) {
	if out == nil {
		out = &itemImages{}
	}
	h, api, err := u.host(ctx, r.HostID)
	if err != nil {
		return JobFailed, err
	}
	if !validate.Digest(r.Digest) {
		return JobFailed, fmt.Errorf("invalid digest %q", r.Digest)
	}
	u.recoverFirst(ctx, h.ID, r.Container)
	t, d, err := u.checkContainer(ctx, h, api, r.Container)
	if err != nil {
		return JobFailed, err
	}
	named, _ := updateRef(d.ImageRef, d.Summary.ImageID)
	oldID := t.ImageID
	out.previous = oldID
	j.Log(LevelInfo, "Updating container %s (%s) to %s", t.Name, t.Ref, shortDigest(r.Digest))

	auth, err := registryAuth(ctx, r.RegistryAuth, t.Ref)
	if err != nil {
		return JobFailed, err
	}
	if err := u.confirmDigest(ctx, j, api, h.ID, named, oldID, r.Digest, auth); err != nil {
		return JobFailed, err
	}

	done, err := u.beginPlan(ctx, j)
	if err != nil {
		return JobFailed, err
	}
	defer done()
	tag := validate.RollbackTag("container", t.Name, "")
	prev := u.rollbackFor(ctx, h.ID, store.RollbackContainer, t.Name, "")
	pe, err := u.planPinFor(ctx, j, api, oldID, tag)
	if err != nil {
		return JobFailed, err
	}
	if err := pin(ctx, j, api, oldID, tag); err != nil {
		u.unpin(ctx, j, api, pe, prev)
		return JobFailed, err
	}
	j.Stage(1, 3, "Downloading the new image")
	pctx, pcancel := pullContext(ctx, u.settings().UpdatesHealth()+verifyMargin)
	newID, err := pullDigest(pctx, j, api, named, r.Digest, auth)
	pcancel()
	if err != nil {
		u.unpin(ctx, j, api, pe, prev)
		return JobFailed, err
	}
	if newID == oldID {
		j.Log(LevelInfo, "The pulled image is the one the container already runs: nothing to update")
		u.unpin(ctx, j, api, pe, prev)
		out.next = oldID
		return JobDone, nil
	}

	// The plan is saved before the tag moves: a restart in the middle can
	// put back exactly what was there.
	before, err := tagTarget(ctx, api, t.Ref)
	if err != nil {
		u.unpin(ctx, j, api, pe, prev)
		return JobFailed, err
	}
	te := planEntry{Kind: planTag, Ref: t.Ref, Before: before, After: newID}
	ce := planEntry{Kind: planContainer, Name: t.Name, OldID: t.ID, Before: oldID, After: newID, WasRunning: isRunning(d), StartedAt: startedAt(d)}
	if err := u.addPlan(ctx, j, te); err != nil {
		u.unpin(ctx, j, api, pe, prev)
		return JobFailed, err
	}
	if err := u.addPlan(ctx, j, ce); err != nil {
		u.unpin(ctx, j, api, pe, prev)
		return JobFailed, err
	}
	if err := moveTag(ctx, api, newID, t.Ref); err != nil {
		status, err := u.undoTag(ctx, j, api, te, JobFailed, err)
		u.unpin(ctx, j, api, pe, prev)
		return status, err
	}
	j.Log(LevelInfo, "%s now points to %s", t.Ref, shortDigest(newID))

	newCID, status, err := u.recreate(ctx, j, api, t, d, newID, r.Force, 2, 3)
	if err != nil {
		status, err = u.undoTag(ctx, j, api, te, status, err)
		u.unpin(ctx, j, api, pe, prev)
		return status, err
	}
	j.Log(LevelInfo, "Container %s runs the new image (%s)", t.Name, shortID(newCID))
	u.keepRollback(ctx, j, api, store.RollbackRow{
		HostID: h.ID, Kind: store.RollbackContainer, Target: t.Name, ImageRef: t.Ref,
		OldImageID: oldID, NewImageID: newID, NewDigest: r.Digest, RollbackTag: tag, JobID: j.ID(),
	}, prev)
	out.next = newID
	return JobDone, nil
}

// isRunning reports whether a container runs (or is paused).
func isRunning(d docker.ContainerDetails) bool {
	st := d.State.Status
	if st == "" {
		st = d.Summary.State
	}
	return isUp(st)
}

// startedAt is when a container was last started (nil: unknown).
func startedAt(d docker.ContainerDetails) *time.Time {
	if d.State.StartedAt.IsZero() {
		return nil
	}
	t := d.State.StartedAt
	return &t
}

// recordingAPI saves the new container's ID in the plan as soon as it
// exists, so recovery can tell it from one the user created.
type recordingAPI struct {
	docker.API
	created func(ctx context.Context, id string)
}

func (a recordingAPI) CreateContainer(ctx context.Context, req docker.CreateRequest) (string, []string, error) {
	id, warnings, err := a.API.CreateContainer(ctx, req)
	if err == nil {
		a.created(ctx, id)
	}
	return id, warnings, err
}

// recording is api for a docker.Recreate of j's plan.
func (u *Updater) recording(j *JobHandle, api docker.API) docker.API {
	return recordingAPI{API: api, created: func(ctx context.Context, id string) {
		if err := u.addPlan(ctx, j, planEntry{Kind: planCreated, NewID: id}); err != nil {
			u.cfg.Logger.Warn("update plan: new container", "job", j.ID(), "err", err)
		}
	}}
}

// restored reports whether the container a failed docker.Recreate worked on
// is back as it was. When that cannot be said (the host does not answer, or
// the engine may still be stopping it) the plan stays open for recovery.
func (u *Updater) restored(ctx context.Context, j *JobHandle, api docker.API, id string, wasRunning bool, err error) bool {
	var re *docker.RecreateError
	if !errors.As(err, &re) {
		return true // it never began
	}
	if re.RestoreErr != nil {
		u.leaveOpen(j)
		return false
	}
	if re.Step == "check" || strings.HasPrefix(re.Step, "pull ") || !wasRunning {
		return true
	}
	ctx, cancel := detached(ctx, undoTimeout)
	defer cancel()
	d, ierr := api.InspectContainer(ctx, id)
	up := ierr == nil && isRunning(d)
	if !up || re.Step == "stop" {
		u.leaveOpen(j)
	}
	return up
}

// recreate replaces container t (inspected as d) with one created from
// t.Ref, which must now point to imageID, and waits for it to be healthy.
// On failure the status says whether the old container was restored
// (rolled-back), or the error says where it is kept (failed).
func (u *Updater) recreate(ctx context.Context, j *JobHandle, api docker.API, t ContainerTarget, d docker.ContainerDetails, imageID string, force bool, stage, stages int) (string, JobStatus, error) {
	base, _, err := docker.CurrentRequest(ctx, api, t.ID)
	if err != nil {
		return "", JobFailed, fmt.Errorf("read the container's configuration: %w", err)
	}
	spec := docker.SpecOf(base)
	spec.Image = d.ImageRef
	if _, ok := spec.Labels[docker.ComposeImageLabel]; ok {
		spec.Labels = maps.Clone(spec.Labels)
		spec.Labels[docker.ComposeImageLabel] = docker.ComposeImageValue(ctx, api, d, imageID)
	}
	wait := u.waitOptions()
	verify := func(ctx context.Context, newCID string) error {
		nd, err := api.InspectContainer(ctx, newCID)
		if err != nil {
			return err
		}
		if nd.Summary.ImageID != imageID {
			return fmt.Errorf("the new container runs %s, not the pulled image %s", shortDigest(nd.Summary.ImageID), shortDigest(imageID))
		}
		j.Stage(stage+1, stages, "Checking that the new container runs")
		j.Log(LevelInfo, "Waiting up to %s for the new container to run and be healthy", wait.Timeout)
		return docker.WaitHealthy(ctx, api, newCID, wait)
	}
	j.Stage(stage, stages, "Replacing the container")
	j.Log(LevelInfo, "Recreating %s (the old container stays until the new one is verified)", t.Name)
	newCID, warnings, err := docker.Recreate(ctx, u.recording(j, api), t.ID, spec, docker.RecreateOptions{Force: force, Verify: verify})
	for _, w := range warnings {
		j.Log(LevelWarn, "%s", w)
	}
	if err != nil {
		back := u.restored(ctx, j, api, t.ID, isRunning(d), err)
		var re *docker.RecreateError
		switch {
		case errors.As(err, &re) && re.RestoreErr != nil:
			return "", JobFailed, err
		case errors.As(err, &re) && re.Step == "check":
			return "", JobFailed, err // nothing was touched
		case re != nil && !back:
			return "", JobFailed, fmt.Errorf("%w; it could not be confirmed that the previous container runs again", err)
		case re != nil:
			return "", JobRolledBack, err
		default:
			return "", JobFailed, err
		}
	}
	if nd, err := api.InspectContainer(ctx, newCID); err == nil && nd.Summary.ImageID != imageID {
		j.Log(LevelWarn, "The new container runs %s, not %s", shortDigest(nd.Summary.ImageID), shortDigest(imageID))
	}
	return newCID, JobDone, nil
}

// undoTag puts a moved tag back exactly as the plan saw it (detached from
// the job's deadline). When that fails the job cannot claim the previous
// state is back: the status becomes failed and the error says so.
func (u *Updater) undoTag(ctx context.Context, j *JobHandle, api docker.API, e planEntry, status JobStatus, cause error) (JobStatus, error) {
	ctx, cancel := detached(ctx, undoTimeout)
	defer cancel()
	if err := restoreTag(ctx, api, e.Ref, e.Before, e.After); err != nil {
		j.Log(LevelError, "Could not put %s back: %v", e.Ref, err)
		if !errors.Is(err, errTagChanged) {
			u.leaveOpen(j)
		}
		return JobFailed, fmt.Errorf("%w; putting %s back also failed: %v", cause, e.Ref, err)
	}
	if e.Before == "" {
		j.Log(LevelInfo, "%s is removed again", e.Ref)
	} else {
		j.Log(LevelInfo, "%s points to %s again", e.Ref, shortDigest(e.Before))
	}
	return status, cause
}

// keepRollback records a successful update's rollback (or, when rollback
// images are not kept, removes the pin at once). Runs detached.
func (u *Updater) keepRollback(ctx context.Context, j *JobHandle, api docker.API, row store.RollbackRow, prev *store.RollbackRow) {
	ctx, cancel := detached(ctx, undoTimeout)
	defer cancel()
	keep := u.settings().UpdatesKeepRollback()
	if keep <= 0 || u.cfg.Store == nil {
		if prev != nil && u.cfg.Store != nil {
			_ = u.cfg.Store.DeleteRollback(ctx, prev.ID)
		}
		defer u.dropPrevious(ctx, j, api, prev, row)
		switch err := dropRecorded(ctx, api, row); {
		case errors.Is(err, ErrImageInUse):
			j.Log(LevelInfo, "The previous image %s stays: %v", shortID(row.OldImageID), err)
		case err != nil:
			j.Log(LevelWarn, "Could not remove the previous image %s: %v", shortID(row.OldImageID), err)
		default:
			j.Log(LevelInfo, "The previous image is not kept (Settings → Server: keep the previous image for rollback)")
		}
		return
	}
	row.CreatedAt = u.cfg.Now().UTC()
	if _, err := u.cfg.Store.PutRollback(ctx, row); err != nil {
		j.Log(LevelWarn, "Could not record the rollback: %v", err)
		return
	}
	j.Log(LevelInfo, "The previous image is kept as %s until %s", row.RollbackTag,
		row.CreatedAt.Add(keep).Format("2006-01-02 15:04 UTC"))
	u.dropPrevious(ctx, j, api, prev, row)
}

// dropPrevious removes the image the replaced record prev kept.
func (u *Updater) dropPrevious(ctx context.Context, j *JobHandle, api docker.API, prev *store.RollbackRow, row store.RollbackRow) {
	switch err := dropEarlier(ctx, api, prev, row); {
	case errors.Is(err, ErrImageInUse):
		j.Log(LevelInfo, "The image kept before that, %s, stays: %v", shortDigest(prev.OldImageID), err)
	case err != nil:
		j.Log(LevelWarn, "Could not remove the image kept before that, %s: %v", shortDigest(prev.OldImageID), err)
	}
}

// rollbackFor returns the rollback record of a target, or nil.
func (u *Updater) rollbackFor(ctx context.Context, hostID, kind, target, service string) *store.RollbackRow {
	if u.cfg.Store == nil {
		return nil
	}
	r, err := u.cfg.Store.RollbackFor(ctx, hostID, kind, target, service)
	if err != nil {
		return nil
	}
	return &r
}

// confirmDigest accepts digest when it is the latest check's remote digest
// for (ref, imageID) or, for registries other than Docker Hub, what the
// host's engine reports for ref now, so a click on a stale page installs
// only an image the registry still offers for that tag. Docker Hub is never
// asked through the engine (it counts a manifest GET as a pull) unless the
// admin switched Hub checks to the engines: a stale Hub click is refused
// with "check again".
func (u *Updater) confirmDigest(ctx context.Context, j *JobHandle, api docker.API, hostID string, ref reference.NamedTagged, imageID, digest, auth string) error {
	if c, ok := u.result(hostID, ref.String(), imageID); ok {
		if c.Status == StatusNotCheckable {
			return fmt.Errorf("%w: %s", ErrNotCheckable, c.Reason)
		}
		if c.RemoteDigest == digest {
			return nil
		}
	}
	if reference.Domain(ref) == "docker.io" && !u.settings().UpdatesHubThroughEngine {
		return fmt.Errorf("%w (the last check of %s did not offer %s)", ErrDigestChanged, ref.String(), shortDigest(digest))
	}
	j.Log(LevelInfo, "Asking the registry for the current image of %s", ref.String())
	info, err := api.DistributionInspect(ctx, ref.String(), docker.PullOptions{RegistryAuth: auth})
	if err != nil {
		return fmt.Errorf("could not confirm the image with the registry: %w", err)
	}
	if info.Digest != digest {
		return fmt.Errorf("%w (the registry now offers %s for %s)", ErrDigestChanged, shortDigest(info.Digest), ref.String())
	}
	return nil
}

// registryAuth calls fn for ref ("" when fn is nil).
func registryAuth(ctx context.Context, fn func(context.Context, string) (string, error), ref string) (string, error) {
	if fn == nil {
		return "", nil
	}
	a, err := fn(ctx, ref)
	if err != nil {
		return "", fmt.Errorf("registry credentials: %w", err)
	}
	return a, nil
}

// shortID is the first 12 characters of a container ID.
func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
