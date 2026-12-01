package server

import "github.com/go-chi/chi/v5"

// containerLiveRoutes registers the container detail routes (M2 plan Tasks
// 5-7): inspect, top, rename, exec console and stats. r already requires a
// session (and CSRF on state-changing methods).
func (s *server) containerLiveRoutes(r chi.Router) {
	r.Get("/hosts/{hostID}/containers/{id}", s.handleInspectContainer)     // container_detail.go
	r.Get("/hosts/{hostID}/containers/{id}/top", s.handleContainerTop)     // container_detail.go
	r.Post("/hosts/{hostID}/containers/{id}/rename", s.handleRename)       // container_detail.go
	r.Get("/hosts/{hostID}/containers/{id}/exec", s.handleExec)            // exec.go
	r.Get("/hosts/{hostID}/containers/{id}/stats", s.handleContainerStats) // stats.go
}
