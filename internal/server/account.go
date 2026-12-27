package server

// The signed-in user's own account: password change, two-factor sign-in
// setup and removal, recovery codes, and deleting the account. Passwords,
// codes and secrets are never logged or echoed in errors.

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// maxAccountBody caps account request bodies (a password is ≤ 1 KiB).
const maxAccountBody = 8 << 10

// accountLimitKey keys failed password and code checks on the account
// routes in the login limiter, so a stolen session cannot guess the
// password or a code without limit.
func accountLimitKey(userID int64) string { return "account|" + strconv.FormatInt(userID, 10) }

// acquireVerifySlot waits for an argon2 slot of the account pool (not the
// sign-in pool, which anonymous clients can fill). On failure it has
// answered and returns nil.
func (s *server) acquireVerifySlot(w http.ResponseWriter, r *http.Request) (release func()) {
	wait := time.NewTimer(verifyWait)
	defer wait.Stop()
	select {
	case s.accountSem <- struct{}{}:
		return func() { <-s.accountSem }
	case <-wait.C:
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "server busy, try again shortly")
	case <-r.Context().Done():
	}
	return nil
}

// verifyAccount checks the user's password (reported on pwField) and, when
// needCode, a second-factor code (authenticator or recovery code). On
// failure it has answered (400 with the field, 429 when limited) and
// returns false. A wrong password is 400, not 401: it must not sign the
// browser out.
func (s *server) verifyAccount(w http.ResponseWriter, r *http.Request, u store.User, pwField, password string, needCode bool, code string) bool {
	if needCode && !validate.TOTPCode(code) && !validate.RecoveryCode(code) {
		writeFieldError(w, "code", "enter the 6-digit code from your authenticator app or a recovery code")
		return false
	}
	key := accountLimitKey(u.ID)
	keys := []string{key}
	if needCode {
		// Code guesses also count against the account-wide second-factor
		// limit shared with the sign-in step.
		keys = append(keys, secondFactorLimitKey(u.ID))
	}
	releaseLimits, ok := s.acquireLimits(keys...)
	if !ok {
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return false
	}
	defer releaseLimits()

	release := s.acquireVerifySlot(w, r)
	if release == nil {
		return false
	}
	ok, err := auth.VerifyPassword(u.PasswordHash, password)
	release()
	if err != nil {
		s.Logger.Error("account: verify password", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return false
	}
	if !ok {
		s.Limiter.Fail(key)
		writeFieldError(w, pwField, "wrong password")
		return false
	}
	if needCode {
		ok, err := s.checkSecondFactor(r.Context(), u.ID, code)
		if err != nil {
			s.writeSecondFactorError(w, "account", err)
			return false
		}
		if !ok {
			s.Limiter.Fail(key)
			s.Limiter.Fail(secondFactorLimitKey(u.ID))
			writeFieldError(w, "code", wrongCodeMessage)
			return false
		}
		s.Limiter.Reset(secondFactorLimitKey(u.ID))
	}
	s.Limiter.Reset(key)
	return true
}

// endOtherSessions ends every session of the user except the request's
// own; on failure it has answered and returns false.
func (s *server) endOtherSessions(w http.ResponseWriter, r *http.Request, userID int64, where string) bool {
	keep := ""
	if c, err := r.Cookie(sessionCookieName); err == nil {
		keep = c.Value
	}
	if err := s.Sessions.RevokeUser(r.Context(), userID, keep); err != nil {
		s.Logger.Error(where+": end other sessions", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return false
	}
	return true
}

// noStore marks a response that carries a secret (TOTP secret, recovery
// codes) as not to be cached.
func noStore(w http.ResponseWriter) { w.Header().Set("Cache-Control", "no-store") }

// handleChangePassword: {current, new}. Clears must-change and ends the
// user's other sessions; answers like GET /auth/me.
func (s *server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	sess, _ := currentSession(r.Context())
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeJSON(w, r, maxAccountBody, &body) {
		return
	}
	if err := validate.Password(body.New); err != nil {
		writeFieldError(w, "new", err.Error())
		return
	}
	if body.New == body.Current {
		writeFieldError(w, "new", "choose a password different from the current one")
		return
	}
	if !s.verifyAccount(w, r, u, "current", body.Current, false, "") {
		return
	}
	release := s.acquireVerifySlot(w, r)
	if release == nil {
		return
	}
	hash, err := auth.HashPassword(body.New)
	release()
	if err != nil {
		s.Logger.Error("change password: hash", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.Store.SetPassword(r.Context(), u.ID, hash, false); err != nil {
		s.Logger.Error("change password: store", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !s.endOtherSessions(w, r, u.ID, "change password") {
		return
	}
	s.Logger.Info("password changed", "user", u.Username)
	s.writeAccountSession(w, r, u.ID, sess.CSRFToken)
}

// handleAccountProfile: {firstName, lastName, email, password}: the user's
// own optional details (a field left out stays as it is). Changing the
// email needs the current password: password reset links go there, so a
// borrowed session must not be able to point it at another mailbox.
// Answers like GET /auth/me.
func (s *server) handleAccountProfile(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	sess, _ := currentSession(r.Context())
	var body struct {
		profileInput
		Password string   `json:"password"`
		Base     formBase `json:"base"` // optional: form_base.go
	}
	if !decodeJSON(w, r, maxAccountBody, &body) || !body.profileInput.check(w) {
		return
	}
	emailChanged := body.Email != nil && *body.Email != u.Email
	if emailChanged {
		if body.Password == "" {
			writeFieldError(w, "password", "enter your current password to change your email address")
			return
		}
		if !s.verifyAccount(w, r, u, "password", body.Password, false, "") {
			return
		}
	}
	s.formMu.Lock()
	defer s.formMu.Unlock()
	now, err := s.Store.UserByID(r.Context(), u.ID) // an administrator may have changed it
	if err != nil {
		s.Logger.Error("account profile: read", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	stored := userForm{now.Username, now.IsAdmin, now.FirstName, now.LastName, now.Email}
	if !s.checkBase(w, body.Base, stored, stored.with(nil, nil, body.profileInput)) {
		return
	}
	if err := s.Store.SetUserProfile(r.Context(), u.ID, body.profileInput.store()); err != nil {
		s.Logger.Error("account profile: store", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if emailChanged {
		s.Logger.Info("email changed", "user", u.Username)
	}
	s.writeAccountSession(w, r, u.ID, sess.CSRFToken)
}

// writeAccountSession answers with the user's current state, like GET /auth/me.
func (s *server) writeAccountSession(w http.ResponseWriter, r *http.Request, userID int64, csrf string) {
	u, err := s.Store.UserByID(r.Context(), userID)
	if err != nil {
		s.Logger.Error("account: reload user", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out, err := s.sessionJSONFor(r.Context(), u, csrf)
	if err != nil {
		s.Logger.Error("account: count recovery codes", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleTwoFactorSetup: {password} → a new pending secret {secret, uri, qr}.
// The password stops a hijacked session from planting its own second factor.
func (s *server) handleTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, maxAccountBody, &body) {
		return
	}
	if u.TwoFactorEnabled {
		writeError(w, http.StatusConflict, "two-factor sign-in is already on")
		return
	}
	if s.Secrets == nil {
		s.writeSecondFactorError(w, "two-factor setup", errNoSecretKey)
		return
	}
	if !s.verifyAccount(w, r, u, "password", body.Password, false, "") {
		return
	}
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		s.Logger.Error("two-factor setup: new secret", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.Store.SetTOTPPending(r.Context(), u.ID, s.Secrets.Seal(secret, totpAAD(u.ID))); err != nil {
		s.Logger.Error("two-factor setup: store", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	uri := auth.TOTPURI(secret, u.Username, auth.TOTPIssuer)
	qr, err := auth.QRDataURL(uri)
	if err != nil {
		s.Logger.Error("two-factor setup: qr code", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]string{"secret": auth.TOTPSecretText(secret), "uri": uri, "qr": qr})
}

// handleTwoFactorEnable: {code} for the pending secret → turns two-factor
// sign-in on and returns 10 recovery codes (shown once).
func (s *server) handleTwoFactorEnable(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var body struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, maxAccountBody, &body) {
		return
	}
	if u.TwoFactorEnabled {
		writeError(w, http.StatusConflict, "two-factor sign-in is already on")
		return
	}
	if !validate.TOTPCode(body.Code) {
		writeFieldError(w, "code", "enter the 6-digit code from your authenticator app")
		return
	}
	const restart = "two-factor setup expired, start again"
	sealed, err := s.Store.TOTPPending(r.Context(), u.ID)
	if err != nil {
		s.Logger.Error("two-factor enable: read pending", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if sealed == nil {
		writeError(w, http.StatusConflict, restart)
		return
	}
	secret, err := s.openTOTP(sealed, u.ID)
	if errors.Is(err, errNoSecretKey) {
		s.writeSecondFactorError(w, "two-factor enable", err)
		return
	}
	if err != nil {
		s.Logger.Warn("two-factor enable: pending secret does not open", "user", u.Username)
		writeError(w, http.StatusConflict, restart)
		return
	}
	key := accountLimitKey(u.ID)
	if !s.Limiter.Acquire(key) {
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	defer s.Limiter.Release(key)
	step, ok := auth.VerifyTOTP(secret, body.Code, s.now(), 0)
	if !ok {
		s.Limiter.Fail(key)
		writeFieldError(w, "code", wrongCodeMessage)
		return
	}
	codes, hashes, err := s.newRecoveryCodes(u.ID)
	if err != nil {
		s.Logger.Error("two-factor enable: recovery codes", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	err = s.Store.EnableTOTP(r.Context(), u.ID, sealed, step, hashes)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, restart)
		return
	}
	if err != nil {
		s.Logger.Error("two-factor enable: store", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.Limiter.Reset(key)
	// A session stolen before 2FA was turned on must not outlive it.
	if !s.endOtherSessions(w, r, u.ID, "two-factor enable") {
		return
	}
	s.Logger.Info("two-factor sign-in turned on", "user", u.Username)
	noStore(w)
	writeJSON(w, http.StatusOK, map[string][]string{"recoveryCodes": codes})
}

// passwordAndCode is the body of the routes that need both.
type passwordAndCode struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

// handleTwoFactorDisable: {password, code} → two-factor sign-in off.
func (s *server) handleTwoFactorDisable(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var body passwordAndCode
	if !decodeJSON(w, r, maxAccountBody, &body) {
		return
	}
	if !u.TwoFactorEnabled {
		writeError(w, http.StatusConflict, "two-factor sign-in is off")
		return
	}
	if !s.verifyAccount(w, r, u, "password", body.Password, true, body.Code) {
		return
	}
	if err := s.Store.DisableTOTP(r.Context(), u.ID, false); err != nil {
		s.Logger.Error("two-factor disable: store", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !s.endOtherSessions(w, r, u.ID, "two-factor disable") {
		return
	}
	s.Logger.Info("two-factor sign-in turned off", "user", u.Username)
	w.WriteHeader(http.StatusNoContent)
}

// handleRegenerateRecoveryCodes: {password, code} → 10 new codes; the old
// ones stop working.
func (s *server) handleRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var body passwordAndCode
	if !decodeJSON(w, r, maxAccountBody, &body) {
		return
	}
	if !u.TwoFactorEnabled {
		writeError(w, http.StatusConflict, "two-factor sign-in is off")
		return
	}
	if !s.verifyAccount(w, r, u, "password", body.Password, true, body.Code) {
		return
	}
	codes, hashes, err := s.newRecoveryCodes(u.ID)
	if err != nil {
		s.Logger.Error("recovery codes: generate", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.Store.ReplaceRecoveryCodes(r.Context(), u.ID, hashes); err != nil {
		s.Logger.Error("recovery codes: store", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string][]string{"recoveryCodes": codes})
}

// handleDeleteAccount: {password, code?} (code when two-factor sign-in is
// on). Never the last admin. Sessions, grants, memberships and recovery
// codes go with the user; the cookie is cleared.
func (s *server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var body passwordAndCode
	if !decodeJSON(w, r, maxAccountBody, &body) {
		return
	}
	const lastAdmin = "you are the only administrator: make another user an administrator first"
	if u.IsAdmin {
		// Refuse early so a recovery code is not spent on a refused delete;
		// DeleteUser's guard below is the authoritative check.
		n, err := s.Store.CountAdmins(r.Context())
		if err != nil {
			s.Logger.Error("delete account: count admins", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if n <= 1 {
			writeError(w, http.StatusConflict, lastAdmin)
			return
		}
	}
	if !s.verifyAccount(w, r, u, "password", body.Password, u.TwoFactorEnabled, body.Code) {
		return
	}
	err := s.Store.DeleteUser(r.Context(), u.ID)
	if errors.Is(err, store.ErrLastAdmin) {
		writeError(w, http.StatusConflict, lastAdmin)
		return
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Logger.Error("delete account", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.Logger.Info("account deleted by its user", "user", u.Username)
	s.setSessionCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}
