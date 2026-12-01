package server

import "github.com/go-chi/chi/v5"

// volumeRoutes registers the volume routes (M2 plan Tasks 14-15) under
// /hosts/{hostID}/volumes. r already requires a session (and CSRF on
// state-changing methods). Handlers live in volume_handlers.go and
// volume_browse.go.
func (s *server) volumeRoutes(r chi.Router) {
	r.Get("/hosts/{hostID}/volumes", s.handleListVolumes)
	r.Post("/hosts/{hostID}/volumes", s.handleCreateVolume)
	r.Post("/hosts/{hostID}/volumes/prune", s.handlePruneVolumes)
	r.Get("/hosts/{hostID}/volumes/{name}", s.handleInspectVolume)
	r.Delete("/hosts/{hostID}/volumes/{name}", s.handleRemoveVolume)
	r.Get("/hosts/{hostID}/volumes/{name}/files", s.handleBrowseList)
	r.Get("/hosts/{hostID}/volumes/{name}/files/content", s.handleBrowseContent)
}
