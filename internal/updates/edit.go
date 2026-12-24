package updates

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// Edit is a change of a container's settings (docker.Recreate) in
// progress. It keeps a plan like an update does, so a server stop or a lost
// connection in the middle is recovered, and no BoxShip update starts
// meanwhile.
type Edit struct {
	u   *Updater
	j   *JobHandle
	api docker.API

	// Container is the container as it was when the edit began.
	Container docker.ContainerDetails
}

// errEditCutOff ends an edit whose code never said how it ended.
var errEditCutOff = errors.New("the edit stopped unexpectedly")

// BeginEdit starts an edit of container (ID or name) on hostID by user;
// newName is the name it gets ("" = unchanged). What an earlier change of
// the host left unfinished is recovered first. Change the container through
// API, then call End; defer Close for a panic. Refusals: ErrSelfUpdateBusy,
// ErrRecovering, ErrHostOffline.
func (u *Updater) BeginEdit(ctx context.Context, hostID, container, newName string, user int64) (*Edit, error) {
	_, api, err := u.host(ctx, hostID)
	if err != nil {
		return nil, err
	}
	d, err := api.InspectContainer(ctx, container)
	if err != nil {
		return nil, err
	}
	name := strings.TrimPrefix(d.Summary.Name, "/")
	if u.cfg.Jobs == nil {
		return nil, errors.New("no job registry")
	}
	if !u.recovery.isIdle() {
		if release, ok := u.lockHost(hostID, recoveryLock); ok {
			u.recoverFirst(ctx, hostID, name)
			release()
		}
		if d, err = api.InspectContainer(ctx, d.Summary.ID); err != nil {
			return nil, err
		}
		name = strings.TrimPrefix(d.Summary.Name, "/")
	}
	j, err := u.cfg.Jobs.startEdit(ctx, hostID, name, user)
	if err != nil {
		return nil, err
	}
	e := &Edit{u: u, j: j, api: api, Container: d}
	entry := planEntry{Kind: planContainer, Name: name, OldID: d.Summary.ID, WasRunning: isRunning(d), StartedAt: startedAt(d)}
	if newName = strings.TrimPrefix(newName, "/"); newName != name {
		entry.NewName = newName
	}
	if _, err = u.beginPlan(ctx, j); err == nil {
		err = u.addPlan(ctx, j, entry)
	}
	if err != nil {
		u.dropPlan(j)
		u.cfg.Jobs.discard(j)
		return nil, fmt.Errorf("save the plan: %w", err)
	}
	return e, nil
}

// API is the host's engine for the docker.Recreate of the edit.
func (e *Edit) API() docker.API { return e.u.recording(e.j, e.api) }

// End ends the edit with docker.Recreate's error. Unless the previous
// container could not be put back, nothing of it is kept; otherwise it
// stays in the host's update history as failed, and recovery finishes it
// when the host answers again. It reports whether that is so.
func (e *Edit) End(ctx context.Context, err error) (unfinished bool) {
	if e.j == nil {
		return false
	}
	j := e.j
	e.j = nil
	if err != nil {
		e.u.restored(ctx, j, e.api, e.Container.Summary.ID, isRunning(e.Container), err)
	}
	if e.u.leftOpen(j) {
		_ = e.u.finish(j, JobFailed, err)
		return true
	}
	e.u.dropPlan(j)
	e.u.cfg.Jobs.discard(j)
	return false
}

// Close ends an edit that End never ended.
func (e *Edit) Close() {
	if e.j != nil {
		e.u.leaveOpen(e.j)
		e.End(context.Background(), errEditCutOff)
	}
}
