package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// gpuRoutes registers GET /hosts/{hostID}/gpus[?refresh=1] and
// GET /hosts/{hostID}/gpus/readings (host access).
func (s *server) gpuRoutes(r chi.Router) {
	r.Get("/hosts/{hostID}/gpus", s.handleHostGPUs)
	r.Get("/hosts/{hostID}/gpus/readings", s.handleHostGPUReadings)
}

// handleHostGPUs answers the host's GPUInfo. An offline host is not an
// error: the answer says why GPUs are not available.
func (s *server) handleHostGPUs(w http.ResponseWriter, r *http.Request) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1"
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.gpuInfoFor(r.Context(), h, api, refresh))
}
