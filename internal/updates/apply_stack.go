package updates

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// MaxStackServices caps the services of one stack update.
const MaxStackServices = 64

// tagMove is one image reference of a stack job.
type tagMove struct {
	ref    string
	before string // what ref pointed to before the job ("" = no such tag)
	run    string // the image the services ran before the job
	to     string // the image the services must run now
}

// stackService is one service of a deployed stack.
type stackService struct {
	name       string
	ref        string // as the containers use it
	imageID    string
	containers []string
	running    bool // at least one of its containers runs
}

// stackServices returns the services of a stack's containers (any state),
// by name. Containers of one service that run different images take the
// first one's.
func stackServices(ctx context.Context, api docker.API, stack string) (map[string]*stackService, []docker.ContainerSummary, error) {
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]*stackService{}
	for _, c := range list {
		if c.ComposeProject != stack {
			continue
		}
		name := c.Labels[stacks.LabelService]
		if name == "" {
			continue
		}
		svc := out[name]
		if svc == nil {
			d, err := api.InspectContainer(ctx, c.ID)
			if err != nil {
				return nil, nil, fmt.Errorf("inspect %s: %w", c.Name, err)
			}
			svc = &stackService{name: name, ref: d.ImageRef, imageID: d.Summary.ImageID}
			out[name] = svc
		}
		svc.containers = append(svc.containers, c.ID)
		if c.State == "running" || c.State == "paused" || c.State == "restarting" {
			svc.running = true
		}
	}
	return out, list, nil
}

// UpdateStack updates the selected services of a managed stack: each
// selected service's image is pinned, pulled by digest, checked and
// tagged, then the stack is deployed again without pull (compose recreates
// exactly the services whose image changed) and every container of those
// services must become healthy. On failure every moved tag goes back and
// the stack is deployed again.
func (u *Updater) UpdateStack(ctx context.Context, j *JobHandle, r StackRequest, redeploy RedeployFunc) error {
	ctx, cancel := context.WithTimeout(ctx, u.updateTimeout()+u.settings().StackDeployTimeout())
	defer cancel()
	status, err := u.updateStack(ctx, j, r, redeploy, nil)
	if err == nil {
		u.refreshChecks(r.HostID)
	}
	return u.finish(j, status, err)
}

// stackPlan is one image reference of a stack update.
type stackPlan struct {
	named    reference.NamedTagged
	oldID    string
	digest   string
	services []string
}

// pinned is a pin a stack job made.
type pinned struct {
	entry planEntry
	prev  *store.RollbackRow
}

// updateStack is UpdateStack without the job's end. out (when not nil)
// receives the updated services with their image IDs before and after.
func (u *Updater) updateStack(ctx context.Context, j *JobHandle, r StackRequest, redeploy RedeployFunc, out *itemImages) (JobStatus, error) {
	if out == nil {
		out = &itemImages{}
	}
	h, api, err := u.host(ctx, r.HostID)
	if err != nil {
		return JobFailed, err
	}
	if len(r.Services) > MaxStackServices {
		return JobFailed, fmt.Errorf("at most %d services per update", MaxStackServices)
	}
	u.recoverFirst(ctx, h.ID, "")
	services, list, err := stackServices(ctx, api, r.Stack)
	if err != nil {
		return JobFailed, err
	}
	if ownProject(h, list, r.Stack) {
		return JobFailed, ErrProtected
	}
	refOf := func(svc *stackService) string {
		named, err := updateRef(svc.ref, svc.imageID)
		if err != nil {
			return ""
		}
		return named.String()
	}

	// The selected services and their digests.
	selected := map[string]string{}
	if len(r.Services) > 0 {
		for name, digest := range r.Services {
			if !validate.ComposeServiceName(name) || services[name] == nil {
				return JobFailed, fmt.Errorf("%w %q: it has no container in stack %s", ErrUnknownService, name, r.Stack)
			}
			if !validate.Digest(digest) {
				return JobFailed, fmt.Errorf("invalid digest for service %s", name)
			}
			selected[name] = digest
		}
		// A service on the same image reference changes with it anyway
		// (compose recreates it once the tag moves): it is part of the
		// update, with its own pin and rollback record.
		for _, name := range sortedKeys(services) {
			if _, ok := selected[name]; ok {
				continue
			}
			ref := refOf(services[name])
			for _, other := range sortedKeys(selected) {
				if ref != "" && refOf(services[other]) == ref {
					selected[name] = selected[other]
					j.Log(LevelInfo, "Service %s uses the same image as %s (%s): it is updated too", name, other, ref)
					break
				}
			}
		}
	} else {
		for name, svc := range services {
			ref := refOf(svc)
			if ref == "" {
				continue
			}
			if c, ok := u.result(h.ID, ref, svc.imageID); ok && c.Status.HasUpdate() && validate.Digest(c.RemoteDigest) {
				selected[name] = c.RemoteDigest
			}
		}
	}
	if len(selected) == 0 {
		j.Log(LevelInfo, "No service of %s has an update", r.Stack)
		return JobDone, nil
	}

	// Group by image reference: a reference shared by two services moves once.
	// oldID is the image of a service that was asked for: one that was only
	// added may run the new image already.
	plans := map[string]*stackPlan{}
	names := sortedKeys(selected)
	for _, name := range names {
		svc := services[name]
		named, err := updateRef(svc.ref, svc.imageID)
		if err != nil {
			return JobFailed, fmt.Errorf("service %s: %w", name, err)
		}
		key := named.String()
		p := plans[key]
		switch {
		case p == nil:
			plans[key] = &stackPlan{named: named, oldID: svc.imageID, digest: selected[name], services: []string{name}}
		case p.digest != selected[name]:
			return JobFailed, fmt.Errorf("services %s and %s use %s: they must be updated to the same image", p.services[0], name, key)
		default:
			if p.oldID != svc.imageID {
				j.Log(LevelWarn, "Services %s and %s run different images of %s; both go to the new one", p.services[0], name, key)
			}
			if _, asked := r.Services[p.services[0]]; !asked && r.Services[name] != "" {
				p.oldID = svc.imageID
			}
			p.services = append(p.services, name)
		}
	}
	refs := sortedKeys(plans)
	j.Log(LevelInfo, "Updating stack %s: %s", r.Stack, strings.Join(names, ", "))
	out.services = make([]JobService, len(names))
	for i, name := range names {
		out.services[i] = JobService{Service: name, PreviousImage: services[name].imageID}
	}
	// finished fills in the images the services run now.
	finished := func(next map[string]string) {
		for i := range out.services {
			s := &out.services[i]
			s.NewImage = s.PreviousImage
			if id, ok := next[s.Service]; ok {
				s.NewImage = id
			}
		}
	}

	auths := map[string]string{}
	for _, ref := range refs {
		p := plans[ref]
		auth, err := registryAuth(ctx, r.RegistryAuth, ref)
		if err != nil {
			return JobFailed, err
		}
		auths[ref] = auth
		if err := u.confirmDigest(ctx, j, api, h.ID, p.named, p.oldID, p.digest, auth); err != nil {
			return JobFailed, err
		}
	}

	done, err := u.beginPlan(ctx, j)
	if err != nil {
		return JobFailed, err
	}
	defer done()
	// Pin every selected service's current image.
	pins := map[string]pinned{}
	unpinAll := func(only map[string]bool) {
		for _, name := range sortedKeys(pins) {
			if only == nil || only[name] {
				u.unpin(ctx, j, api, pins[name].entry, pins[name].prev)
			}
		}
	}
	for _, name := range names {
		tag := validate.RollbackTag("stack", r.Stack, name)
		prev := u.rollbackFor(ctx, h.ID, store.RollbackStack, r.Stack, name)
		pe, err := u.planPinFor(ctx, j, api, services[name].imageID, tag)
		if err != nil {
			unpinAll(nil)
			return JobFailed, err
		}
		pins[name] = pinned{entry: pe, prev: prev}
		if err := pin(ctx, j, api, services[name].imageID, tag); err != nil {
			unpinAll(nil)
			return JobFailed, err
		}
	}

	// Pull and check, leaving time for the deploy and the health wait.
	pctx, pcancel := pullContext(ctx, u.settings().UpdatesHealth()+u.settings().StackDeployTimeout()+verifyMargin)
	newIDs := map[string]string{}
	skipped := map[string]bool{}
	j.Stage(1, 3, "Downloading the new images")
	for i, ref := range refs {
		p := plans[ref]
		j.Portion(i, len(refs))
		newID, err := pullDigest(pctx, j, api, p.named, p.digest, auths[ref])
		if err != nil {
			pcancel()
			unpinAll(nil)
			return JobFailed, err
		}
		// Services that run the pulled image already have nothing to do: no
		// pin and no rollback record, which would name the new image.
		var outdated, current []string
		for _, s := range p.services {
			if services[s].imageID == newID {
				skipped[s] = true
				current = append(current, s)
			} else {
				outdated = append(outdated, s)
			}
		}
		if len(outdated) == 0 {
			j.Log(LevelInfo, "%s: the pulled image is the one already running", ref)
			continue
		}
		if len(current) > 0 {
			j.Log(LevelInfo, "Already on the new image of %s: %s. If this update fails, that goes back too: the services share the tag",
				ref, strings.Join(current, ", "))
		}
		if p.oldID == newID {
			p.oldID = services[outdated[0]].imageID // what a failed deploy puts back
		}
		p.services = outdated
		newIDs[ref] = newID
	}
	pcancel()

	// Save every tag move before the first one.
	var moves []tagMove
	want := map[string]string{} // service → image ID its containers must run
	running := map[string]bool{}
	for _, ref := range refs {
		newID, ok := newIDs[ref]
		if !ok {
			continue
		}
		before, err := tagTarget(ctx, api, ref)
		if err == nil {
			err = u.addPlan(ctx, j, planEntry{Kind: planTag, Ref: ref, Before: before, After: newID})
		}
		if err != nil {
			unpinAll(nil)
			return JobFailed, err
		}
		moves = append(moves, tagMove{ref: ref, before: before, run: plans[ref].oldID, to: newID})
		for _, s := range plans[ref].services {
			want[s] = newID
			running[s] = services[s].running
		}
	}
	if len(moves) == 0 {
		unpinAll(nil)
		j.Log(LevelInfo, "Nothing to update")
		finished(nil)
		return JobDone, nil
	}
	unpinAll(skipped)
	if status, err := u.applyMoves(ctx, j, api, moves); err != nil {
		unpinAll(nil)
		return status, err
	}

	status, err := u.deploy(ctx, j, api, r.Stack, moves, want, running, redeploy, false)
	if err != nil {
		unpinAll(nil)
		return status, err
	}
	for _, ref := range refs {
		newID, ok := newIDs[ref]
		if !ok {
			continue
		}
		p := plans[ref]
		for _, s := range p.services {
			u.keepRollback(ctx, j, api, store.RollbackRow{
				HostID: h.ID, Kind: store.RollbackStack, Target: r.Stack, Service: s, ImageRef: ref,
				OldImageID: services[s].imageID, NewImageID: newID, NewDigest: p.digest, RollbackTag: pins[s].entry.Ref, JobID: j.ID(),
			}, pins[s].prev)
		}
	}
	j.Log(LevelInfo, "Stack %s is updated", r.Stack)
	finished(want)
	return JobDone, nil
}

// applyMoves moves every tag to its new image; on failure the moved ones
// go back exactly as they were.
func (u *Updater) applyMoves(ctx context.Context, j *JobHandle, api docker.API, moves []tagMove) (JobStatus, error) {
	for i, m := range moves {
		if err := moveTag(ctx, api, m.to, m.ref); err != nil {
			status := JobFailed
			for k := i; k >= 0; k-- {
				status, err = u.undoTag(ctx, j, api, planEntry{Ref: moves[k].ref, Before: moves[k].before, After: moves[k].to}, status, err)
			}
			return status, err
		}
		j.Log(LevelInfo, "%s now points to %s", m.ref, shortDigest(m.to))
	}
	return JobDone, nil
}

// deploy runs the deploy after the tags moved, then waits for every
// container of the services in want to run its image (and, for services
// that ran before, to be healthy). On failure it restores: the tags point
// to the images the services ran, the stack is deployed again and waited
// for, then each tag goes back to exactly what it was before the job. The
// job is rolled-back only when all of that worked; otherwise it is failed
// and the error says what is left to do. When the deploy was refused before
// it started, only the tags go back.
func (u *Updater) deploy(ctx context.Context, j *JobHandle, api docker.API, stack string, moves []tagMove,
	want map[string]string, running map[string]bool, redeploy RedeployFunc, isRollback bool) (JobStatus, error) {
	// An update downloads first (stage 1 of 3); a rollback has the images.
	stage, stages := 2, 3
	if isRollback {
		stage, stages = 1, 2
	}
	j.Stage(stage, stages, "Deploying the stack")
	j.Log(LevelInfo, "Deploying %s without pull", stack)
	dctx := context.WithoutCancel(ctx) // the redeploy bounds itself (deploy timeout)
	err := redeploy(dctx, jobWriter(j))
	if err != nil {
		err = fmt.Errorf("deploy: %w", err)
	} else {
		j.Stage(stage+1, stages, "Checking that the services run")
		err = u.waitServices(ctx, j, api, stack, want, running)
	}
	if err == nil {
		return JobDone, nil
	}
	j.Log(LevelError, "%s", err)
	if errors.Is(err, ErrDeployRefused) {
		// The containers still run what they ran: only the tags moved.
		j.Stage(stages, stages, "Putting the image tags back")
		status := JobFailed
		for i := len(moves) - 1; i >= 0; i-- {
			status, err = u.undoTag(ctx, j, api, planEntry{Ref: moves[i].ref, Before: moves[i].before, After: moves[i].to}, status, err)
		}
		return status, err
	}
	what := "the update"
	if isRollback {
		what = "the rollback"
	}
	j.Log(LevelInfo, "Undoing %s: the tags go back and the stack is deployed again", what)
	j.Stage(stages, stages, "Putting the previous version back")

	var problems []string
	uctx, cancel := detached(ctx, undoTimeout)
	for i := len(moves) - 1; i >= 0; i-- {
		m := moves[i]
		if rerr := restoreTag(uctx, api, m.ref, m.run, m.to); rerr != nil {
			if !errors.Is(rerr, errTagChanged) {
				u.leaveOpen(j)
			}
			problems = append(problems, fmt.Sprintf("putting %s back failed: %v", m.ref, rerr))
		}
	}
	cancel()
	if derr := redeploy(dctx, jobWriter(j)); derr != nil {
		problems = append(problems, fmt.Sprintf("deploying the previous images again failed: %v", derr))
	} else {
		back := map[string]string{}
		for svc, id := range want {
			for _, m := range moves {
				if m.to == id {
					back[svc] = m.run
				}
			}
		}
		if werr := u.waitServices(ctx, j, api, stack, back, running); werr != nil {
			problems = append(problems, fmt.Sprintf("the previous images do not run properly: %v", werr))
		}
	}
	uctx, cancel = detached(ctx, undoTimeout)
	for _, m := range moves {
		if m.before == m.run {
			continue
		}
		if rerr := restoreTag(uctx, api, m.ref, m.before, m.run); rerr != nil {
			if !errors.Is(rerr, errTagChanged) {
				u.leaveOpen(j)
			}
			problems = append(problems, fmt.Sprintf("putting %s back failed: %v", m.ref, rerr))
		}
	}
	cancel()
	if len(problems) > 0 {
		for _, p := range problems {
			j.Log(LevelError, "%s", p)
		}
		return JobFailed, fmt.Errorf("%w; restoring the stack did not fully work (%s): check the stack and deploy it again",
			err, strings.Join(problems, "; "))
	}
	return JobRolledBack, fmt.Errorf("%w; the previous images were deployed again", err)
}

// waitServices waits (in parallel, detached from the job's deadline) for
// every container of the services in want to run that image; containers
// of services that ran before must also be healthy.
func (u *Updater) waitServices(ctx context.Context, j *JobHandle, api docker.API, stack string, want map[string]string, running map[string]bool) error {
	if len(want) == 0 {
		return nil
	}
	opts := u.waitOptions()
	ctx, cancel := detached(ctx, opts.Timeout+verifyMargin)
	defer cancel()
	services, _, err := stackServices(ctx, api, stack)
	if err != nil {
		return err
	}
	j.Log(LevelInfo, "Waiting up to %s for the updated services to run and be healthy", opts.Timeout)
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	for _, name := range sortedKeys(want) {
		svc := services[name]
		if svc == nil {
			if running[name] {
				mu.Lock()
				errs = append(errs, fmt.Errorf("service %s has no container after the deploy", name))
				mu.Unlock()
			}
			continue
		}
		for _, id := range svc.containers {
			wg.Go(func() {
				if err := waitContainer(ctx, api, id, want[name], opts, running[name]); err != nil {
					mu.Lock()
					errs = append(errs, fmt.Errorf("service %s: %w", name, err))
					mu.Unlock()
				}
			})
		}
	}
	wg.Wait()
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	j.Log(LevelInfo, "Every updated service runs the new image")
	return nil
}

// waitContainer checks container id runs imageID and, when its service ran
// before the update, waits for it to be healthy. A one-shot container
// (restart policy "no") that exited 0 counts as healthy.
func waitContainer(ctx context.Context, api docker.API, id, imageID string, opts docker.WaitOptions, wasRunning bool) error {
	d, err := api.InspectContainer(ctx, id)
	if err != nil {
		return err
	}
	name := strings.TrimPrefix(d.Summary.Name, "/")
	if d.Summary.ImageID != imageID {
		return fmt.Errorf("%s runs %s, not %s", name, shortDigest(d.Summary.ImageID), shortDigest(imageID))
	}
	if !wasRunning {
		return nil // the user had stopped it: only its image matters
	}
	err = docker.WaitHealthy(ctx, api, id, opts)
	var ue *docker.UnhealthyError
	if errors.As(err, &ue) {
		if d2, ierr := api.InspectContainer(ctx, id); ierr == nil && d2.State.Status == "exited" && d2.State.ExitCode == 0 {
			if req, rerr := api.CreateRequestOf(ctx, id); rerr == nil && (req.Host == nil ||
				req.Host.RestartPolicy.Name == "" || req.Host.RestartPolicy.Name == "no") {
				return nil
			}
		}
	}
	return err
}

// jobWriter logs compose output lines as job steps.
func jobWriter(j *JobHandle) stacks.LineWriter {
	return stacks.LineWriterFunc(func(l stacks.Line) error {
		if l.Type == stacks.LineOutput && strings.TrimSpace(l.Text) != "" {
			j.Log(LevelInfo, "%s", l.Text)
		}
		return nil
	})
}

// sortedKeys returns a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
