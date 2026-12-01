package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/branding"
)

// brandingRoutes registers the branding routes (Milestone 5, Area B4). The
// three GETs are public (publicReadPaths in server.go: the login page needs
// them); every change is admin only (session + CSRF + requireAdmin).
func (s *server) brandingRoutes(r chi.Router) {
	// GET and HEAD (net/http drops the body of a HEAD answer; ServeContent
	// answers it itself).
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		r.Method(m, "/branding", http.HandlerFunc(s.handleBrandingGet))
		r.Method(m, "/branding/"+branding.KindLogo, s.handleBrandingAsset(branding.KindLogo))
		r.Method(m, "/branding/"+branding.KindFavicon, s.handleBrandingAsset(branding.KindFavicon))
	}
	r.Group(func(r chi.Router) {
		r.Use(requireAdmin)
		r.Put("/branding", s.handleBrandingPut)
		for _, kind := range []string{branding.KindLogo, branding.KindFavicon} {
			r.Put("/branding/"+kind, s.handleBrandingAssetPut(kind))
			r.Delete("/branding/"+kind, s.handleBrandingAssetDelete(kind))
		}
	})
}
