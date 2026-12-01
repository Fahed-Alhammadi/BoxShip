package server

import "github.com/go-chi/chi/v5"

// containerFormRoutes registers the container form routes (M2 plan Tasks
// 8-9): create, the form model of an existing container, and recreate.
// r already requires a session (and CSRF on state-changing methods).
// Handlers are in container_create.go.
func (s *server) containerFormRoutes(r chi.Router) {
	r.Post("/hosts/{hostID}/containers", s.handleCreateContainer)
	r.Get("/hosts/{hostID}/containers/{id}/spec", s.handleContainerSpec)
	r.Post("/hosts/{hostID}/containers/{id}/recreate", s.handleRecreateContainer)
}
