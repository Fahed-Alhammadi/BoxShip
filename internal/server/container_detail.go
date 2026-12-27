package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// handleInspectContainer returns the engine's own inspect JSON.
func (s *server) handleInspectContainer(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	d, err := api.InspectContainer(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "container")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(d.Raw)
}

// handleContainerTop lists processes. No ps arguments are accepted: they
// would reach the engine's ps command line.
func (s *server) handleContainerTop(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	top, err := api.ContainerTop(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "container")
		return
	}
	if top.Titles == nil {
		top.Titles = []string{}
	}
	if top.Processes == nil {
		top.Processes = [][]string{}
	}
	writeJSON(w, http.StatusOK, top)
}

type renameRequest struct {
	Name string `json:"name"`
}

// handleRename renames a container: 204, 400 for an invalid name, 409 when
// the name is in use, while it or its stack is being changed, or for BoxShip's
// own container (other containers and a reverse proxy may reach it by name).
func (s *server) handleRename(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	var req renameRequest
	if !decodeJSON(w, r, maxSmallBody, &req) {
		return
	}
	if !validate.ContainerName(req.Name) {
		writeFieldError(w, "name", "invalid container name: use letters, digits, '_', '.' and '-' (max 128), starting with a letter or digit")
		return
	}
	if s.refuseSelf(w, r, api, id) {
		return
	}
	release, ok := s.claimRef(w, r, chi.URLParam(r, "hostID"), api, id, req.Name)
	if !ok {
		return
	}
	defer release()
	if err := api.RenameContainer(r.Context(), id, strings.TrimPrefix(req.Name, "/")); err != nil {
		writeDockerError(w, err, "container")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
