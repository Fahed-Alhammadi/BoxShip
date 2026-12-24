package server

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// diskUsageTTL is how long a host's `docker system df` result is reused.
const diskUsageTTL = 60 * time.Second

type diskUsageEntry struct {
	at    time.Time
	usage docker.DiskUsage
}

// hostRoutes adds the host list and per-host overview routes.
func (s *server) hostRoutes(r chi.Router) {
	r.Get("/hosts", s.handleListHosts)
	r.Get("/hosts/{hostID}/overview", s.handleOverview)
	r.Get("/hosts/{hostID}/disk-usage", s.handleDiskUsage)
}

// handleListHosts lists the hosts the caller may use (admins: all, with
// the admin-only agent fields).
func (s *server) handleListHosts(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	list, err := s.visibleHosts(r.Context(), u, s.Hosts.List(r.Context()))
	if err != nil {
		s.Logger.Error("list accessible hosts", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, s.withAddresses(r.Context(), list))
}

// hostAPI resolves {hostID} for the signed-in user and requires the host
// online; on failure it writes the error response and returns false.
// Every /api/hosts/{hostID}/… engine handler starts with it, which makes
// it the one place host access is checked (access.go).
func (s *server) hostAPI(w http.ResponseWriter, r *http.Request) (docker.API, bool) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return nil, false
	}
	if h.Status != hosts.Online {
		writeError(w, http.StatusServiceUnavailable, h.Error)
		return nil, false
	}
	return api, true
}

type overviewJSON struct {
	Info     docker.HostInfo `json:"info"`
	Networks int             `json:"networks"`
	Volumes  int             `json:"volumes"`
}

func (s *server) handleOverview(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	info, err := api.Info(r.Context())
	if err != nil {
		writeDockerError(w, err, "host")
		return
	}
	networks, volumes, err := s.overviewCounts(r.Context(), api)
	if err != nil {
		writeDockerError(w, err, "host")
		return
	}
	writeJSON(w, http.StatusOK, overviewJSON{Info: info, Networks: networks, Volumes: volumes})
}

func (s *server) handleDiskUsage(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	hostID := chi.URLParam(r, "hostID")
	s.diskMu.Lock()
	e, hit := s.diskCache[hostID]
	gen := s.diskGen[hostID]
	s.diskMu.Unlock()
	if hit && !truthy(r.URL.Query().Get("refresh")) && time.Since(e.at) < diskUsageTTL {
		writeJSON(w, http.StatusOK, e.usage)
		return
	}
	du, err := api.DiskUsage(r.Context())
	if err != nil {
		writeDockerError(w, err, "host")
		return
	}
	s.diskMu.Lock()
	if s.diskCache == nil {
		s.diskCache = make(map[string]diskUsageEntry)
	}
	if s.diskGen[hostID] == gen { // else it changed while it was measured
		s.diskCache[hostID] = diskUsageEntry{at: time.Now(), usage: du}
	}
	s.diskMu.Unlock()
	writeJSON(w, http.StatusOK, du)
}

// dropDiskUsage forgets a host's measured disk use: something was added or
// removed, so the next read measures again.
func (s *server) dropDiskUsage(hostID string) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	delete(s.diskCache, hostID)
	if s.diskGen == nil {
		s.diskGen = map[string]uint64{}
	}
	s.diskGen[hostID]++
}
