package server

import "github.com/go-chi/chi/v5"

// eventRoutes registers the event stream route (M2 plan Task 16),
// GET /hosts/{hostID}/events (WebSocket). The handler lives in events.go.
func (s *server) eventRoutes(r chi.Router) {
	r.Get("/hosts/{hostID}/events", s.handleEvents)
}
