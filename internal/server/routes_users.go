package server

// Users, teams and host grants (Milestone 3, area B3): admin only.
// Handlers are in users_admin.go and teams.go.

import "github.com/go-chi/chi/v5"

// userRoutes adds /users… (admin).
func (s *server) userRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(requireAdmin)
		r.Get("/users", s.handleListUsers)
		r.Post("/users", s.handleCreateUser) // {username, password, isAdmin, firstName?, lastName?, email?}
		r.Get("/users/{userID}", s.handleGetUser)
		r.Patch("/users/{userID}", s.handlePatchUser)                    // {username?, isAdmin?, firstName?, lastName?, email?}
		r.Post("/users/{userID}/password", s.handleSetUserPassword)      // {password}
		r.Delete("/users/{userID}/two-factor", s.handleResetUser2FA)     // admin 2FA reset
		r.Delete("/users/{userID}/passkeys", s.handleRemoveUserPasskeys) // passkeys.go: all of the user's passkeys
		r.Delete("/users/{userID}", s.handleDeleteUser)
		r.Put("/users/{userID}/hosts", s.handleSetUserHosts) // {hostIds, version}
	})
}

// teamRoutes adds /teams… (admin).
func (s *server) teamRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(requireAdmin)
		r.Get("/teams", s.handleListTeams)
		r.Post("/teams", s.handleCreateTeam) // {name}
		r.Get("/teams/{teamID}", s.handleGetTeam)
		r.Patch("/teams/{teamID}", s.handleRenameTeam) // {name}
		r.Delete("/teams/{teamID}", s.handleDeleteTeam)
		r.Put("/teams/{teamID}/members", s.handleSetTeamMembers) // {userIds, version}
		r.Put("/teams/{teamID}/members/{userID}", s.handleTeamMember(true))
		r.Delete("/teams/{teamID}/members/{userID}", s.handleTeamMember(false))
		r.Put("/teams/{teamID}/hosts", s.handleSetTeamHosts) // {hostIds, version}
	})
}
