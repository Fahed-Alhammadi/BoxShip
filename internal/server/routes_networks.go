package server

import "github.com/go-chi/chi/v5"

// networkRoutes registers the network routes (M2 plan Task 13) under
// /hosts/{hostID}/networks. r already requires a session (and CSRF on
// state-changing methods). Handlers live in network_handlers.go.
func (s *server) networkRoutes(r chi.Router) {
	r.Get("/hosts/{hostID}/networks", s.handleListNetworks)
	r.Post("/hosts/{hostID}/networks", s.handleCreateNetwork)
	r.Post("/hosts/{hostID}/networks/prune", s.handlePruneNetworks)
	r.Get("/hosts/{hostID}/networks/{netID}", s.handleInspectNetwork)
	r.Delete("/hosts/{hostID}/networks/{netID}", s.handleRemoveNetwork)
	r.Post("/hosts/{hostID}/networks/{netID}/connect", s.handleConnectNetwork)
	r.Post("/hosts/{hostID}/networks/{netID}/disconnect", s.handleDisconnectNetwork)
}
