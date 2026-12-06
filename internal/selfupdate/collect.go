package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Collect timings; tests shorten them.
var (
	collectFast    = 30 * time.Second // between two looks right after a start or an update
	collectFastFor = 10 * time.Minute // how long collectFast applies
	collectSlow    = time.Hour        // afterwards
)

// engineCallTimeout bounds each engine call of finishing an update, so a
// call that never answers cannot stop the clean-up after it.
const engineCallTimeout = 2 * time.Minute

// helperGrace is how long an exited helper whose job this server does not
// own is left alone (another BoxShip on the same engine collects its
// own within a minute).
const helperGrace = 10 * time.Minute

// noResultAfter is added to the health wait: a handed-over server job
// that old without a helper failed.
const noResultAfter = 15 * time.Minute

// Collect finishes handed-over jobs from exited helpers: at start, every
// 30 s for 10 minutes (again after each server update), then hourly,
// until ctx ends.
func (o *Orchestrator) Collect(ctx context.Context) {
	fastUntil := o.cfg.Now().Add(collectFastFor)
	for {
		o.collectOnce(ctx)
		wait := collectSlow
		if o.cfg.Now().Before(fastUntil) {
			wait = collectFast
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-o.kick:
			t.Stop()
			fastUntil = o.cfg.Now().Add(collectFastFor)
		case <-t.C:
		}
	}
}

// kickCollect asks Collect to look again now and often for a while.
func (o *Orchestrator) kickCollect() {
	select {
	case o.kick <- struct{}{}:
	default:
	}
}

// collectOnce looks at the updater helpers once: on the local host it
// finishes the handed-over server jobs from their exited helpers; on every
// online host it removes exited helpers whose job is over (or unknown)
// after helperGrace; and it fails handed-over server jobs whose helper
// left no result.
func (o *Orchestrator) collectOnce(ctx context.Context) {
	if o.cfg.Jobs == nil || o.cfg.Hosts == nil {
		return
	}
	handed := map[string]updates.Job{}
	if jobs, err := o.cfg.Jobs.HandedOverJobs(ctx); err != nil {
		o.cfg.Logger.Error("list handed-over update jobs", "err", err)
	} else {
		for _, j := range jobs {
			if j.Kind == updates.JobServer && j.HostID == hosts.LocalID {
				handed[j.ID] = j
			}
		}
	}
	for _, h := range o.cfg.Hosts.List(ctx) {
		if h.Status != hosts.Online {
			continue
		}
		_, api, err := o.cfg.Hosts.Get(ctx, h.ID)
		if err != nil {
			continue
		}
		o.collectHost(ctx, h.ID, api, handed)
	}
	for _, j := range handed {
		if o.cfg.Now().Sub(j.StartedAt) <= o.helperTimeout()+noResultAfter {
			continue
		}
		text := "the updater left no result; check the BoxShip container"
		if _, a, err := o.loadHandOver(j.ID); err == nil {
			if _, api, gerr := o.cfg.Hosts.Get(ctx, hosts.LocalID); gerr == nil {
				text += ensureTag(ctx, api, a)
			}
		}
		o.complete(j.ID, updates.JobFailed, text)
		o.dropHandOver(j.ID)
	}
}

// collectHost handles the updater helpers on one host. Jobs it finishes
// are taken out of handed.
func (o *Orchestrator) collectHost(ctx context.Context, hostID string, api docker.API, handed map[string]updates.Job) {
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return
	}
	for _, c := range list {
		if c.Labels[docker.HelperLabel] != HelperLabelValue {
			continue
		}
		jobID := c.Labels[LabelJob]
		if c.State == "running" || c.State == "restarting" || c.State == "paused" {
			if hostID == hosts.LocalID {
				delete(handed, jobID) // its result is not due yet
			}
			continue // still working: never touched
		}
		if j, ok := handed[jobID]; ok && hostID == hosts.LocalID && c.State != "created" {
			// Only the helper recorded for this job is trusted.
			if rec, a, err := o.loadHandOver(jobID); err == nil && rec.Helper == c.ID {
				o.finishServerJob(ctx, api, c, j, a)
				delete(handed, jobID)
			}
			continue
		}
		if validate.JobID(jobID) && o.jobOpen(ctx, jobID) {
			continue // its job (an agent update) reads the result itself
		}
		if !c.Created.IsZero() && o.cfg.Now().Sub(c.Created) < helperGrace {
			continue
		}
		o.cfg.Logger.Info("removing a finished updater container", "host", hostID, "container", c.Name, "job", jobID)
		if err := api.RemoveContainer(ctx, c.ID, true, false); err != nil && !errors.Is(err, docker.ErrNotFound) {
			o.cfg.Logger.Warn("remove updater container", "host", hostID, "container", c.Name, "err", err)
		}
	}
}

// jobOpen reports whether the job is running or handed over.
func (o *Orchestrator) jobOpen(ctx context.Context, id string) bool {
	j, err := o.cfg.Jobs.Get(ctx, id)
	return err == nil && (j.Status == updates.JobRunning || j.Status == updates.JobHandedOver)
}

// finishServerJob reads an exited server helper's result, finishes its
// job, records the rollback on success and removes the helper (and then
// the previous image, when it is not kept).
// a are the helper's arguments from the server's own record.
func (o *Orchestrator) finishServerJob(ctx context.Context, api docker.API, c docker.ContainerSummary, j updates.Job, a Args) {
	res, err := readResult(ctx, api, c.ID)
	if err == nil && (res.Job != j.ID || res.OldID != a.Target) {
		err = errors.New("the updater's result is for another update")
	}
	status, text := resultStatus(res, err)
	var prev *store.RollbackRow
	if status == updates.JobDone {
		digest := ""
		if m, merr := api.ImageMeta(ctx, a.NewImage); merr == nil {
			if ref, rerr := validate.UpdateRef(a.Ref); rerr == nil {
				digest = repoDigest(m.RepoDigests, ref.Name())
			}
		}
		prev = o.putRollback(ctx, hosts.LocalID, store.RollbackServer, a, digest)
		o.mu.Lock()
		o.offer = nil
		o.mu.Unlock()
	} else {
		text += ensureTag(ctx, api, a)
	}
	o.complete(j.ID, status, text)
	o.dropHandOver(j.ID)
	o.cfg.Logger.Info("BoxShip update finished", "job", j.ID, "status", status)
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), engineCallTimeout)
	err = api.RemoveContainer(rctx, c.ID, true, false)
	cancel()
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		o.cfg.Logger.Warn("remove updater container", "container", c.Name, "err", err)
	}
	if status == updates.JobDone {
		o.dropUnkept(ctx, api, hosts.LocalID, store.RollbackServer, prev)
	}
}

// readResult reads the Result line from a helper's log (stdout only, at
// most MaxResultLog bytes).
func readResult(ctx context.Context, api docker.API, id string) (Result, error) {
	rc, _, err := api.ContainerLogs(ctx, id, docker.LogOptions{Stdout: true, Tail: 200})
	if err != nil {
		return Result{}, fmt.Errorf("read the updater's log: %w", err)
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, 4*MaxResultLog))
	if err != nil {
		return Result{}, fmt.Errorf("read the updater's log: %w", err)
	}
	r, err := ParseResult(b)
	if err != nil {
		return Result{}, err
	}
	if err := checkResult(r); err != nil {
		return Result{}, err
	}
	return r, nil
}

// resultStatus maps a helper result to the job's final status and error.
func resultStatus(res Result, err error) (updates.JobStatus, string) {
	if err == nil {
		err = checkResult(res)
	}
	if err != nil {
		return updates.JobFailed, "the updater left no usable result (" + err.Error() + "); check the BoxShip container"
	}
	switch res.Outcome {
	case OutcomeUpdated:
		return updates.JobDone, ""
	case OutcomeRolledBack:
		return updates.JobRolledBack, "the new version was not healthy, so the previous one was restored: " + res.Error
	case OutcomeRefused:
		return updates.JobFailed, "the updater refused to start, nothing was changed: " + res.Error
	}
	text := "the update failed: " + res.Error
	if res.KeptAs != "" {
		text += "; the previous container is kept as " + res.KeptAs + " (start it with `docker start " + res.KeptAs + "`)"
	}
	return updates.JobFailed, text
}
