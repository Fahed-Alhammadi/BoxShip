package updates

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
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
	// LockContainer keeps everything else from changing the container of
	// one container item (the server's claimContainer). An error fails the
	// item as not tried. nil: no lock.
	LockContainer func(hostID string, it AllItem) (unlock func(), err error)

	// Only limits the job to the planned items it accepts (nil: all).
	// Automatic updates pass the chosen containers and stacks.
	Only func(AllItem) bool
	// KeepGoing runs the later items after one failed (automatic updates:
	// one broken image must not hold back the others). The job still
	// ends as failed.
	KeepGoing bool
	// Done is called after each item with how it ended (nil: no call).
	Done func(it AllItem, status JobStatus, err error)
	// Intro replaces the job's first log line ("" = the default).
	Intro string
	// Planned, when set, is the plan the job runs (Only still applies),
	// made by the caller under the host's lock; nil: the job plans itself.
	Planned *AllPlan
}

// AllItem is one target of an Update all, in the order they run.
type AllItem struct {
	Kind      JobKind // JobContainer or JobStack
	Target    string  // container name or stack name
	Container string  // container ID (containers)
	Project   string  // its compose project, "" = none (containers)
	// Digest is the digest to install (containers) or, for a stack, the
	// digests its services would get, sorted and joined with ",": the
	// version an automatic update remembers when it fails.
	Digest string
	// Services are a stack's containers with an update (stacks only),
	// by container name.
	Services []PlanService
}

// PlanService is one container of a stack item that has an update.
type PlanService struct {
	Service   string `json:"service"`
	Container string `json:"container"`
	Image     string `json:"image"`
	Digest    string `json:"digest"`
}

// AllPlan is what an Update all of a host would update.
type AllPlan struct {
	Items []AllItem
	// Unreadable are the containers the engine listed but could not
	// inspect (a timeout, a dropped agent): the plan may miss their
	// updates. Containers removed meanwhile are not in it.
	Unreadable []string
}

// Incomplete reports whether some containers could not be read.
func (p AllPlan) Incomplete() bool { return len(p.Unreadable) > 0 }

// PlanAll returns what an Update all of hostID would update, in order:
// containers with an update (available or pulled) that are not BoxShip's
// own and not part of a BoxShip stack, by name; then the
// BoxShip stacks with an update, by name. Containers of other compose
// projects are updated one by one. The plan has no size limit: a job
// refuses more than MaxJobItems of the items it would run.
func (u *Updater) PlanAll(ctx context.Context, hostID string) (AllPlan, error) {
	h, api, err := u.host(ctx, hostID)
	if err != nil {
		return AllPlan{}, err
	}
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return AllPlan{}, err
	}
	var plan AllPlan
	var containers, stackItems []AllItem
	stackDigests := map[string][]string{}
	stackServices := map[string][]PlanService{}
	for _, c := range list {
		project := c.ComposeProject
		managed := false
		if project != "" {
			if managed, err = u.managedStack(ctx, hostID, project); err != nil {
				return AllPlan{}, err
			}
		}
		// Standalone containers are updated only while they run; stack
		// containers are checked in any state.
		if !managed && c.State != "running" {
			continue
		}
		d, err := api.InspectContainer(ctx, c.ID)
		if errors.Is(err, docker.ErrNotFound) {
			continue // removed meanwhile
		}
		if err != nil {
			if ctx.Err() != nil {
				return AllPlan{}, err
			}
			name := strings.TrimPrefix(c.Name, "/")
			if name == "" {
				name = shortID(c.ID)
			}
			plan.Unreadable = append(plan.Unreadable, name)
			continue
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
			if !slices.Contains(stackDigests[project], check.RemoteDigest) {
				stackDigests[project] = append(stackDigests[project], check.RemoteDigest)
			}
			stackServices[project] = append(stackServices[project], PlanService{
				Service: d.Summary.Labels[stacks.LabelService], Container: name, Image: named.String(), Digest: check.RemoteDigest,
			})
			continue
		}
		containers = append(containers, AllItem{Kind: JobContainer, Target: name, Container: d.Summary.ID, Project: project, Digest: check.RemoteDigest})
	}
	for project, digests := range stackDigests {
		sort.Strings(digests)
		svcs := stackServices[project]
		sort.Slice(svcs, func(a, b int) bool { return svcs[a].Container < svcs[b].Container })
		stackItems = append(stackItems, AllItem{Kind: JobStack, Target: project, Digest: strings.Join(digests, ","), Services: svcs})
	}
	sort.SliceStable(containers, func(a, b int) bool { return containers[a].Target < containers[b].Target })
	sort.SliceStable(stackItems, func(a, b int) bool { return stackItems[a].Target < stackItems[b].Target })
	sort.Strings(plan.Unreadable)
	plan.Items = append(containers, stackItems...)
	return plan, nil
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

// maxUnreadableNames is how many unreadable containers a job log names.
const maxUnreadableNames = 10

func (u *Updater) updateAll(ctx context.Context, j *JobHandle, r AllRequest) (JobStatus, error) {
	var plan AllPlan
	if r.Planned != nil {
		plan = *r.Planned
	} else {
		pctx, cancel := context.WithTimeout(ctx, u.jobTimeout())
		p, err := u.PlanAll(pctx, r.HostID)
		cancel()
		if err != nil {
			return JobFailed, err
		}
		plan = p
	}
	items := slices.Clone(plan.Items)
	if r.Only != nil {
		items = slices.DeleteFunc(items, func(it AllItem) bool { return !r.Only(it) })
	}
	if n := len(plan.Unreadable); n > 0 {
		names := plan.Unreadable
		more := ""
		if len(names) > maxUnreadableNames {
			more = fmt.Sprintf(" and %d more", len(names)-maxUnreadableNames)
			names = names[:maxUnreadableNames]
		}
		j.Log(LevelWarn, "Could not read %d %s: %s%s", n, plural(n, "container", "containers"), strings.Join(names, ", "), more)
	}
	if len(items) == 0 {
		if n := len(plan.Unreadable); n > 0 {
			return JobFailed, fmt.Errorf("the scan was incomplete: could not read %d %s", n, plural(n, "container", "containers"))
		}
		j.Log(LevelInfo, "Nothing to update on this host")
		return JobDone, nil
	}
	if n := len(items); n > MaxJobItems {
		return JobFailed, fmt.Errorf("%d items to update: at most %d at a time", n, MaxJobItems)
	}
	ji := make([]JobItem, len(items))
	for i, it := range items {
		ji[i] = JobItem{Kind: it.Kind, Target: it.Target, HostID: r.HostID, Digest: it.Digest}
	}
	j.SetItems(ji)
	switch {
	case r.Intro != "":
		j.Log(LevelInfo, "%s", r.Intro)
	case r.KeepGoing:
		j.Log(LevelInfo, "Updating %d items one at a time", len(items))
	default:
		j.Log(LevelInfo, "Updating %d items one at a time; the first failure stops the rest", len(items))
	}
	var failed []string
	statuses := make([]JobStatus, 0, len(items))
	for i, it := range items {
		j.SetItem(i, JobRunning, nil)
		var out itemImages
		status, err := u.runItem(ctx, j, r, it, &out)
		if err != nil && status == JobDone {
			status = JobFailed
		}
		j.SetItem(i, status, err)
		j.SetItemImages(i, out.previous, out.next, out.services)
		if err == nil && status != JobDone {
			err = errors.New("the item did not finish")
		}
		statuses = append(statuses, status)
		if r.Done != nil {
			r.Done(it, status, err)
		}
		if err == nil {
			continue
		}
		if r.KeepGoing && !u.leftOpen(j) {
			j.Log(LevelError, "%s %s: %s", it.Kind, it.Target, err)
			failed = append(failed, it.Target)
			continue
		}
		// After an item that could not be put back the job stops in any
		// case: recovery repairs it as soon as the job has ended.
		for k := i + 1; k < len(items); k++ {
			j.SetItem(k, JobSkipped, nil)
		}
		if len(items) > i+1 {
			j.Log(LevelWarn, "Stopped: %d items were skipped", len(items)-i-1)
		}
		return jobStatusOf(statuses), fmt.Errorf("%s %s: %w", it.Kind, it.Target, err)
	}
	if len(failed) > 0 {
		return jobStatusOf(statuses), fmt.Errorf("%d of %d items were not updated: %s", len(failed), len(items), strings.Join(failed, ", "))
	}
	j.Log(LevelInfo, "Every item was updated")
	return JobDone, nil
}

// jobStatusOf is a host-all job's status from its items' statuses (the
// items that ran): done when every one is done; rolled-back only when
// none was updated and every one that failed was rolled back (what ran
// before runs again everywhere); otherwise failed.
func jobStatusOf(statuses []JobStatus) JobStatus {
	done, rolledBack := 0, 0
	for _, s := range statuses {
		switch s {
		case JobDone:
			done++
		case JobRolledBack:
			rolledBack++
		}
	}
	switch {
	case done == len(statuses):
		return JobDone
	case done == 0 && rolledBack == len(statuses):
		return JobRolledBack
	default:
		return JobFailed
	}
}

// plural returns one when n is 1, else many.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// notTried marks an item that failed before its update began (a lock
// held by someone else, undeployed stack changes): the new image was
// never tried. The message is the wrapped error's.
type notTried struct{ error }

func (e notTried) Unwrap() error { return e.error }

// NotTried reports whether err says an Update-all item ended before its
// update began, so the same image is worth trying again later.
func NotTried(err error) bool {
	var n notTried
	var d downloadError
	return errors.As(err, &n) || errors.As(err, &d) || errors.Is(err, ErrHostOffline)
}

// runItem runs one item with its own deadline.
func (u *Updater) runItem(ctx context.Context, j *JobHandle, r AllRequest, it AllItem, out *itemImages) (JobStatus, error) {
	switch it.Kind {
	case JobContainer:
		ctx, cancel := context.WithTimeout(ctx, u.updateTimeout())
		defer cancel()
		j.Log(LevelInfo, "— Container %s", it.Target)
		if r.LockContainer != nil {
			unlock, err := r.LockContainer(r.HostID, it)
			if err != nil {
				return JobFailed, notTried{err}
			}
			defer unlock()
		}
		return u.updateContainer(ctx, j, ContainerRequest{
			HostID: r.HostID, Container: it.Container, Digest: it.Digest, User: r.User, RegistryAuth: r.RegistryAuth,
		}, out)
	case JobStack:
		ctx, cancel := context.WithTimeout(ctx, u.updateTimeout()+u.settings().StackDeployTimeout())
		defer cancel()
		j.Log(LevelInfo, "— Stack %s", it.Target)
		if r.Stack == nil {
			return JobFailed, errors.New("stacks cannot be updated here")
		}
		redeploy, release, err := r.Stack(ctx, it.Target)
		if err != nil {
			return JobFailed, notTried{err}
		}
		defer release()
		return u.updateStack(ctx, j, StackRequest{HostID: r.HostID, Stack: it.Target, User: r.User, RegistryAuth: r.RegistryAuth}, redeploy, out)
	}
	return JobFailed, fmt.Errorf("unknown item kind %q", it.Kind)
}
