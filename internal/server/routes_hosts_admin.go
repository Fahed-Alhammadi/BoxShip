package server

// Admin-only host management (Milestone 3, handlers in hosts_admin.go): add,
// rename, re-pair and remove agent hosts, and the read-only "who has
// access" list. GET /hosts and every engine route under /hosts/{hostID}/
// stay in host_handlers.go and the M2 route files.

import "github.com/go-chi/chi/v5"

// hostAdminRoutes adds the admin-only host management routes.
func (s *server) hostAdminRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(requireAdmin)
		r.Post("/hosts", s.handleAddHost)                     // {name} → 201 {host, joinToken, expiresAt, image}
		r.Patch("/hosts/{hostID}", s.handleRenameHost)        // {name}
		r.Put("/hosts/{hostID}/address", s.handleHostAddress) // {address}; "" clears it
		r.Post("/hosts/{hostID}/token", s.handleHostToken)    // new join token (pair or re-pair)
		r.Delete("/hosts/{hostID}", s.handleRemoveHost)       // local → 409
		r.Get("/hosts/{hostID}/access", s.handleHostAccess)   // {users, teams}
	})
}
