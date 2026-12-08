package server

// BoxShip updates (Milestone 6, area B3): the server's own version
// and agents. Every route is admin only (requireAdmin in
// routes_updates.go); the agent route resolves the host with hostFor
// first. Updates run as jobs: 202 {"jobId"}, then GET /api/updates/jobs/{id}.

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/selfupdate"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// selfUpdateState is the B3 area's state on the server (zero value ready).
type selfUpdateState struct{}

// Timeouts of the background work these handlers start.
const (
	selfUpdateCheckTimeout = 15 * time.Minute // a check and its background download
	selfUpdateJobTimeout   = 2 * time.Hour    // pulls on slow links plus the health waits
)

// selfUpdateUnavailable answers 503 when the BoxShip update parts are
// not wired (tests, or a server started without them).
func (s *server) selfUpdateUnavailable(w http.ResponseWriter, needJobs bool) bool {
	if s.SelfUpdate == nil || (needJobs && s.Jobs == nil) {
		writeError(w, http.StatusServiceUnavailable, "BoxShip updates are not available")
		return true
	}
	return false
}

// selfUpdateJobError answers a job that could not start: 409 when another
// update holds the lock.
func (s *server) selfUpdateJobError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, updates.ErrHostBusy), errors.Is(err, updates.ErrSelfUpdateBusy), errors.Is(err, updates.ErrUpdatesRunning):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.Logger.Error("start BoxShip update job", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

// runSelfUpdateJob runs fn for job j detached from the request, with
// Finish(failed) as the fallback (a second Finish is a no-op).
func (s *server) runSelfUpdateJob(r *http.Request, j *updates.JobHandle, fn func(ctx context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), selfUpdateJobTimeout)
		defer cancel()
		defer j.Finish(updates.JobFailed, errors.New("the update stopped unexpectedly"))
		if err := fn(ctx); err != nil {
			s.Logger.Info("BoxShip update", "job", j.ID(), "err", err)
		}
	}()
}

// handleSystemUpdateStatus is GET /api/system/update.
func (s *server) handleSystemUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if s.selfUpdateUnavailable(w, false) {
		return
	}
	writeJSON(w, http.StatusOK, s.SelfUpdate.Status(r.Context()))
}

// selfUpdateCheckWait is how long POST /api/system/update/check waits for
// the registry's answer before it replies "checking".
var selfUpdateCheckWait = 20 * time.Second

// handleSystemUpdateCheck is POST /api/system/update/check: checks BoxShip's
// own image now (and downloads a newer one when that setting is on). It
// waits for the registry's answer, so the GET /api/system/update that
// follows shows it: 200 {status:"checked"}, or {status:"failed", error}
// when the check gave no answer. 202 {status:"checking"} when the answer
// takes longer than selfUpdateCheckWait. The download goes on afterwards.
func (s *server) handleSystemUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if s.selfUpdateUnavailable(w, false) {
		return
	}
	if !decodeOptionalJSON(w, r, maxSmallBody, &struct{}{}) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), selfUpdateCheckTimeout)
	run := s.SelfUpdate.StartCheck(ctx, func(err error) {
		cancel()
		if err != nil {
			s.Logger.Info("check for a new BoxShip version", "err", err)
		}
	})
	wait := time.NewTimer(selfUpdateCheckWait)
	defer wait.Stop()
	select {
	case <-run.Answered():
		if err := run.Err(); err != nil {
			writeJSON(w, http.StatusOK, map[string]string{"status": "failed", "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "checked"})
	case <-wait.C:
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "checking"})
	case <-r.Context().Done():
	}
}

// handleSystemUpdate is POST /api/system/update ({digest, backup?}): the server
// updates itself to the offered version and restarts. 202 {jobId}; 409
// when it is not possible here, the digest is not the one on offer, or
// other updates run.
func (s *server) handleSystemUpdate(w http.ResponseWriter, r *http.Request) {
	if s.selfUpdateUnavailable(w, true) {
		return
	}
	var body struct {
		Digest string `json:"digest"`
		// Backup: back the database up first; missing = true (older clients).
		Backup *bool `json:"backup,omitempty"`
	}
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	if !validate.Digest(body.Digest) {
		writeFieldError(w, "digest", "invalid digest")
		return
	}
	opts := selfupdate.ServerUpdateOptions{SkipBackup: body.Backup != nil && !*body.Backup}
	u, _ := currentUser(r.Context())
	if err := s.SelfUpdate.CheckServerUpdate(r.Context(), body.Digest); err != nil {
		if errors.Is(err, selfupdate.ErrNotSupported) || errors.Is(err, selfupdate.ErrNotOffered) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.Logger.Error("check BoxShip update", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	j, err := s.Jobs.Start(r.Context(), updates.JobServer, hosts.LocalID, "boxship", u.ID)
	if err != nil {
		s.selfUpdateJobError(w, err)
		return
	}
	o, digest := s.SelfUpdate, body.Digest
	s.runSelfUpdateJob(r, j, func(ctx context.Context) error { return o.UpdateServerWith(ctx, j, digest, opts) })
	writeJSON(w, http.StatusAccepted, map[string]string{"jobId": j.ID()})
}

// handleAgentUpdate is POST /api/hosts/{hostID}/agent/update ({digest?}):
// updates that host's agent (default: to the version its row shows,
// normally the server's own image). 202 {jobId}.
func (s *server) handleAgentUpdate(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	if s.selfUpdateUnavailable(w, true) {
		return
	}
	if h.Kind != hosts.KindAgent {
		writeError(w, http.StatusBadRequest, "this host has no agent: update the server instead")
		return
	}
	var body struct {
		Digest string `json:"digest,omitempty"`
	}
	if !decodeOptionalJSON(w, r, maxSmallBody, &body) {
		return
	}
	if body.Digest != "" && !validate.Digest(body.Digest) {
		writeFieldError(w, "digest", "invalid digest")
		return
	}
	u, _ := currentUser(r.Context())
	j, err := s.Jobs.Start(r.Context(), updates.JobAgent, h.ID, "boxship", u.ID)
	if err != nil {
		s.selfUpdateJobError(w, err)
		return
	}
	o, hostID, digest := s.SelfUpdate, h.ID, body.Digest
	s.runSelfUpdateJob(r, j, func(ctx context.Context) error { return o.UpdateAgent(ctx, j, hostID, digest) })
	writeJSON(w, http.StatusAccepted, map[string]string{"jobId": j.ID()})
}

// handleAgentsUpdate is POST /api/agents/update: every online agent whose
// image differs from its target, one at a time, stopping at the first
// failure. 202 {jobId}.
func (s *server) handleAgentsUpdate(w http.ResponseWriter, r *http.Request) {
	if s.selfUpdateUnavailable(w, true) {
		return
	}
	if !decodeOptionalJSON(w, r, maxSmallBody, &struct{}{}) {
		return
	}
	u, _ := currentUser(r.Context())
	j, err := s.Jobs.Start(r.Context(), updates.JobAgentsAll, "", "boxship", u.ID)
	if err != nil {
		s.selfUpdateJobError(w, err)
		return
	}
	o := s.SelfUpdate
	s.runSelfUpdateJob(r, j, func(ctx context.Context) error { return o.UpdateAllAgents(ctx, j) })
	writeJSON(w, http.StatusAccepted, map[string]string{"jobId": j.ID()})
}

// handleBackupList is GET /api/system/backups (admins): the pre-update
// database backups, newest first.
func (s *server) handleBackupList(w http.ResponseWriter, r *http.Request) {
	if s.selfUpdateUnavailable(w, false) {
		return
	}
	list, err := s.SelfUpdate.Backups()
	if err != nil {
		s.Logger.Error("list database backups", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the backup folder")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleBackupDownload is GET /api/system/backups/{name} (admins): the
// file as a download. It holds the whole database (password hashes and
// sealed secrets; secret.key is not in it).
func (s *server) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	if s.selfUpdateUnavailable(w, false) {
		return
	}
	name := chi.URLParam(r, "name")
	f, info, err := s.SelfUpdate.OpenBackup(name)
	if errors.Is(err, selfupdate.ErrBackupNotFound) {
		writeError(w, http.StatusNotFound, "no such backup")
		return
	}
	if err != nil {
		s.Logger.Error("open database backup", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the backup")
		return
	}
	defer f.Close()
	u, _ := currentUser(r.Context())
	s.Logger.Info("database backup downloaded", "name", name, "user", u.Username)
	w.Header().Set("Content-Type", "application/vnd.sqlite3")
	// name is checked against ^backup-[A-Za-z0-9._-]+\.db$, so it needs no quoting.
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// handleBackupDelete is DELETE /api/system/backups/{name} (admins).
func (s *server) handleBackupDelete(w http.ResponseWriter, r *http.Request) {
	if s.selfUpdateUnavailable(w, false) {
		return
	}
	name := chi.URLParam(r, "name")
	err := s.SelfUpdate.DeleteBackup(name)
	if errors.Is(err, selfupdate.ErrBackupNotFound) {
		writeError(w, http.StatusNotFound, "no such backup")
		return
	}
	if err != nil {
		s.Logger.Error("delete database backup", "err", err)
		writeError(w, http.StatusInternalServerError, "could not delete the backup")
		return
	}
	u, _ := currentUser(r.Context())
	s.Logger.Info("database backup deleted", "name", name, "user", u.Username)
	w.WriteHeader(http.StatusNoContent)
}
