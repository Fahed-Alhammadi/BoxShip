package server

// The signed-in user's own account (account.go) and the second sign-in
// step (login_2fa.go).

import "github.com/go-chi/chi/v5"

// accountRoutes adds the account routes (any signed-in user, for
// themselves) and the public POST /auth/login/2fa.
//
// While a user must change their password, requireSession lets through
// only GET /auth/me, POST /auth/logout, POST /account/password and
// DELETE /account (see mustChangeAllowed in middleware.go).
func (s *server) accountRoutes(r chi.Router) {
	r.Post("/auth/login/2fa", s.handleLogin2FA)                                   // public: {challenge, code} or {challenge, recoveryCode}
	r.Post("/account/password", s.handleChangePassword)                           // {current, new}
	r.Patch("/account/profile", s.handleAccountProfile)                           // {firstName?, lastName?, email?, password?}
	r.Post("/account/two-factor/setup", s.handleTwoFactorSetup)                   // {password} → {secret, uri, qr}
	r.Post("/account/two-factor/enable", s.handleTwoFactorEnable)                 // {code} → {recoveryCodes}
	r.Post("/account/two-factor/disable", s.handleTwoFactorDisable)               // {password, code}
	r.Post("/account/two-factor/recovery-codes", s.handleRegenerateRecoveryCodes) // {password, code} → {recoveryCodes}
	r.Delete("/account", s.handleDeleteAccount)                                   // {password, code?}
}
