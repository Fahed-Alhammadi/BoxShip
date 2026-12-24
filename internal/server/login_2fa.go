package server

// The second sign-in step (POST /api/auth/login/2fa) and the second-factor
// check shared with the account routes. Codes, secrets and challenges are
// never logged or echoed.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strconv"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// secondFactorLimitKey keys wrong second-factor codes per account in the
// login limiter, whatever address or session they come from (sign-in,
// disable, regenerate, delete).
func secondFactorLimitKey(userID int64) string { return "2fa|" + strconv.FormatInt(userID, 10) }

// acquireLimits reserves an attempt on every key, or on none: it returns
// false (with nothing held) when any key is at its limit.
func (s *server) acquireLimits(keys ...string) (release func(), ok bool) {
	for i, k := range keys {
		if !s.Limiter.Acquire(k) {
			for _, held := range keys[:i] {
				s.Limiter.Release(held)
			}
			return nil, false
		}
	}
	return func() {
		for _, k := range keys {
			s.Limiter.Release(k)
		}
	}, true
}

// credentialFingerprint identifies the credentials a pending sign-in was
// started with: the password hash and the sealed TOTP secret. A password
// change, a two-factor reset or a new secret changes it.
func (s *server) credentialFingerprint(ctx context.Context, u store.User) ([]byte, error) {
	sealed, _, err := s.Store.TOTPSecret(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	h.Write([]byte(u.PasswordHash))
	h.Write([]byte{0})
	h.Write(sealed)
	return h.Sum(nil), nil
}

// errNoSecretKey: two-factor sign-in needs the server's secret key
// (Deps.Secrets), which is missing.
var errNoSecretKey = errors.New("secret key not loaded")

// newRecoveryCodes makes a fresh set of recovery codes for userID, hashed
// under the server's secret key.
func (s *server) newRecoveryCodes(userID int64) (display []string, hashes [][]byte, err error) {
	if s.Secrets == nil {
		return nil, nil, errNoSecretKey
	}
	return auth.NewRecoveryCodes(s.Secrets, userID)
}

// totpAAD binds a sealed TOTP secret to its user's row.
func totpAAD(userID int64) []byte { return []byte("totp:" + strconv.FormatInt(userID, 10)) }

// openTOTP decrypts a sealed TOTP secret of userID.
func (s *server) openTOTP(sealed []byte, userID int64) ([]byte, error) {
	if s.Secrets == nil {
		return nil, errNoSecretKey
	}
	return s.Secrets.Open(sealed, totpAAD(userID))
}

// checkSecondFactor checks code for userID: a 6-digit code from the
// authenticator app (each time step is accepted once) or an unused
// recovery code (then used up). Anything else is false.
func (s *server) checkSecondFactor(ctx context.Context, userID int64, code string) (bool, error) {
	switch {
	case validate.TOTPCode(code):
		sealed, last, err := s.Store.TOTPSecret(ctx, userID)
		if err != nil || sealed == nil {
			return false, err
		}
		secret, err := s.openTOTP(sealed, userID)
		if err != nil {
			return false, err
		}
		step, ok := auth.VerifyTOTP(secret, code, s.now(), last)
		if !ok {
			return false, nil
		}
		// Compare-and-set: the same code cannot pass twice, not even in two
		// requests at once.
		return s.Store.AdvanceTOTPStep(ctx, userID, step)
	case validate.RecoveryCode(code):
		if s.Secrets == nil {
			return false, errNoSecretKey
		}
		return s.Store.UseRecoveryCode(ctx, userID, auth.HashRecoveryCode(s.Secrets, userID, code))
	}
	return false, nil
}

// writeSecondFactorError answers an error from checkSecondFactor.
func (s *server) writeSecondFactorError(w http.ResponseWriter, where string, err error) {
	if errors.Is(err, errNoSecretKey) {
		writeError(w, http.StatusServiceUnavailable, "two-factor sign-in is unavailable: the server's secret key is not loaded")
		return
	}
	// Only the error, never the code or the secret.
	s.Logger.Error(where+": check two-factor code", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// wrongCodeMessage is the answer to a wrong code (clock skew is the usual cause).
const wrongCodeMessage = "wrong code; check that the time on your device is correct"

// handleLogin2FA is the second sign-in step: {challenge, code} or
// {challenge, recoveryCode} → a session, like POST /auth/login.
func (s *server) handleLogin2FA(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Requested-With") != "boxship" {
		writeError(w, http.StatusForbidden, "missing X-Requested-With header")
		return
	}
	var body struct {
		Challenge    string `json:"challenge"`
		Code         string `json:"code"`
		RecoveryCode string `json:"recoveryCode"`
	}
	if !decodeJSON(w, r, maxLoginBody, &body) {
		return
	}
	var code string
	switch {
	case body.Code != "" && body.RecoveryCode == "":
		if !validate.TOTPCode(body.Code) {
			writeFieldError(w, "code", "enter the 6-digit code from your authenticator app")
			return
		}
		code = body.Code
	case body.RecoveryCode != "" && body.Code == "":
		if !validate.RecoveryCode(body.RecoveryCode) {
			writeFieldError(w, "recoveryCode", "a recovery code looks like abcd-efgh-ij")
			return
		}
		code = body.RecoveryCode
	default:
		writeError(w, http.StatusBadRequest, "send either code or recoveryCode")
		return
	}

	const expired = "sign-in expired, start again"
	userID, fingerprint, ok := s.pending.Attempt(body.Challenge)
	if !ok {
		writeError(w, http.StatusUnauthorized, expired)
		return
	}
	user, err := s.Store.UserByID(r.Context(), userID)
	var current []byte
	if err == nil {
		current, err = s.credentialFingerprint(r.Context(), user)
	}
	if errors.Is(err, store.ErrNotFound) || (err == nil && (!user.TwoFactorEnabled || !bytes.Equal(current, fingerprint))) {
		// Deleted, or the password or two-factor secret changed (or 2FA
		// was turned off) since the password step: possibly by an admin
		// or the CLI in another process, so compare with the database.
		s.pending.Done(body.Challenge)
		writeError(w, http.StatusUnauthorized, expired)
		return
	}
	if err != nil {
		s.Logger.Error("login 2fa: look up user", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	// The password step did not clear the username|address key: a wrong
	// code counts as a failed sign-in like a wrong password. The account
	// key caps guesses against this secret from any number of addresses.
	key := loginLimitKey(user.Username, limitIP(r, s.Cfg.TrustedProxies))
	release, ok := s.acquireLimits(key, secondFactorLimitKey(user.ID))
	if !ok {
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	defer release()

	ok, err = s.checkSecondFactor(r.Context(), user.ID, code)
	if err != nil {
		s.writeSecondFactorError(w, "login 2fa", err)
		return
	}
	if !ok {
		s.Limiter.Fail(key)
		s.Limiter.Fail(secondFactorLimitKey(user.ID))
		writeError(w, http.StatusUnauthorized, wrongCodeMessage)
		return
	}
	s.pending.Done(body.Challenge)
	s.Limiter.Reset(key)
	s.Limiter.Reset(secondFactorLimitKey(user.ID))

	token, csrf, err := s.Sessions.CreateForPassword(r.Context(), user)
	if errors.Is(err, auth.ErrPasswordChanged) {
		writeError(w, http.StatusUnauthorized, expired)
		return
	}
	if err != nil {
		s.Logger.Error("login 2fa: create session", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out, err := s.sessionJSONFor(r.Context(), user, csrf)
	if err != nil {
		s.Logger.Error("login 2fa: count recovery codes", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.setSessionCookie(w, r, token, s.sessionMaxAge())
	writeJSON(w, http.StatusOK, out)
}
