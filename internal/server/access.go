package server

// Per-host access (Milestone 3). Admins may use every host; other users the
// hosts granted to them directly or through a team. hostAPI is the only
// place HTTP routes decide it; long-lived sockets re-check it with
// watchSessionAndAccess. A host a user may not use answers 404 "unknown
// host", exactly like a host that does not exist.

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// canUseHost reports whether u may use hostID.
func (s *server) canUseHost(ctx context.Context, u store.User, hostID string) (bool, error) {
	if u.IsAdmin {
		return true, nil
	}
	return s.Store.CanAccessHost(ctx, u.ID, hostID)
}

// hostFor resolves {hostID} for the signed-in user: the id is validated,
// access is checked (denied → 404 "unknown host"), then the registry is
// asked. On failure the response has been written and ok is false. The
// host may be offline; hostAPI also requires it online.
func (s *server) hostFor(w http.ResponseWriter, r *http.Request) (h hosts.Host, api docker.API, ok bool) {
	id := chi.URLParam(r, "hostID")
	if !validate.HostID(id) {
		writeError(w, http.StatusNotFound, "unknown host")
		return h, nil, false
	}
	u, signedIn := currentUser(r.Context())
	if !signedIn {
		writeError(w, http.StatusNotFound, "unknown host")
		return h, nil, false
	}
	allowed, err := s.canUseHost(r.Context(), u, id)
	if err != nil {
		s.Logger.Error("check host access", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return h, nil, false
	}
	if !allowed {
		writeError(w, http.StatusNotFound, "unknown host")
		return h, nil, false
	}
	h, api, err = s.Hosts.Get(r.Context(), id)
	if errors.Is(err, hosts.ErrUnknownHost) {
		writeError(w, http.StatusNotFound, "unknown host")
		return h, nil, false
	}
	if err != nil {
		s.Logger.Error("get host", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return h, nil, false
	}
	if p, ok := r.Context().Value(resolvedHostKey{}).(*string); ok {
		*p = h.ID
	}
	return h, api, true
}

// resolvedHostKey is the context key of a *string that hostFor sets to the
// host's ID once the signed-in user turned out to have access to it
// (announceChanges). The {hostID} of the URL alone proves neither.
type resolvedHostKey struct{}

// visibleHosts filters a host list to what u may see; admin-only agent
// fields are removed for non-admins.
func (s *server) visibleHosts(ctx context.Context, u store.User, all []hosts.Host) ([]hosts.Host, error) {
	if u.IsAdmin {
		return all, nil
	}
	ids, err := s.Store.AccessibleHostIDs(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(ids))
	for _, id := range ids {
		allowed[id] = true
	}
	out := make([]hosts.Host, 0, len(ids))
	for _, h := range all {
		if allowed[h.ID] {
			out = append(out, h.StripAdminFields())
		}
	}
	return out, nil
}
