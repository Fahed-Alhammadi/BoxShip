package server

// Milestone 6, area B2: container and stack updates and rollbacks, update
// all, and the update jobs. Every route resolves the host with hostFor
// first (access, 404 "unknown host"); state-changing routes start a job
// and answer 202 {"jobId"}; the job runs detached from the request
// (context.WithoutCancel keeps the signed-in user for registry logins).

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// applyState is the B2 area's state on the server (zero value ready).
type applyState struct{}

const (
	updatesUnavailableMessage = "image updates are not available"
	stackUndeployedMessage    = "the stack has changes that are not deployed: deploy them first, then update"
	stackNeverDeployedMessage = "the stack was never deployed by BoxShip: deploy it first"
	jobStoppedMessage         = "the update stopped unexpectedly"
	defaultHostJobs           = 20
	maxHostJobs               = 100
)

// jobStarted is the 202 answer of every update and rollback.
type jobStarted struct {
	JobID string `json:"jobId"`
}

// updaterReady answers 503 when the update engine is not wired.
func (s *server) updaterReady(w http.ResponseWriter) bool {
	if s.Updater == nil || s.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, updatesUnavailableMessage)
		return false
	}
	return true
}

// writeUpdateError maps the update engine's errors to answers.
func (s *server) writeUpdateError(w http.ResponseWriter, err error, what string) {
	switch {
	case errors.Is(err, updates.ErrHostBusy), errors.Is(err, updates.ErrSelfUpdateBusy), errors.Is(err, updates.ErrUpdatesRunning),
		errors.Is(err, updates.ErrProtected), errors.Is(err, updates.ErrManagedStack), errors.Is(err, updates.ErrNotCheckable),
		errors.Is(err, updates.ErrNothingToUpdate), errors.Is(err, updates.ErrDigestChanged),
		errors.Is(err, updates.ErrChangedSinceUpdate), errors.Is(err, updates.ErrContainerBusy):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, updates.ErrNoRollback):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, updates.ErrImageGone):
		writeError(w, http.StatusGone, err.Error())
	case errors.Is(err, updates.ErrUnknownService):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, updates.ErrHostOffline):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, hosts.ErrUnknownHost):
		writeError(w, http.StatusNotFound, "unknown host")
	default:
		writeDockerError(w, err, what)
	}
}

// runUpdateJob runs fn as job j, detached from the request, then calls
// release (if any). A job that fn did not finish ends as failed.
func (s *server) runUpdateJob(r *http.Request, j *updates.JobHandle, release func(), fn func(ctx context.Context)) {
	s.runJob(context.WithoutCancel(r.Context()), j, release, fn)
}

// authFor is the registry login lookup of a job on hostID (the signed-in
// user travels in the job's context).
func (s *server) authFor(hostID string) func(ctx context.Context, ref string) (string, error) {
	return func(ctx context.Context, ref string) (string, error) { return s.registryAuth(ctx, hostID, ref) }
}

// handleContainerUpdate is POST /api/hosts/{hostID}/containers/{id}/update
// {digest, force?} → 202 {jobId}.
func (s *server) handleContainerUpdate(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok || !s.updaterReady(w) {
		return
	}
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Digest string `json:"digest"`
		Force  bool   `json:"force"`
	}
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	if !validate.Digest(body.Digest) {
		writeError(w, http.StatusBadRequest, "invalid digest")
		return
	}
	ctx := r.Context()
	t, err := s.Updater.CheckContainer(ctx, h.ID, id)
	if err != nil {
		s.writeUpdateError(w, err, "container")
		return
	}
	unlock, ok := lockRecreate(h.ID + "/" + t.ID)
	if !ok {
		writeError(w, http.StatusConflict, updates.ErrContainerBusy.Error())
		return
	}
	u, _ := currentUser(ctx)
	j, err := s.Jobs.Start(ctx, updates.JobContainer, h.ID, t.Name, u.ID)
	if err != nil {
		unlock()
		s.writeUpdateError(w, err, "container")
		return
	}
	req := updates.ContainerRequest{HostID: h.ID, Container: t.ID, Digest: body.Digest, Force: body.Force, User: u,
		RegistryAuth: s.authFor(h.ID)}
	s.runUpdateJob(r, j, unlock, func(ctx context.Context) { _ = s.Updater.UpdateContainer(ctx, j, req) })
	writeJSON(w, http.StatusAccepted, jobStarted{JobID: j.ID()})
}

// handleContainerRollback is POST /api/hosts/{hostID}/containers/{id}/rollback.
func (s *server) handleContainerRollback(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok || !s.updaterReady(w) {
		return
	}
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	t, _, err := s.Updater.ContainerRollback(ctx, h.ID, id)
	if err != nil {
		s.writeUpdateError(w, err, "container")
		return
	}
	unlock, ok := lockRecreate(h.ID + "/" + t.ID)
	if !ok {
		writeError(w, http.StatusConflict, updates.ErrContainerBusy.Error())
		return
	}
	u, _ := currentUser(ctx)
	j, err := s.Jobs.Start(ctx, updates.JobRollbackContainer, h.ID, t.Name, u.ID)
	if err != nil {
		unlock()
		s.writeUpdateError(w, err, "container")
		return
	}
	hostID, cid := h.ID, t.ID
	s.runUpdateJob(r, j, unlock, func(ctx context.Context) { _ = s.Updater.RollbackContainer(ctx, j, hostID, cid) })
	writeJSON(w, http.StatusAccepted, jobStarted{JobID: j.ID()})
}

// handleContainerRollbackForget is DELETE /api/hosts/{hostID}/containers/{id}/rollback:
// the kept previous image is untagged and its record deleted (204).
func (s *server) handleContainerRollbackForget(w http.ResponseWriter, r *http.Request) {
	h, api, ok := s.hostFor(w, r)
	if !ok || !s.updaterReady(w) {
		return
	}
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	if h.Status != hosts.Online || api == nil {
		s.writeUpdateError(w, updates.ErrHostOffline, "host")
		return
	}
	name := id
	d, err := api.InspectContainer(r.Context(), id)
	switch {
	case err == nil:
		if isProtectedContainer(r, api, protectedIDs(h), d.Summary.ID) {
			writeError(w, http.StatusConflict, updates.ErrProtected.Error())
			return
		}
		name = d.Summary.Name
	case !errors.Is(err, docker.ErrNotFound) || !validate.ContainerName(id):
		// A removed container's record can still be forgotten by name.
		writeDockerError(w, err, "container")
		return
	}
	if err := s.Updater.ForgetRollback(r.Context(), h.ID, store.RollbackContainer, trimSlash(name)); err != nil {
		s.writeUpdateError(w, err, "container")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// trimSlash drops the leading "/" of an engine container name.
func trimSlash(name string) string {
	if len(name) > 0 && name[0] == '/' {
		return name[1:]
	}
	return name
}

// stackUndeployed returns why row cannot be updated by redeploying it:
// it was never deployed, or its saved files differ from the last deploy
// (the redeploy would deploy them silently). "" when it can.
func (s *server) stackUndeployed(row store.StackRow) (string, error) {
	if row.DeployedHash == nil {
		return stackNeverDeployedMessage, nil
	}
	env, err := s.openStackEnv(row)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(row.DeployedHash, stacks.ContentHash(row.Compose, env)) {
		return stackUndeployedMessage, nil
	}
	return "", nil
}

// startStackUpdate is the common start of a stack update or rollback: the
// stack op (lock, BoxShip's own project, runner) and the undeployed
// changes check. On failure the answer is written.
func (s *server) startStackUpdate(w http.ResponseWriter, r *http.Request) (stackOp, bool) {
	op, ok := s.startStackOp(w, r, true, false)
	if !ok {
		return op, false
	}
	msg, err := s.stackUndeployed(op.row)
	if err != nil {
		op.release()
		s.writeStackError(w, err)
		return op, false
	}
	if msg != "" {
		op.release()
		writeError(w, http.StatusConflict, msg)
		return op, false
	}
	return op, true
}

// redeployNoPull is the redeploy of every stack update and rollback: it
// deploys op's saved stack again as u and must never pull, whatever the
// compose file's pull_policy says (the update has put the exact images in
// place; a pull would replace them). This is the one place that decides
// how; the deploy path's "never pull" mode plugs in here.
func (s *server) redeployNoPull(op stackOp, u store.User) updates.RedeployFunc {
	return func(ctx context.Context, out stacks.LineWriter) error {
		// --pull never: the exact images are already tagged.
		return s.redeployStackNoPull(ctx, op, u, out)
	}
}

// handleStackImageUpdate is POST /api/hosts/{hostID}/stacks/{name}/update
// {services?: {<service>: <digest>}} (default: every service with an
// update) → 202 {jobId}.
func (s *server) handleStackImageUpdate(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.hostFor(w, r); !ok || !s.updaterReady(w) {
		return
	}
	var body struct {
		Services map[string]string `json:"services"`
	}
	if !decodeOptionalJSON(w, r, maxSmallBody, &body) {
		return
	}
	if len(body.Services) > updates.MaxStackServices {
		writeError(w, http.StatusBadRequest, "too many services")
		return
	}
	for svc, digest := range body.Services {
		if !validate.ComposeServiceName(svc) {
			writeError(w, http.StatusBadRequest, "invalid service name")
			return
		}
		if !validate.Digest(digest) {
			writeError(w, http.StatusBadRequest, "invalid digest")
			return
		}
	}
	op, ok := s.startStackUpdate(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	u, _ := currentUser(ctx)
	j, err := s.Jobs.Start(ctx, updates.JobStack, op.h.ID, op.row.Name, u.ID)
	if err != nil {
		op.release()
		s.writeUpdateError(w, err, "stack")
		return
	}
	req := updates.StackRequest{HostID: op.h.ID, Stack: op.row.Name, Services: body.Services, User: u, RegistryAuth: s.authFor(op.h.ID)}
	redeploy := s.redeployNoPull(op, u)
	s.runUpdateJob(r, j, op.release, func(ctx context.Context) { _ = s.Updater.UpdateStack(ctx, j, req, redeploy) })
	writeJSON(w, http.StatusAccepted, jobStarted{JobID: j.ID()})
}

// handleStackRollback is POST /api/hosts/{hostID}/stacks/{name}/rollback.
func (s *server) handleStackRollback(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.hostFor(w, r); !ok || !s.updaterReady(w) {
		return
	}
	op, ok := s.startStackUpdate(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if _, err := s.Updater.StackRollbacks(ctx, op.h.ID, op.row.Name); err != nil {
		op.release()
		s.writeUpdateError(w, err, "stack")
		return
	}
	u, _ := currentUser(ctx)
	j, err := s.Jobs.Start(ctx, updates.JobRollbackStack, op.h.ID, op.row.Name, u.ID)
	if err != nil {
		op.release()
		s.writeUpdateError(w, err, "stack")
		return
	}
	hostID, name := op.h.ID, op.row.Name
	redeploy := s.redeployNoPull(op, u)
	s.runUpdateJob(r, j, op.release, func(ctx context.Context) { _ = s.Updater.RollbackStack(ctx, j, hostID, name, redeploy) })
	writeJSON(w, http.StatusAccepted, jobStarted{JobID: j.ID()})
}

// handleStackRollbackForget is DELETE /api/hosts/{hostID}/stacks/{name}/rollback.
func (s *server) handleStackRollbackForget(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok || !s.updaterReady(w) {
		return
	}
	row, ok := s.stackRow(w, r, h)
	if !ok {
		return
	}
	if err := s.Updater.ForgetRollback(r.Context(), h.ID, store.RollbackStack, row.Name); err != nil {
		s.writeUpdateError(w, err, "stack")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleHostUpdateAll is POST /api/hosts/{hostID}/updates/all → 202
// {jobId}: every container and stack with an update, one at a time,
// stopping at the first failure.
func (s *server) handleHostUpdateAll(w http.ResponseWriter, r *http.Request) {
	h, api, ok := s.hostFor(w, r)
	if !ok || !s.updaterReady(w) {
		return
	}
	if h.Status != hosts.Online || api == nil {
		s.writeUpdateError(w, updates.ErrHostOffline, "host")
		return
	}
	ctx := r.Context()
	u, _ := currentUser(ctx)
	j, err := s.Jobs.Start(ctx, updates.JobHostAll, h.ID, h.Name, u.ID)
	if err != nil {
		s.writeUpdateError(w, err, "host")
		return
	}
	req := updates.AllRequest{HostID: h.ID, User: u, RegistryAuth: s.authFor(h.ID), Stack: s.prepareStackUpdate(h.ID, u),
		LockContainer: func(hostID, containerID string) (func(), bool) { return lockRecreate(hostID + "/" + containerID) }}
	s.runUpdateJob(r, j, nil, func(ctx context.Context) { _ = s.Updater.UpdateAll(ctx, j, req) })
	writeJSON(w, http.StatusAccepted, jobStarted{JobID: j.ID()})
}

// prepareStackUpdate prepares one stack of an Update all outside a
// request: the stack's lock, an enabled runner, not BoxShip's own
// project, no undeployed changes. It returns the redeploy and the lock's
// release.
func (s *server) prepareStackUpdate(hostID string, u store.User) func(ctx context.Context, name string) (updates.RedeployFunc, func(), error) {
	return func(ctx context.Context, name string) (updates.RedeployFunc, func(), error) {
		h, api, err := s.Hosts.Get(ctx, hostID)
		if err != nil {
			return nil, nil, err
		}
		if h.Status != hosts.Online || api == nil {
			return nil, nil, updates.ErrHostOffline
		}
		row, err := s.Store.StackByName(ctx, hostID, name)
		if err != nil {
			return nil, nil, err
		}
		release, ok := s.tryLockStack(hostID, name)
		if !ok {
			return nil, nil, errors.New(stackBusyMessage)
		}
		fail := func(err error) (updates.RedeployFunc, func(), error) {
			release()
			return nil, nil, err
		}
		runner, info := s.runnerInfo(ctx, h)
		if !info.Enabled {
			return fail(errors.New(info.Reason))
		}
		list, err := api.ListContainers(ctx, true)
		if err != nil {
			return fail(err)
		}
		if ownProjects(h, list)[name] {
			return fail(errors.New(stackOwnProjectMessage))
		}
		msg, err := s.stackUndeployed(row)
		if err != nil {
			return fail(err)
		}
		if msg != "" {
			return fail(errors.New(msg))
		}
		op := stackOp{h: h, api: api, row: row, runner: runner, info: info, release: release}
		return s.redeployNoPull(op, u), release, nil
	}
}

// handleHostUpdateJobs is GET /api/hosts/{hostID}/updates/jobs?limit=20:
// the host's newest jobs, newest first (a JSON array of Job).
func (s *server) handleHostUpdateJobs(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok || !s.updaterReady(w) {
		return
	}
	limit := defaultHostJobs
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxHostJobs {
			writeError(w, http.StatusBadRequest, "limit must be 1-100")
			return
		}
		limit = n
	}
	jobs, err := s.Jobs.HostJobs(r.Context(), h.ID, limit)
	if err != nil {
		s.Logger.Error("host update jobs", "host", h.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	u, _ := currentUser(r.Context())
	out := make([]updates.Job, 0, len(jobs))
	for _, j := range jobs {
		if u.IsAdmin || !selfUpdateJob(j.Kind) {
			out = append(out, j)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// selfUpdateJob reports whether a job updates BoxShip itself (the server or
// its agents). Only admins can start those, and only admins see them.
func selfUpdateJob(k updates.JobKind) bool {
	return k == updates.JobServer || k == updates.JobAgent || k == updates.JobAgentsAll
}

// handleUpdateJob is GET /api/updates/jobs/{jobID}: admins, or a user who has
// access to the job's host now (else 404). Starting a job gives no lasting
// right to read it: a user whose grant was taken away loses its log too.
// Jobs that update BoxShip itself are for admins only.
func (s *server) handleUpdateJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "jobID")
	if !validate.JobID(id) {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	if s.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, updatesUnavailableMessage)
		return
	}
	ctx := r.Context()
	j, err := s.Jobs.Get(ctx, id)
	if errors.Is(err, updates.ErrJobNotFound) {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	if err != nil {
		s.Logger.Error("update job", "job", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	u, _ := currentUser(ctx)
	allowed := u.IsAdmin
	if !allowed && j.HostID != "" && !selfUpdateJob(j.Kind) {
		ok, err := s.canUseHost(ctx, u, j.HostID)
		if err != nil {
			s.Logger.Error("check host access", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		allowed = ok
	}
	if !allowed {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	writeJSON(w, http.StatusOK, j)
}
