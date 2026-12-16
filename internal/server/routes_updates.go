package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// updateRoutes registers the Milestone 6 routes (image updates and
// BoxShip updates), all mounted here once. r already requires a
// session (and CSRF on state-changing methods). Every /hosts/{hostID}/…
// route resolves the host with hostFor first (access check, 404 "unknown
// host"); the BoxShip update routes and the global check are admin
// only. Handlers live in their area's file:
//
//   - updates_check.go (B1): status, checks, ignore
//   - updates_apply.go (B2): container and stack updates and rollbacks,
//     update all, jobs
//   - selfupdate.go (B3): BoxShip server and agent updates
func (s *server) updateRoutes(r chi.Router) {
	// B1: status and checks.
	r.Get("/updates/summary", s.handleUpdatesSummary)
	r.Get("/updates/events", s.handleUpdateEvents) // live_updates.go
	r.With(requireAdmin).Post("/updates/check", s.handleUpdatesCheckAll)
	r.Get("/hosts/{hostID}/updates", s.handleHostUpdates)
	r.Post("/hosts/{hostID}/updates/check", s.handleHostUpdatesCheck)
	r.Post("/hosts/{hostID}/updates/check-image", s.handleHostUpdatesCheckImage)
	r.Post("/hosts/{hostID}/updates/ignore", s.handleUpdatesIgnore)
	r.Delete("/hosts/{hostID}/updates/ignore", s.handleUpdatesUnignore)
	// Automatic updates of chosen containers and stacks (updates_auto.go).
	r.With(requireAdmin).Put("/hosts/{hostID}/updates/auto", s.handleUpdatesAuto)

	// B2: updates, rollbacks and jobs.
	r.Post("/hosts/{hostID}/containers/{id}/update", s.handleContainerUpdate)
	r.Post("/hosts/{hostID}/containers/{id}/rollback", s.handleContainerRollback)
	r.Delete("/hosts/{hostID}/containers/{id}/rollback", s.handleContainerRollbackForget)
	r.Post("/hosts/{hostID}/stacks/{name}/update", s.handleStackImageUpdate)
	r.Post("/hosts/{hostID}/stacks/{name}/rollback", s.handleStackRollback)
	r.Delete("/hosts/{hostID}/stacks/{name}/rollback", s.handleStackRollbackForget)
	r.Get("/hosts/{hostID}/updates/plan", s.handleHostUpdatePlan)
	r.Post("/hosts/{hostID}/updates/all", s.handleHostUpdateAll)
	r.Get("/hosts/{hostID}/updates/jobs", s.handleHostUpdateJobs)
	r.Get("/updates/jobs/{jobID}", s.handleUpdateJob)

	// B3: BoxShip itself (admin only).
	r.With(requireAdmin).Get("/system/update", s.handleSystemUpdateStatus)
	r.With(requireAdmin).Post("/system/update/check", s.handleSystemUpdateCheck)
	r.With(requireAdmin).Post("/system/update", s.handleSystemUpdate)
	r.With(requireAdmin).Get("/system/backups", s.handleBackupList)
	r.With(requireAdmin).Get("/system/backups/{name}", s.handleBackupDownload)
	r.With(requireAdmin).Delete("/system/backups/{name}", s.handleBackupDelete)
	r.With(requireAdmin).Post("/hosts/{hostID}/agent/update", s.handleAgentUpdate)
	r.With(requireAdmin).Post("/agents/update", s.handleAgentsUpdate)
}

// notBuiltMessage answers the Milestone 6 routes that are still stubs.
const notBuiltMessage = "not built yet"

// writeNotBuilt answers 501 for a stub route (after its access check).
func writeNotBuilt(w http.ResponseWriter) {
	writeError(w, http.StatusNotImplemented, notBuiltMessage)
}
