package server

import "github.com/go-chi/chi/v5"

// imageRoutes registers the image routes (M2 plan Tasks 10-12) under /hosts/{hostID}/images.
// r already requires a session (and CSRF on state-changing methods).
// Handlers: image_handlers.go (list, inspect, history, tag, remove, prune,
// export) and image_stream.go (pull, build, import).
func (s *server) imageRoutes(r chi.Router) {
	r.Get("/hosts/{hostID}/images", s.handleListImages)
	r.Post("/hosts/{hostID}/images/pull", s.handlePullImage)
	r.Post("/hosts/{hostID}/images/build", s.handleBuildImage)
	r.Post("/hosts/{hostID}/images/import", s.handleImportImages)
	r.Post("/hosts/{hostID}/images/prune", s.handlePruneImages)
	r.Get("/hosts/{hostID}/images/{imageID}", s.handleInspectImage)
	r.Delete("/hosts/{hostID}/images/{imageID}", s.handleRemoveImage)
	r.Get("/hosts/{hostID}/images/{imageID}/history", s.handleImageHistory)
	r.Post("/hosts/{hostID}/images/{imageID}/tag", s.handleTagImage)
	r.Get("/hosts/{hostID}/images/{imageID}/export", s.handleExportImage)
}
