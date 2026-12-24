package server

// Forgotten passwords (1.5): a signed-out user asks for a link by user
// name, BoxShip mails it to the address on the account, and the link's
// token sets a new password once. Nothing here says whether an account
// exists or has an email address: asking always answers 204, and the
// lookup and the mail happen in the background.
//
// The token is 256 random bits; only its SHA-256 is stored, and it travels
// in the link's fragment (#token=…), which browsers never send to a server,
// so it reaches no access log or Referer header. It is never logged.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

const (
	// passwordResetTTL is how long an emailed link works.
	passwordResetTTL = time.Hour
	// maxPasswordResets is the most unexpired links a user can hold, so
	// nobody can fill a mailbox by asking again and again.
	maxPasswordResets = 3

	msgResetInvalid = "this link is no longer valid; ask for a new one"
	msgTooManyAsks  = "too many requests, try again later"
)

// Limiter key families of the public reset routes (see loginLimitKey):
// every request to ask for a link counts per client group and per user
// name, every wrong token per client group.
func forgotLimitKey(clientGroup string) string { return "forgot|" + clientGroup }
func forgotUserLimitKey(username string) string {
	return "forgot-user|" + strings.ToLower(username)
}
func resetLimitKey(clientGroup string) string { return "reset|" + clientGroup }

// passwordResetRoutes adds the public routes. Like sign-in they need the
// X-Requested-With header instead of a CSRF token (there is no session):
// a cross-site form cannot set it, and a cross-site script would need a
// CORS preflight that BoxShip never answers.
func (s *server) passwordResetRoutes(r chi.Router) {
	r.Get("/auth/options", s.handleAuthOptions)    // → {forgotPassword, passkeys}
	r.Post("/auth/forgot", s.handleForgotPassword) // {username} → 204, always
	r.Post("/auth/reset", s.handleResetPassword)   // {token, password} → 204
}

// requestedWith answers 403 unless the request carries the header the UI
// sets on its public POSTs.
func requestedWith(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Requested-With") != "boxship" {
		writeError(w, http.StatusForbidden, "missing X-Requested-With header")
		return false
	}
	return true
}

// handleAuthOptions tells the sign-in page what to offer. passkeys says
// whether they can work at the address of this request (passkeys.go).
func (s *server) handleAuthOptions(w http.ResponseWriter, r *http.Request) {
	v, _ := s.emailSettings(r.Context())
	_, passkeys := s.relyingParty(r)
	writeJSON(w, http.StatusOK, map[string]bool{"forgotPassword": v.forgotAvailable(), "passkeys": passkeys})
}

// handleForgotPassword: {username} → 204 whether or not the user exists,
// has an email address, or email is on at all. The answer is written
// before the user is looked up, so its timing says nothing either.
func (s *server) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	if !requestedWith(w, r) {
		return
	}
	var body struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, maxLoginBody, &body) {
		return
	}
	keys := []string{forgotLimitKey(limitIP(r, s.Cfg.TrustedProxies))}
	// As at sign-in, only text that can be a user name becomes a limiter key.
	valid := validate.Username(body.Username)
	if valid {
		keys = append(keys, forgotUserLimitKey(body.Username))
	}
	release, ok := s.acquireLimits(keys...)
	if !ok {
		writeError(w, http.StatusTooManyRequests, msgTooManyAsks)
		return
	}
	// Every request counts, not only failed ones: there is no failure to see.
	for _, k := range keys {
		s.Limiter.Fail(k)
	}
	release()
	w.WriteHeader(http.StatusNoContent)
	if !valid {
		return
	}
	if v, _ := s.emailSettings(r.Context()); !v.forgotAvailable() {
		return
	}
	s.background("password reset link", func(ctx context.Context) { s.sendResetLink(ctx, body.Username) })
}

// sendResetLink mails username a reset link, if there is such a user with
// an email address and fewer than maxPasswordResets links.
func (s *server) sendResetLink(ctx context.Context, username string) {
	v, _ := s.emailSettings(ctx)
	if !v.forgotAvailable() {
		return
	}
	u, err := s.Store.UserByUsername(ctx, username)
	if errors.Is(err, store.ErrNotFound) {
		return
	}
	if err != nil {
		s.Logger.Error("password reset: look up user", "err", err)
		return
	}
	if u.Email == "" {
		s.Logger.Info("password reset asked for a user without an email address", "userId", u.ID, "user", u.Username)
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		s.Logger.Error("password reset: random token", "err", err)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	now := s.now()
	err = s.Store.CreatePasswordReset(ctx, u.ID, resetTokenHash(token), now, now.Add(passwordResetTTL), maxPasswordResets)
	if errors.Is(err, store.ErrTooManyResets) {
		s.Logger.Info("password reset link not sent: the user already has the most links allowed", "userId", u.ID, "user", u.Username)
		return
	}
	if err != nil {
		s.Logger.Error("password reset: store", "err", err)
		return
	}
	body := greeting(u) + "\n\nSomeone asked to reset the password of the BoxShip account \"" + u.Username +
		"\". Open this link to choose a new password:\n\n" + v.PublicURL + "/reset-password#token=" + token +
		"\n\nThe link works once, for one hour. If you did not ask for it, ignore this email: your password stays as it is." +
		mailSignature
	if s.deliver(ctx, "password reset link", []string{u.Email}, "Reset your BoxShip password", body) {
		s.Logger.Info("password reset link sent", "userId", u.ID, "user", u.Username)
	}
}

// resetTokenHash is what is stored of a reset token.
func resetTokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// handleResetPassword: {token, password} → 204. The token is used up, the
// password set, must-change cleared and every session of the user ended.
// Two-factor sign-in is untouched: the user still needs their code to sign in.
func (s *server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	if !requestedWith(w, r) {
		return
	}
	var body struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, maxAccountBody, &body) {
		return
	}
	key := resetLimitKey(limitIP(r, s.Cfg.TrustedProxies))
	if !s.Limiter.Acquire(key) {
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	defer s.Limiter.Release(key)
	badToken := func() {
		s.Limiter.Fail(key)
		writeFieldError(w, "token", msgResetInvalid)
	}
	// Links stop working when an administrator turns the feature off.
	if v, _ := s.emailSettings(r.Context()); !v.forgotAvailable() || !validate.ResetToken(body.Token) {
		badToken()
		return
	}
	hash := resetTokenHash(body.Token)
	// Look first, so a wrong token never costs a password hash and a
	// password the rules refuse does not use the link up.
	if _, err := s.Store.PasswordResetUser(r.Context(), hash, s.now()); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.Logger.Error("password reset: look up token", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		badToken()
		return
	}
	if err := validate.Password(body.Password); err != nil {
		writeFieldError(w, "password", err.Error())
		return
	}
	release := s.acquireVerifySlot(w, r)
	if release == nil {
		return
	}
	pwHash, err := auth.HashPassword(body.Password)
	release()
	if err != nil {
		s.Logger.Error("password reset: hash", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	u, err := s.Store.UsePasswordReset(r.Context(), hash, s.now(), pwHash)
	if errors.Is(err, store.ErrNotFound) {
		badToken() // used or expired in the meantime
		return
	}
	if err != nil {
		s.Logger.Error("password reset: store", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.Logger.Info("password reset with an emailed link", "userId", u.ID, "user", u.Username)
	s.publishMe(u.ID)
	s.publishApp(areaUsers) // "must change password" is over
	w.WriteHeader(http.StatusNoContent)
}
