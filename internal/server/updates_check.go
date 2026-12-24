package server

// Image update status, checks and ignores (Milestone 6, area B1), and the
// checker's registry logins.

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

// updatesUnavailable answers when the checker is not wired (tests).
const updatesUnavailable = "image updates are not available"

// CheckerLogins returns the checker's login lookup (updates.Config.Logins):
// the saved login of a registry, opened with box. Owner decision 5
// (stricter since 1.15): unshared (admin-only) logins only for the local
// host; agent hosts get shared logins only, also for the Docker Hub requests
// the server makes on their behalf (an unshared one answers
// updates.ErrSharedLoginNeeded, so a refusal says why). An unusable login
// is logged once and the check goes anonymous. Nothing here logs a user
// name or password.
func CheckerLogins(st *store.Store, box *secret.Box, logger *slog.Logger) updates.LoginsFunc {
	if logger == nil {
		logger = slog.Default()
	}
	var mu sync.Mutex
	warned := map[int64]bool{}
	warnOnce := func(row store.RegistryRow, why string) {
		mu.Lock()
		first := !warned[row.ID]
		warned[row.ID] = true
		mu.Unlock()
		if first {
			logger.Warn("update check: registry credential unusable, checking anonymously",
				"registry", row.ID, "address", row.Address, "err", why)
		}
	}
	return func(ctx context.Context, registry, hostID string) (*stacks.Auth, error) {
		if st == nil {
			return nil, nil
		}
		row, err := st.RegistryByAddress(ctx, registry)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !row.Shared && hostID != hosts.LocalID {
			return nil, updates.ErrSharedLoginNeeded
		}
		if box == nil {
			warnOnce(row, errNoSecrets.Error())
			return nil, nil
		}
		if len(row.Secret) == 0 {
			warnOnce(row, "no password saved")
			return nil, nil
		}
		pass, err := box.Open(row.Secret, registryAAD(row.ID, row.Address, row.Username))
		if err != nil {
			warnOnce(row, "the saved password does not open")
			return nil, nil
		}
		return &stacks.Auth{Username: row.Username, Password: string(pass)}, nil
	}
}

// writeTooSoon answers 429 with Retry-After for updates.ErrTooSoon.
func writeTooSoon(w http.ResponseWriter, err error) {
	wait := time.Minute
	var ts *updates.TooSoonError
	if errors.As(err, &ts) {
		wait = ts.RetryAfter
	}
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	writeError(w, http.StatusTooManyRequests, "checked a moment ago; try again shortly")
}

// handleUpdatesSummary is GET /api/updates/summary (session; only the
// hosts the caller may use; one access query, no engine call).
func (s *server) handleUpdatesSummary(w http.ResponseWriter, r *http.Request) {
	if s.Updates == nil {
		writeError(w, http.StatusServiceUnavailable, updatesUnavailable)
		return
	}
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "not signed in")
		return
	}
	var ids []string
	if u.IsAdmin {
		rows, err := s.Store.ListHosts(r.Context())
		if err != nil {
			s.Logger.Error("list hosts", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		for _, h := range rows {
			ids = append(ids, h.ID)
		}
	} else {
		var err error
		if ids, err = s.Store.AccessibleHostIDs(r.Context(), u.ID); err != nil {
			s.Logger.Error("check host access", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
	}
	set := s.settings()
	sum := updates.Summary{
		Enabled: set.UpdatesCheckEnabled, IntervalHours: set.UpdatesCheckHours,
		Hosts:   s.Updates.Summary(ids),
		BoxShip: updates.BoxShipSummary{Current: version.Version},
	}
	for _, h := range sum.Hosts {
		sum.Total += h.Available
	}
	// A newer BoxShip is admin business (only admins can update it).
	if u.IsAdmin && s.SelfUpdate != nil {
		if v := s.SelfUpdate.AvailableVersion(); v != "" {
			sum.BoxShip.Available = &updates.AvailableSummary{Version: v}
		}
	}
	writeJSON(w, http.StatusOK, sum)
}

// handleUpdatesCheckAll is POST /api/updates/check (admin): every online
// host is checked in the background; 202.
func (s *server) handleUpdatesCheckAll(w http.ResponseWriter, r *http.Request) {
	if s.Updates == nil {
		writeError(w, http.StatusServiceUnavailable, updatesUnavailable)
		return
	}
	if err := s.Updates.StartCheckAll(r.Context()); err != nil {
		if errors.Is(err, updates.ErrTooSoon) {
			writeTooSoon(w, err)
			return
		}
		s.Logger.Error("start update check", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
}

// handleHostUpdates is GET /api/hosts/{hostID}/updates: the host's results
// joined with its containers, the rollbacks kept for them, and BoxShip's
// own containers marked protected.
func (s *server) handleHostUpdates(w http.ResponseWriter, r *http.Request) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	if s.Updates == nil {
		writeError(w, http.StatusServiceUnavailable, updatesUnavailable)
		return
	}
	hu, err := s.Updates.HostUpdates(r.Context(), h, api)
	if err != nil {
		s.Logger.Error("host updates", "host", h.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	rbs, err := s.Store.Rollbacks(r.Context(), h.ID)
	if err != nil {
		s.Logger.Error("rollbacks", "host", h.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	keep := s.settings().UpdatesKeepRollback()
	hu.StackRollbacks = updates.StackRollbackOffers(hu.Targets, rbs, keep)
	attachRollbacks(hu.Targets, updates.LastRollbacks(rbs), keep)
	choices, err := s.autoChoices(r.Context(), h.ID)
	if err != nil {
		s.Logger.Error("automatic updates", "host", h.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	attachAuto(hu.Targets, choices)
	writeJSON(w, http.StatusOK, hu)
}

// attachRollbacks gives each target the rollback kept for one of its
// containers (by container name, or stack and service), when the
// container still runs the image the update installed.
func attachRollbacks(targets []updates.Target, rbs []store.RollbackRow, keep time.Duration) {
	for i := range targets {
		t := &targets[i]
		for _, rb := range rbs {
			if rb.NewImageID != t.ImageID {
				continue
			}
			match := false
			for _, c := range t.Containers {
				switch rb.Kind {
				case store.RollbackContainer:
					match = match || c.Name == rb.Target
				case store.RollbackStack:
					match = match || (c.Managed && c.Stack == rb.Target && c.Service == rb.Service)
				}
			}
			if match {
				t.Rollback = &updates.Rollback{
					ID: rb.ID, OldImageID: rb.OldImageID, NewImageID: rb.NewImageID, Tag: rb.RollbackTag,
					At: rb.CreatedAt, Expires: rb.CreatedAt.Add(keep),
				}
				break
			}
		}
	}
}

// handleHostUpdatesCheck is POST /api/hosts/{hostID}/updates/check: the
// host is checked in the background; 202, 429 with Retry-After within a
// minute of its last check, 409 when it is not online.
func (s *server) handleHostUpdatesCheck(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	if s.Updates == nil {
		writeError(w, http.StatusServiceUnavailable, updatesUnavailable)
		return
	}
	switch err := s.Updates.StartCheckHost(r.Context(), h.ID); {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
	case errors.Is(err, updates.ErrTooSoon):
		writeTooSoon(w, err)
	case errors.Is(err, updates.ErrHostOffline):
		writeError(w, http.StatusConflict, "the host is not online")
	default:
		s.Logger.Error("start update check", "host", h.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

// checkImageBody is the body of POST /api/hosts/{hostID}/updates/check-image.
type checkImageBody struct {
	ImageRef string `json:"imageRef"`
}

// handleHostUpdatesCheckImage is POST
// /api/hosts/{hostID}/updates/check-image {imageRef}: Check now for one
// image reference of the host (the containers using it). It answers when
// the check is done: 204; 404 when no container of the host uses it; 429
// with Retry-After within 10 s of its last check; 409 when the host is not
// online.
func (s *server) handleHostUpdatesCheckImage(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	if s.Updates == nil {
		writeError(w, http.StatusServiceUnavailable, updatesUnavailable)
		return
	}
	var b checkImageBody
	if !decodeJSON(w, r, maxSmallBody, &b) {
		return
	}
	named, err := validate.UpdateRef(b.ImageRef)
	if err != nil {
		writeFieldError(w, "imageRef", "invalid image reference")
		return
	}
	switch _, err := s.Updates.CheckImage(r.Context(), h.ID, named.String()); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, updates.ErrTooSoon):
		writeTooSoon(w, err)
	case errors.Is(err, updates.ErrUnknownRef):
		writeError(w, http.StatusNotFound, updates.ErrUnknownRef.Error())
	case errors.Is(err, updates.ErrHostOffline):
		writeError(w, http.StatusConflict, "the host is not online")
	case r.Context().Err() != nil:
		return // the client went away
	default:
		s.Logger.Error("update check of one image", "host", h.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

// ignoreBody is the body of POST and DELETE /api/hosts/{hostID}/updates/ignore.
type ignoreBody struct {
	ImageRef string `json:"imageRef"`
	Digest   string `json:"digest"`
}

// ignoreInput reads and validates an ignore body; on failure the answer
// has been written.
func ignoreInput(w http.ResponseWriter, r *http.Request) (ref, digest string, ok bool) {
	var b ignoreBody
	if !decodeJSON(w, r, maxSmallBody, &b) {
		return "", "", false
	}
	if !validate.Digest(b.Digest) {
		writeFieldError(w, "digest", "invalid digest")
		return "", "", false
	}
	named, err := validate.UpdateRef(b.ImageRef)
	if err != nil {
		writeFieldError(w, "imageRef", "invalid image reference")
		return "", "", false
	}
	return named.String(), b.Digest, true
}

// handleUpdatesIgnore is POST /api/hosts/{hostID}/updates/ignore: hide
// "update available" for that digest of one of the host's image
// references; 204.
func (s *server) handleUpdatesIgnore(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	if s.Updates == nil {
		writeError(w, http.StatusServiceUnavailable, updatesUnavailable)
		return
	}
	ref, digest, ok := ignoreInput(w, r)
	if !ok {
		return
	}
	u, _ := currentUser(r.Context())
	switch err := s.Updates.Ignore(r.Context(), h.ID, ref, digest, u.ID); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, updates.ErrUnknownRef):
		writeError(w, http.StatusNotFound, "unknown image reference")
	case errors.Is(err, store.ErrTooManyIgnores):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.Logger.Error("ignore update", "host", h.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

// handleUpdatesUnignore is DELETE /api/hosts/{hostID}/updates/ignore: show
// "update available" for that digest again; 204, 404 when not ignored.
func (s *server) handleUpdatesUnignore(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	if s.Updates == nil {
		writeError(w, http.StatusServiceUnavailable, updatesUnavailable)
		return
	}
	ref, digest, ok := ignoreInput(w, r)
	if !ok {
		return
	}
	switch err := s.Updates.Unignore(r.Context(), h.ID, ref, digest); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, updates.ErrUnknownRef):
		writeError(w, http.StatusNotFound, "unknown image reference")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "that version is not ignored")
	default:
		s.Logger.Error("unignore update", "host", h.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}
