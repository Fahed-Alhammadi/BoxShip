package server

import (
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/templates"
)

// templateRoutes registers the app template routes (Milestone 4, area B4).
// r already requires a session (and CSRF on state-changing methods). The
// catalogue is for everyone (administrator-only templates hidden from
// users); refresh is for admins; creating a stack from a template needs
// access to the host. Container templates have no route of their own: the
// UI opens the create form with the template's spec.
func (s *server) templateRoutes(r chi.Router) {
	r.Get("/templates", s.handleTemplates)
	r.With(requireAdmin).Post("/templates/refresh", s.handleTemplatesRefresh)
	if s.Hosts != nil {
		r.Post("/hosts/{hostID}/templates/{templateID}/stack", s.handleTemplateStack)
	}
}

// templateState is the template area's state on the server (zero value
// ready): the catalogue, built on first use, with its cache of the admin
// list.
type templateState struct {
	once sync.Once
	cat  *templates.Catalogue
}

// templateCatalogue returns the server's catalogue, reading Settings →
// Server on every call.
func (s *server) templateCatalogue() *templates.Catalogue {
	s.templateState.once.Do(func() {
		s.templateState.cat = &templates.Catalogue{
			Config: func() templates.Config {
				v := s.settings()
				return templates.Config{URL: v.TemplatesURL, TTL: v.TemplateCacheTTL(), AllowPrivate: v.FetchPrivateNetworks}
			},
			Now: s.now,
		}
	})
	return s.templateState.cat
}
