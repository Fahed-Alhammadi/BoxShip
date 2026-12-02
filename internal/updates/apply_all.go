package updates

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

// AllRequest is an Update all of one host.
type AllRequest struct {
	HostID string
	User   store.User
	// RegistryAuth as in ContainerRequest.
	RegistryAuth func(ctx context.Context, ref string) (string, error)
	// Stack prepares the update of managed stack name (the server: its
	// lock, BoxShip's own project, undeployed changes, an enabled
	// runner) and returns its redeploy and the lock's release. An error
	// fails that item.
	Stack func(ctx context.Context, name string) (RedeployFunc, func(), error)
	// LockContainer takes the per-container edit lock (the server's
	// recreate lock, key host ID + "/" + container ID) for one container
	// item; ok false fails the item with ErrContainerBusy. nil: no lock.
	LockContainer func(hostID, containerID string) (unlock func(), ok bool)
}

// AllItem is one target of an Update all, in the order they run.
type AllItem struct {
	Kind      JobKind // JobContainer or JobStack
	Target    string  // container name or stack name
	Container string  // container ID (containers)
	Digest    string  // the digest to install (containers)
}

// PlanAll returns what an Update all of hostID would update, in order:
// containers with an update (available or pulled) that are not BoxShip's
// own and not part of a BoxShip stack, by name; then the
// BoxShip stacks with an update, by name. Containers of other compose
// projects are updated one by one.
func (u *Updater) PlanAll(ctx context.Context, hostID string) ([]AllItem, error) {
	h, api, err := u.host(ctx, hostID)
	if err != nil {
		return nil, err
	}
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	var containers, stackItems []AllItem
	stacksSeen := map[string]bool{}
	for _, c := range list {
		project := c.ComposeProject
		managed := false
		if project != "" {
			if managed, err = u.managedStack(ctx, hostID, project); err != nil {
				return nil, err
			}
		}
		// Standalone containers are updated only while they run; stack
		// containers are checked in any state.
		if !managed && c.State != "running" {
			continue
		}
		if managed && stacksSeen[project] {
			continue
		}
		d, err := api.InspectContainer(ctx, c.ID)
		if err != nil {
			continue // gone meanwhile
		}
		if isProtected(h, d) || (managed && ownProject(h, list, project)) {
			continue
		}
		named, err := updateRef(d.ImageRef, d.Summary.ImageID)
		if err != nil {
			continue
		}
		check, ok := u.result(hostID, named.String(), d.Summary.ImageID)
		if !ok || !check.Status.HasUpdate() {
			continue
		}
		name := strings.TrimPrefix(d.Summary.Name, "/")
		if managed {
			stacksSeen[project] = true
			stackItems = append(stackItems, AllItem{Kind: JobStack, Target: project})
			continue
		}
		containers = append(containers, AllItem{Kind: JobContainer, Target: name, Container: d.Summary.ID, Digest: check.RemoteDigest})
	}
	sort.SliceStable(containers, func(a, b int) bool { return containers[a].Target < containers[b].Target })
	sort.SliceStable(stackItems, func(a, b int) bool { return stackItems[a].Target < stackItems[b].Target })
	if n := len(containers) + len(stackItems); n > MaxJobItems {
		return nil, fmt.Errorf("%d items to update: at most %d at a time", n, MaxJobItems)
	}
	return append(containers, stackItems...), nil
}

// UpdateAll updates every item of PlanAll one at a time. The first item
// that fails or is rolled back stops the job; the later items are
// skipped. The job (kind host-all) holds the host's lock throughout.
func (u *Updater) UpdateAll(ctx context.Context, j *JobHandle, r AllRequest) error {
	status, err := u.updateAll(ctx, j, r)
	if err == nil {
		u.refreshChecks(r.HostID)
	}
	return u.finish(j, status, err)
}

func (u *Updater) updateAll(ctx context.Context, j *JobHandle, r AllRequest) (JobStatus, error) {
	pctx, cancel := context.WithTimeout(ctx, u.jobTimeout())
	items, err := u.PlanAll(pctx, r.HostID)
	cancel()
	if err != nil {
		return JobFailed, err
	}
	if len(items) == 0 {
		j.Log(LevelInfo, "Nothing to update on this host")
		return JobDone, nil
	}
	ji := make([]JobItem, len(items))
	for i, it := range items {
		ji[i] = JobItem{Kind: it.Kind, Target: it.Target, HostID: r.HostID}
	}
	j.SetItems(ji)
	j.Log(LevelInfo, "Updating %d items one at a time; the first failure stops the rest", len(items))
	for i, it := range items {
		j.SetItem(i, JobRunning, nil)
		status, err := u.runItem(ctx, j, r, it)
		j.SetItem(i, status, err)
		if err == nil && status == JobDone {
			continue
		}
		if err == nil {
			err = errors.New("the item did not finish")
		}
		for k := i + 1; k < len(items); k++ {
			j.SetItem(k, JobSkipped, nil)
		}
		if len(items) > i+1 {
			j.Log(LevelWarn, "Stopped: %d items were skipped", len(items)-i-1)
		}
		return status, fmt.Errorf("%s %s: %w", it.Kind, it.Target, err)
	}
	j.Log(LevelInfo, "Every item was updated")
	return JobDone, nil
}

// runItem runs one item with its own deadline.
func (u *Updater) runItem(ctx context.Context, j *JobHandle, r AllRequest, it AllItem) (JobStatus, error) {
	switch it.Kind {
	case JobContainer:
		ctx, cancel := context.WithTimeout(ctx, u.jobTimeout())
		defer cancel()
		j.Log(LevelInfo, "— Container %s", it.Target)
		if r.LockContainer != nil {
			unlock, ok := r.LockContainer(r.HostID, it.Container)
			if !ok {
				return JobFailed, ErrContainerBusy
			}
			defer unlock()
		}
		return u.updateContainer(ctx, j, ContainerRequest{
			HostID: r.HostID, Container: it.Container, Digest: it.Digest, User: r.User, RegistryAuth: r.RegistryAuth,
		})
	case JobStack:
		ctx, cancel := context.WithTimeout(ctx, u.jobTimeout()+u.settings().StackDeployTimeout())
		defer cancel()
		j.Log(LevelInfo, "— Stack %s", it.Target)
		if r.Stack == nil {
			return JobFailed, errors.New("stacks cannot be updated here")
		}
		redeploy, release, err := r.Stack(ctx, it.Target)
		if err != nil {
			return JobFailed, err
		}
		defer release()
		return u.updateStack(ctx, j, StackRequest{HostID: r.HostID, Stack: it.Target, User: r.User, RegistryAuth: r.RegistryAuth}, redeploy)
	}
	return JobFailed, fmt.Errorf("unknown item kind %q", it.Kind)
}
