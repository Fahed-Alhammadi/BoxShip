package server

// Automatic updates (1.2): an administrator chooses containers and BoxShip
// stacks that update as soon as a check finds a newer image. Everything
// else still waits for a click. The update itself is the Update all
// engine limited to the chosen items: pull by digest, recreate, verify,
// roll back when the new container does not run.

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

const (
	autoStackOnlyMessage = "this container belongs to a BoxShip stack: turn automatic updates on for the stack"
	autoPlanTimeout      = 2 * time.Minute
)

// autoKey identifies a chosen item of a host.
type autoKey struct{ kind, target string }

// autoChoices loads a host's automatic update choices by (kind, target).
func (s *server) autoChoices(ctx context.Context, hostID string) (map[autoKey]store.AutoRow, error) {
	rows, err := s.Store.Autos(ctx, hostID)
	if err != nil {
		return nil, err
	}
	out := make(map[autoKey]store.AutoRow, len(rows))
	for _, r := range rows {
		out[autoKey{r.Kind, r.Target}] = r
	}
	return out, nil
}

// attachAuto marks the containers whose updates are automatic: by
// container name, or by stack for the containers of a BoxShip stack.
func attachAuto(targets []updates.Target, choices map[autoKey]store.AutoRow) {
	for i := range targets {
		for k := range targets[i].Containers {
			c := &targets[i].Containers[k]
			row, ok := choices[autoKey{store.AutoContainer, c.Name}]
			if c.Managed {
				row, ok = choices[autoKey{store.AutoStack, c.Stack}]
			}
			if ok {
				c.Auto = true
				c.AutoFailedAt = row.FailedAt
			}
		}
	}
}

// handleUpdatesAuto is PUT /api/hosts/{hostID}/updates/auto
// {kind: "container"|"stack", target, enabled} (admin only) → 204.
func (s *server) handleUpdatesAuto(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok || !s.updaterReady(w) {
		return
	}
	var body struct {
		Kind    string `json:"kind"`
		Target  string `json:"target"`
		Enabled bool   `json:"enabled"`
	}
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	ctx := r.Context()
	switch body.Kind {
	case store.AutoContainer:
		if !validate.ContainerName(body.Target) {
			writeError(w, http.StatusBadRequest, "invalid container name")
			return
		}
		if body.Enabled {
			// The same refusals as a manual update: BoxShip's own
			// container, a stack's container, an image that cannot be updated.
			t, err := s.Updater.CheckContainer(ctx, h.ID, body.Target)
			if errors.Is(err, updates.ErrManagedStack) {
				writeError(w, http.StatusConflict, autoStackOnlyMessage)
				return
			}
			if err != nil {
				s.writeUpdateError(w, err, "container")
				return
			}
			body.Target = t.Name
		}
	case store.AutoStack:
		if !validate.StackName(body.Target) {
			writeError(w, http.StatusBadRequest, "invalid stack name")
			return
		}
		if body.Enabled {
			_, err := s.Store.StackByName(ctx, h.ID, body.Target)
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusNotFound, "stack not found")
				return
			}
			if err != nil {
				s.writeStackError(w, err)
				return
			}
		}
	default:
		writeError(w, http.StatusBadRequest, "kind must be container or stack")
		return
	}
	var err error
	if body.Enabled {
		u, _ := currentUser(ctx)
		err = s.Store.SetAuto(ctx, h.ID, body.Kind, body.Target, u.ID)
	} else {
		err = s.Store.ClearAuto(ctx, h.ID, body.Kind, body.Target)
	}
	switch {
	case errors.Is(err, store.ErrTooManyAuto):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		s.Logger.Error("set automatic update", "host", h.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if body.Enabled {
		// Do not wait for the next scheduled check when an update is
		// already known.
		go s.runAutoUpdates(h.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// forgetStackAuto drops a removed stack's automatic update choice, so a
// later stack of the same name does not inherit it.
func (s *server) forgetStackAuto(ctx context.Context, op stackOp) {
	if err := s.Store.ClearAuto(ctx, op.h.ID, store.AutoStack, op.row.Name); err != nil {
		s.Logger.Warn("forget automatic update", "stack", op.row.Name, "err", err)
	}
}

// onChecksForAuto is the checker's result hook: it must not block.
func (s *server) onChecksForAuto(hostID string, checks []updates.Check) {
	for _, c := range checks {
		if c.Status.HasUpdate() {
			go s.runAutoUpdates(hostID)
			return
		}
	}
}

// runAutoUpdates updates the chosen containers and stacks of hostID that
// have a newer image, as one job. It does nothing when nothing is chosen
// or due, when another job runs on the host (the next check tries again),
// or for a version whose automatic update already failed.
func (s *server) runAutoUpdates(hostID string) {
	if s.Updater == nil || s.Jobs == nil || s.Store == nil {
		return
	}
	defer func() {
		if p := recover(); p != nil {
			s.Logger.Error("automatic update panicked", "host", hostID, "panic", p)
		}
	}()
	// Automatic updates run as nobody: no account, not an administrator,
	// so pulls use shared registry logins only.
	nobody := store.User{}
	ctx := context.WithValue(context.Background(), userKey, nobody)

	pctx, cancel := context.WithTimeout(ctx, autoPlanTimeout)
	defer cancel()
	choices, err := s.autoChoices(pctx, hostID)
	if err != nil {
		s.Logger.Error("automatic updates", "host", hostID, "err", err)
		return
	}
	if len(choices) == 0 {
		return
	}
	h, api, err := s.Hosts.Get(pctx, hostID)
	if err != nil || h.Status != hosts.Online || api == nil {
		return
	}
	due := func(it updates.AllItem) bool {
		kind := store.AutoContainer
		if it.Kind == updates.JobStack {
			kind = store.AutoStack
		}
		row, ok := choices[autoKey{kind, it.Target}]
		return ok && (row.FailedKey == "" || row.FailedKey != it.Digest)
	}
	plan, err := s.Updater.PlanAll(pctx, hostID)
	if err != nil {
		s.Logger.Warn("automatic updates: plan", "host", hostID, "err", err)
		return
	}
	n := 0
	for _, it := range plan.Items {
		if due(it) {
			n++
		}
	}
	if n == 0 {
		return
	}
	// More than a job may hold still starts one: it fails at once and its
	// error in the host's job history says why.
	j, err := s.Jobs.Start(ctx, updates.JobHostAll, hostID, h.Name, 0)
	if err != nil {
		if !errors.Is(err, updates.ErrHostBusy) && !errors.Is(err, updates.ErrSelfUpdateBusy) {
			s.Logger.Warn("automatic updates: start", "host", hostID, "err", err)
		}
		return
	}
	s.Logger.Info("automatic update started", "host", hostID, "items", n, "job", j.ID())
	// Items that never started (something else was busy) are tried again
	// by the next check: the result mail leaves them out.
	var skippedMu sync.Mutex
	skipped := map[string]bool{}
	req := updates.AllRequest{
		HostID: hostID, User: nobody, RegistryAuth: s.authFor(hostID), Stack: s.prepareStackUpdate(hostID, nobody),
		LockContainer: func(hostID, containerID string) (func(), bool) { return lockRecreate(hostID + "/" + containerID) },
		Only:          due,
		KeepGoing:     true,
		Intro:         "Automatic update: a newer image was found for items set to update automatically",
		Done: func(it updates.AllItem, _ updates.JobStatus, err error) {
			kind, key := store.AutoContainer, ""
			if it.Kind == updates.JobStack {
				kind = store.AutoStack
			}
			if updates.NotTried(err) {
				skippedMu.Lock()
				skipped[string(it.Kind)+"/"+it.Target] = true
				skippedMu.Unlock()
				return // busy or not ready: the next check tries this image again
			}
			if err != nil {
				key = it.Digest
			}
			if serr := s.Store.AutoFailed(context.Background(), hostID, kind, it.Target, key, s.now()); serr != nil {
				s.Logger.Warn("automatic updates: remember result", "host", hostID, "err", serr)
			}
		},
	}
	s.runJob(ctx, j, nil, func(ctx context.Context) { _ = s.Updater.UpdateAll(ctx, j, req) })
	go func() {
		<-j.Done()
		skippedMu.Lock()
		defer skippedMu.Unlock()
		s.mailAutoUpdateResult(h, j.Snapshot(), skipped)
	}()
}

// runJob runs fn as job j on its own goroutine, then calls release (if
// any). A job that fn did not finish ends as failed.
func (s *server) runJob(ctx context.Context, j *updates.JobHandle, release func(), fn func(ctx context.Context)) {
	go func() {
		defer j.Finish(updates.JobFailed, errors.New(jobStoppedMessage))
		if release != nil {
			// Freed when the job ends (before it shows as done), or when this
			// goroutine returns without ending it (a hand-over).
			once := sync.OnceFunc(release)
			j.OnEnd(once)
			defer once()
		}
		defer func() {
			if p := recover(); p != nil {
				s.Logger.Error("update job panicked", "job", j.ID(), "panic", p)
			}
		}()
		fn(ctx)
	}()
}
