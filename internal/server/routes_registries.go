package server

import "github.com/go-chi/chi/v5"

// registryRoutes registers the saved registry routes (Milestone 4, area
// B3). r already requires a session (and CSRF on state-changing methods).
// Everyone may list (users see shared registries only, never a password);
// changes and the login test are for admins.
func (s *server) registryRoutes(r chi.Router) {
	r.Get("/registries", s.handleListRegistries)
	r.Group(func(r chi.Router) {
		r.Use(requireAdmin)
		r.Post("/registries", s.handleCreateRegistry)                // {name, kind, address?, username, password, shared}
		r.Post("/registries/test", s.handleTestRegistry)             // {hostId, id} or {hostId, kind, address, username, password}
		r.Patch("/registries/{registryID}", s.handleUpdateRegistry)  // {name?, shared?, password?, address?, username?}
		r.Delete("/registries/{registryID}", s.handleDeleteRegistry) // 204
	})
}
