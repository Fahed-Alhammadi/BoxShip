package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

const maxLoginBody = 4 << 10

type userJSON struct {
	ID                 int64  `json:"id"`
	Username           string `json:"username"`
	IsAdmin            bool   `json:"isAdmin"`
	MustChangePassword bool   `json:"mustChangePassword"`
	TwoFactorEnabled   bool   `json:"twoFactorEnabled"`
	// RecoveryCodesLeft is the number of unused two-factor recovery codes
	// (0 when two-factor sign-in is off).
	RecoveryCodesLeft int `json:"recoveryCodesLeft"`
	// Optional details, "" when not set.
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Email     string `json:"email"`
}

type sessionJSON struct {
	User      userJSON `json:"user"`
	CSRFToken string   `json:"csrfToken"`
}

func newUserJSON(u store.User) userJSON {
	return userJSON{ID: u.ID, Username: u.Username, IsAdmin: u.IsAdmin,
		MustChangePassword: u.MustChangePassword, TwoFactorEnabled: u.TwoFactorEnabled,
		FirstName: u.FirstName, LastName: u.LastName, Email: u.Email}
}

func newSessionJSON(u store.User, csrf string) sessionJSON {
	return sessionJSON{User: newUserJSON(u), CSRFToken: csrf}
}

// sessionJSONFor is newSessionJSON with RecoveryCodesLeft filled in.
func (s *server) sessionJSONFor(ctx context.Context, u store.User, csrf string) (sessionJSON, error) {
	out := newSessionJSON(u, csrf)
	if u.TwoFactorEnabled {
		n, err := s.Store.RecoveryCodesLeft(ctx, u.ID)
		if err != nil {
			return sessionJSON{}, err
		}
		out.User.RecoveryCodesLeft = n
	}
	return out, nil
}

func (s *server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.secureCookie(r),
	})
}

// msgBadLogin answers every failed password step: wrong password, unknown
// user and invalid username alike.
const msgBadLogin = "invalid username or password"

// loginLimitKey keys failed sign-ins (password and code step) per username
// and client group (limitIP). Callers pass a validated username, so the key
// holds no "|" beyond the separators and stays apart from the other key
// families ("#AGENT|", "2fa|", "account|").
func loginLimitKey(username, clientGroup string) string {
	return "login|" + strings.ToLower(username) + "|" + clientGroup
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Requested-With") != "boxship" {
		writeError(w, http.StatusForbidden, "missing X-Requested-With header")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// A username that no account can have is refused like an unknown user
	// (same 401, same argon2 work below) without touching the limiter, so
	// arbitrary client text never becomes a limiter key.
	valid := validate.Username(body.Username)
	var key string
	if valid {
		key = loginLimitKey(body.Username, limitIP(r, s.Cfg.TrustedProxies))
		// Reserve an attempt: failures plus in-flight attempts never exceed
		// the limit, so concurrent requests cannot get extra password guesses.
		if !s.Limiter.Acquire(key) {
			writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
			return
		}
		defer s.Limiter.Release(key)
	}

	// Every attempt that would spend an argon2 verification (valid, unknown
	// and malformed usernames alike) counts against the client's group, so
	// changing the username on each request cannot keep the slots busy for
	// everyone.
	if ok, after := s.loginAttempts.Allow(limitIP(r, s.Cfg.TrustedProxies)); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(after/time.Second)+1))
		writeError(w, http.StatusTooManyRequests, "too many sign-in attempts from your address, try again shortly")
		return
	}

	// Bound concurrent argon2 verifications. Give up if the client is gone, or
	// after verifyWait, so a flood of attempts cannot hang every sign-in.
	wait := time.NewTimer(verifyWait)
	defer wait.Stop()
	select {
	case s.verifySem <- struct{}{}:
		defer func() { <-s.verifySem }()
	case <-wait.C:
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "server busy, try again shortly")
		return
	case <-r.Context().Done():
		return
	}

	if !valid {
		auth.VerifyDummy(body.Password)
		writeError(w, http.StatusUnauthorized, msgBadLogin)
		return
	}
	user, err := s.Store.UserByUsername(r.Context(), body.Username)
	ok := false
	switch {
	case errors.Is(err, store.ErrNotFound):
		auth.VerifyDummy(body.Password)
	case err != nil:
		s.Logger.Error("login: look up user", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	default:
		ok, err = auth.VerifyPassword(user.PasswordHash, body.Password)
		if err != nil {
			s.Logger.Error("login: verify password", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
	}
	if !ok {
		s.Limiter.Fail(key)
		writeError(w, http.StatusUnauthorized, msgBadLogin)
		return
	}
	if user.TwoFactorEnabled {
		// The password was right: hand out a short-lived challenge for the
		// code step (login_2fa.go). No session and no cookie yet, and the
		// limiter key is cleared only after the second step.
		fingerprint, err := s.credentialFingerprint(r.Context(), user)
		if err != nil {
			s.Logger.Error("login: read two-factor state", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		challenge, err := s.pending.Create(user.ID, fingerprint)
		if errors.Is(err, auth.ErrPendingFull) {
			w.Header().Set("Retry-After", "5")
			writeError(w, http.StatusServiceUnavailable, "server busy, try again shortly")
			return
		}
		if err != nil {
			s.Logger.Error("login: start two-factor step", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"twoFactor": map[string]any{
			"challenge": challenge, "expiresIn": int(auth.PendingTTL / time.Second),
		}})
		return
	}
	s.Limiter.Reset(key)

	token, csrf, err := s.Sessions.CreateForPassword(r.Context(), user)
	if errors.Is(err, auth.ErrPasswordChanged) {
		writeError(w, http.StatusUnauthorized, msgBadLogin)
		return
	}
	if err != nil {
		s.Logger.Error("login: create session", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.setSessionCookie(w, r, token, s.sessionMaxAge())
	writeJSON(w, http.StatusOK, newSessionJSON(user, csrf))
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		if err := s.Sessions.Revoke(r.Context(), c.Value); err != nil {
			s.Logger.Error("logout: revoke session", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
	}
	s.setSessionCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r.Context())
	sess, _ := currentSession(r.Context())
	out, err := s.sessionJSONFor(r.Context(), user, sess.CSRFToken)
	if err != nil {
		s.Logger.Error("me: count recovery codes", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, out)
}
