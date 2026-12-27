package server

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// containerRoutes adds the Milestone 1 container routes; r must already
// require a session. Other container routes live in routes_containers_*.go.
func (s *server) containerRoutes(r chi.Router) {
	r.Get("/hosts/{hostID}/containers", s.handleListContainers)
	r.Get("/hosts/{hostID}/containers/{id}/logs", s.handleLogs)
	r.Post("/hosts/{hostID}/containers/{id}/{action}", s.handleContainerAction)
	r.Delete("/hosts/{hostID}/containers/{id}", s.handleRemoveContainer)
}

func truthy(v string) bool { return v == "1" || v == "true" }

func (s *server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	list, err := api.ListContainers(r.Context(), truthy(r.URL.Query().Get("all")))
	if err != nil {
		writeDockerError(w, err, "container")
		return
	}
	if list == nil {
		list = []docker.ContainerSummary{}
	}
	writeJSON(w, http.StatusOK, list)
}

// selfRefused lists the actions refused on BoxShip's own container.
// Restart is allowed: the container comes back.
var selfRefused = map[docker.Action]bool{docker.Stop: true, docker.Kill: true, docker.Pause: true}

func (s *server) handleContainerAction(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	action := docker.Action(chi.URLParam(r, "action"))
	if !action.Valid() {
		writeError(w, http.StatusBadRequest, "unknown action")
		return
	}
	if selfRefused[action] && s.refuseSelf(w, r, api, id) {
		return
	}
	if err := api.ContainerAction(r.Context(), id, action); err != nil {
		writeDockerError(w, err, "container")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleRemoveContainer(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	if s.refuseSelf(w, r, api, id) {
		return
	}
	release, ok := s.claimRef(w, r, chi.URLParam(r, "hostID"), api, id, "")
	if !ok {
		return
	}
	defer release()
	q := r.URL.Query()
	force := truthy(q.Get("force"))
	// stop=1: shut a running container down the normal way first, then remove
	// it. If the stop fails (other than "no such container"), the removal
	// still goes ahead with force, so Remove never ends in "stop it first".
	if truthy(q.Get("stop")) {
		if err := api.ContainerAction(r.Context(), id, docker.Stop); errors.Is(err, docker.ErrNotFound) {
			writeDockerError(w, err, "container")
			return
		}
		force = true
	}
	if err := api.RemoveContainer(r.Context(), id, force, truthy(q.Get("volumes"))); err != nil {
		writeDockerError(w, err, "container")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
