package server

import "github.com/go-chi/chi/v5"

// metricsRoutes registers the metrics routes (Milestone 5, Area B1). r
// already requires a session (and CSRF on state-changing methods); every
// host route resolves the host with hostFor (access check); {name} is a
// container name (validate.ContainerName → else 404).
func (s *server) metricsRoutes(r chi.Router) {
	r.Get("/metrics/summary", s.handleMetricsSummary)
	r.With(requireAdmin).Delete("/metrics", s.handleMetricsDelete)
	r.Get("/hosts/{hostID}/metrics", s.handleHostMetrics)
	r.Get("/hosts/{hostID}/metrics/containers", s.handleContainerMetricsList)
	r.Get("/hosts/{hostID}/metrics/containers/{name}", s.handleContainerMetrics)
	r.Get("/hosts/{hostID}/metrics/live", s.handleHostMetricsLive)
}
