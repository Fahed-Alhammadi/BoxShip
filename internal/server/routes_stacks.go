package server

import (
	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

// stackRoutes registers the stack routes (Milestone 4, area B2) under
// /hosts/{hostID}. r already requires a session (and CSRF on
// state-changing methods); every handler resolves the host with hostFor
// (access check). {name} is a stack name, {project} a compose project
// (validate.StackName for both).
func (s *server) stackRoutes(r chi.Router) {
	r.Get("/hosts/{hostID}/stacks", s.handleStackList)
	r.Post("/hosts/{hostID}/stacks", s.handleStackCreate)
	r.Post("/hosts/{hostID}/stacks/validate", s.handleStackValidate)
	r.Get("/hosts/{hostID}/stacks/{name}", s.handleStackGet)
	r.Put("/hosts/{hostID}/stacks/{name}", s.handleStackUpdate)
	r.Delete("/hosts/{hostID}/stacks/{name}", s.handleStackDelete)
	r.Post("/hosts/{hostID}/stacks/{name}/deploy", s.handleStackDeploy)
	r.Post("/hosts/{hostID}/stacks/{name}/stop", s.handleStackAct(stacks.ActStop))
	r.Post("/hosts/{hostID}/stacks/{name}/start", s.handleStackAct(stacks.ActStart))
	r.Post("/hosts/{hostID}/stacks/{name}/restart", s.handleStackAct(stacks.ActRestart))
	r.Get("/hosts/{hostID}/external-stacks/{project}", s.handleExternalGet)
	r.Delete("/hosts/{hostID}/external-stacks/{project}", s.handleExternalDelete)
	r.Post("/hosts/{hostID}/external-stacks/{project}/start", s.handleExternalAction(docker.Start))
	r.Post("/hosts/{hostID}/external-stacks/{project}/stop", s.handleExternalAction(docker.Stop))
	r.Post("/hosts/{hostID}/external-stacks/{project}/adopt-preview", s.handleAdoptPreview)
}
