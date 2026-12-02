package server

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// b4Env is a server with an admin and a regular user "bob", a secret box,
// a settable clock and a captured log.
type b4Env struct {
	h     http.Handler
	st    *store.Store
	box   *secret.Box
	now   time.Time
	mu    sync.Mutex
	log   *bytes.Buffer
	bobID int64
	admID int64
	srv   *server
}

type b4SyncBuffer struct {
	mu sync.Mutex
	b  *bytes.Buffer
}

func (w *b4SyncBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func b4NewEnv(t *testing.T, mutate func(*Deps)) *b4Env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hash, _ := auth.HashPassword(testPassword)
	adm, err := st.CreateUser(context.Background(), "admin", hash, true)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser(context.Background(), "bob", hash, false)
	if err != nil {
		t.Fatal(err)
	}
	box, err := secret.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := &b4Env{st: st, box: box, now: time.Unix(1_800_000_000, 0), log: &bytes.Buffer{}, bobID: bob.ID, admID: adm.ID}
	d := Deps{
		Cfg: config.Config{}, Store: st, Sessions: &auth.Sessions{Store: st}, Limiter: &auth.LoginLimiter{Max: 100},
		Logger:  slog.New(slog.NewTextHandler(&b4SyncBuffer{b: e.log}, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Secrets: box,
		Now:     e.clock,
	}
	if mutate != nil {
		mutate(&d)
	}
	e.srv, e.h = newServer(d)
	return e
}

func (e *b4Env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *b4Env) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

// b4Login signs in with the password only; the response is either a
// session or a two-factor challenge.
func b4Login(t *testing.T, e *b4Env, user string) (session, string) {
	t.Helper()
	rec := login(e.h, user, testPassword, nil)
	if rec.Code != 200 {
		t.Fatalf("login %s: %d %s", user, rec.Code, rec.Body)
	}
	var resp struct {
		CSRFToken string `json:"csrfToken"`
		TwoFactor *struct {
			Challenge string `json:"challenge"`
			ExpiresIn int    `json:"expiresIn"`
		} `json:"twoFactor"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.TwoFactor != nil {
		for _, c := range rec.Result().Cookies() {
			if c.Name == sessionCookieName {
				t.Fatal("cookie set before the second step")
			}
		}
		if resp.TwoFactor.ExpiresIn != 300 || resp.TwoFactor.Challenge == "" {
			t.Fatalf("challenge %s", rec.Body)
		}
		return session{}, resp.TwoFactor.Challenge
	}
	return session{cookie: sessionCookie(t, rec), csrf: resp.CSRFToken}, ""
}

// b4Code is the current authenticator code for secret.
func (e *b4Env) b4Code(secret []byte) string { return auth.TOTPCode(secret, e.clock()) }

// b4Enable2FA turns two-factor sign-in on for a signed-in user through the
// API and returns the secret and the recovery codes.
func b4Enable2FA(t *testing.T, e *b4Env, s session) ([]byte, []string) {
	t.Helper()
	rec := s.do(e.h, "POST", "/api/account/two-factor/setup", `{"password":"`+testPassword+`"}`)
	if rec.Code != 200 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("setup response may be cached")
	}
	var setup struct{ Secret, URI, QR string }
	_ = json.Unmarshal(rec.Body.Bytes(), &setup)
	sec, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	if err != nil || len(sec) != 20 {
		t.Fatalf("secret %q: %v", setup.Secret, err)
	}
	if !strings.HasPrefix(setup.URI, "otpauth://totp/BoxShip:") || !strings.Contains(setup.URI, "secret="+setup.Secret) {
		t.Fatalf("uri %s", setup.URI)
	}
	if !strings.HasPrefix(setup.QR, "data:image/png;base64,") {
		t.Fatalf("qr %.40s", setup.QR)
	}
	rec = s.do(e.h, "POST", "/api/account/two-factor/enable", `{"code":"`+e.b4Code(sec)+`"}`)
	if rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.RecoveryCodes) != 10 {
		t.Fatalf("codes %v", out.RecoveryCodes)
	}
	// The code used to enable is spent: move to the next time step.
	e.advance(30 * time.Second)
	return sec, out.RecoveryCodes
}

func b4Me(t *testing.T, e *b4Env, s session) (int, userJSON) {
	t.Helper()
	rec := s.do(e.h, "GET", "/api/auth/me", "")
	var me struct {
		User userJSON `json:"user"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	return rec.Code, me.User
}

func b4WantField(t *testing.T, rec *httptest.ResponseRecorder, code int, field string) {
	t.Helper()
	var body struct{ Error, Field string }
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != code || body.Field != field {
		t.Fatalf("want %d field %q, got %d %s", code, field, rec.Code, rec.Body)
	}
}

func TestTwoFactorSetupNeedsPassword(t *testing.T) {
	e := b4NewEnv(t, nil)
	bob, _ := b4Login(t, e, "bob")
	rec := bob.do(e.h, "POST", "/api/account/two-factor/setup", `{"password":"wrong password!!"}`)
	b4WantField(t, rec, 400, "password")
	// A wrong password does not sign the browser out.
	if code, _ := b4Me(t, e, bob); code != 200 {
		t.Fatalf("me after wrong password: %d", code)
	}
	if p, _ := e.st.TOTPPending(context.Background(), e.bobID); p != nil {
		t.Fatal("pending secret stored without the password")
	}
}

func TestTwoFactorEnableNeedsCode(t *testing.T) {
	e := b4NewEnv(t, nil)
	bob, _ := b4Login(t, e, "bob")
	// No setup yet.
	if rec := bob.do(e.h, "POST", "/api/account/two-factor/enable", `{"code":"123456"}`); rec.Code != 409 {
		t.Fatalf("enable without setup: %d %s", rec.Code, rec.Body)
	}
	rec := bob.do(e.h, "POST", "/api/account/two-factor/setup", `{"password":"`+testPassword+`"}`)
	var setup struct{ Secret string }
	_ = json.Unmarshal(rec.Body.Bytes(), &setup)
	sec, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	wrong := auth.TOTPCode(sec, e.clock().Add(5*time.Minute))
	b4WantField(t, bob.do(e.h, "POST", "/api/account/two-factor/enable", `{"code":"`+wrong+`"}`), 400, "code")
	b4WantField(t, bob.do(e.h, "POST", "/api/account/two-factor/enable", `{"code":"12a456"}`), 400, "code")
	if _, me := b4Me(t, e, bob); me.TwoFactorEnabled {
		t.Fatal("enabled by a wrong code")
	}
	if rec := bob.do(e.h, "POST", "/api/account/two-factor/enable", `{"code":"`+e.b4Code(sec)+`"}`); rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body)
	}
	if _, me := b4Me(t, e, bob); !me.TwoFactorEnabled || me.RecoveryCodesLeft != 10 {
		t.Fatalf("me %+v", me)
	}
	// The secret is sealed and bound to bob's row.
	sealed, _, _ := e.st.TOTPSecret(context.Background(), e.bobID)
	if bytes.Contains(sealed, sec) {
		t.Fatal("secret stored in plain")
	}
	if got, err := e.box.Open(sealed, []byte("totp:"+b4Itoa(e.bobID))); err != nil || !bytes.Equal(got, sec) {
		t.Fatalf("open with bob's AAD: %v", err)
	}
	if _, err := e.box.Open(sealed, []byte("totp:"+b4Itoa(e.admID))); err == nil {
		t.Fatal("opens for another user")
	}
	// Setting up again while on is refused.
	if rec := bob.do(e.h, "POST", "/api/account/two-factor/setup", `{"password":"`+testPassword+`"}`); rec.Code != 409 {
		t.Fatalf("setup while on: %d", rec.Code)
	}
}

func b4Itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestTwoFactorSetupWithoutSecretKey(t *testing.T) {
	e := b4NewEnv(t, func(d *Deps) { d.Secrets = nil })
	bob, _ := b4Login(t, e, "bob")
	if rec := bob.do(e.h, "POST", "/api/account/two-factor/setup", `{"password":"`+testPassword+`"}`); rec.Code != 503 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestTwoFactorDisableNeedsPasswordAndCode(t *testing.T) {
	e := b4NewEnv(t, nil)
	bob, _ := b4Login(t, e, "bob")
	sec, _ := b4Enable2FA(t, e, bob)
	b4WantField(t, bob.do(e.h, "POST", "/api/account/two-factor/disable", `{"password":"`+testPassword+`"}`), 400, "code")
	b4WantField(t, bob.do(e.h, "POST", "/api/account/two-factor/disable",
		`{"password":"wrong password!!","code":"`+e.b4Code(sec)+`"}`), 400, "password")
	b4WantField(t, bob.do(e.h, "POST", "/api/account/two-factor/disable",
		`{"password":"`+testPassword+`","code":"000000"}`), 400, "code")
	if rec := bob.do(e.h, "POST", "/api/account/two-factor/disable",
		`{"password":"`+testPassword+`","code":"`+e.b4Code(sec)+`"}`); rec.Code != 204 {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if _, me := b4Me(t, e, bob); me.TwoFactorEnabled || me.RecoveryCodesLeft != 0 {
		t.Fatalf("me %+v", me)
	}
	if rec := bob.do(e.h, "POST", "/api/account/two-factor/disable", `{"password":"`+testPassword+`","code":"123456"}`); rec.Code != 409 {
		t.Fatalf("disable while off: %d", rec.Code)
	}
	// Signing in needs only the password again.
	if s, ch := b4Login(t, e, "bob"); ch != "" || s.cookie == nil {
		t.Fatal("still two-step")
	}
}

func TestRegenerateRecoveryCodes(t *testing.T) {
	e := b4NewEnv(t, nil)
	bob, _ := b4Login(t, e, "bob")
	_, old := b4Enable2FA(t, e, bob)
	// A recovery code counts as the second factor here, and is used up.
	b4WantField(t, bob.do(e.h, "POST", "/api/account/two-factor/recovery-codes", `{"password":"wrong password!!","code":"`+old[0]+`"}`), 400, "password")
	rec := bob.do(e.h, "POST", "/api/account/two-factor/recovery-codes", `{"password":"`+testPassword+`","code":"`+old[0]+`"}`)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("regenerate: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.RecoveryCodes) != 10 || out.RecoveryCodes[0] == old[0] {
		t.Fatalf("codes %v", out.RecoveryCodes)
	}
	// Old codes are void, new ones work.
	b4WantField(t, bob.do(e.h, "POST", "/api/account/two-factor/recovery-codes", `{"password":"`+testPassword+`","code":"`+old[1]+`"}`), 400, "code")
	if rec := bob.do(e.h, "POST", "/api/account/two-factor/recovery-codes", `{"password":"`+testPassword+`","code":"`+strings.ToUpper(out.RecoveryCodes[1])+`"}`); rec.Code != 200 {
		t.Fatalf("new code: %d %s", rec.Code, rec.Body)
	}
}

func TestChangePasswordRevokesOtherSessions(t *testing.T) {
	e := b4NewEnv(t, nil)
	bob, _ := b4Login(t, e, "bob")
	other, _ := b4Login(t, e, "bob")
	const newPw = "a brand new passphrase"
	b4WantField(t, bob.do(e.h, "POST", "/api/account/password", `{"current":"wrong password!!","new":"`+newPw+`"}`), 400, "current")
	b4WantField(t, bob.do(e.h, "POST", "/api/account/password", `{"current":"`+testPassword+`","new":"short"}`), 400, "new")
	b4WantField(t, bob.do(e.h, "POST", "/api/account/password", `{"current":"`+testPassword+`","new":"`+testPassword+`"}`), 400, "new")
	b4WantField(t, bob.do(e.h, "POST", "/api/account/password", `{"current":"`+testPassword+`","new":"change-me-to-a-long-password"}`), 400, "new")
	if code, _ := b4Me(t, e, other); code != 200 {
		t.Fatal("failed attempts ended a session")
	}
	rec := bob.do(e.h, "POST", "/api/account/password", `{"current":"`+testPassword+`","new":"`+newPw+`"}`)
	if rec.Code != 200 {
		t.Fatalf("change: %d %s", rec.Code, rec.Body)
	}
	if code, _ := b4Me(t, e, bob); code != 200 {
		t.Fatal("current session ended")
	}
	if code, _ := b4Me(t, e, other); code != 401 {
		t.Fatalf("other session: %d", code)
	}
	if rec := login(e.h, "bob", testPassword, nil); rec.Code != 401 {
		t.Fatal("old password still works")
	}
	if rec := login(e.h, "bob", newPw, nil); rec.Code != 200 {
		t.Fatal("new password refused")
	}
}

func TestForcedPasswordChangeClearsFlag(t *testing.T) {
	e := b4NewEnv(t, nil)
	bob, _ := b4Login(t, e, "bob")
	u, _ := e.st.UserByID(context.Background(), e.bobID)
	if err := e.st.SetPassword(context.Background(), e.bobID, u.PasswordHash, true); err != nil {
		t.Fatal(err)
	}
	if rec := bob.do(e.h, "GET", "/api/hosts", ""); rec.Code != 403 {
		t.Fatalf("gate: %d", rec.Code)
	}
	rec := bob.do(e.h, "POST", "/api/account/password", `{"current":"`+testPassword+`","new":"a brand new passphrase"}`)
	var out struct {
		User userJSON `json:"user"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || out.User.MustChangePassword || out.User.Username != "bob" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if _, me := b4Me(t, e, bob); me.MustChangePassword {
		t.Fatal("flag kept")
	}
}

func TestDeleteAccount(t *testing.T) {
	e := b4NewEnv(t, nil)
	adm, _ := b4Login(t, e, "admin")
	// The only admin cannot delete themselves.
	rec := adm.do(e.h, "DELETE", "/api/account", `{"password":"`+testPassword+`"}`)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "only administrator") {
		t.Fatalf("last admin: %d %s", rec.Code, rec.Body)
	}

	bob, _ := b4Login(t, e, "bob")
	other, _ := b4Login(t, e, "bob")
	b4WantField(t, bob.do(e.h, "DELETE", "/api/account", `{"password":"wrong password!!"}`), 400, "password")
	rec = bob.do(e.h, "DELETE", "/api/account", `{"password":"`+testPassword+`"}`)
	if rec.Code != 204 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	c := rec.Result().Cookies()
	if len(c) != 1 || c[0].Name != sessionCookieName || c[0].MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %v", c)
	}
	if _, err := e.st.UserByID(context.Background(), e.bobID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("user kept: %v", err)
	}
	if code, _ := b4Me(t, e, other); code != 401 {
		t.Fatalf("other session: %d", code)
	}
	// With a second admin, an admin may leave.
	hash, _ := auth.HashPassword(testPassword)
	if _, err := e.st.CreateUser(context.Background(), "admin2", hash, true); err != nil {
		t.Fatal(err)
	}
	if rec := adm.do(e.h, "DELETE", "/api/account", `{"password":"`+testPassword+`"}`); rec.Code != 204 {
		t.Fatalf("admin delete: %d %s", rec.Code, rec.Body)
	}
}

func TestDeleteAccountWithTwoFactorNeedsCode(t *testing.T) {
	e := b4NewEnv(t, nil)
	bob, _ := b4Login(t, e, "bob")
	sec, _ := b4Enable2FA(t, e, bob)
	b4WantField(t, bob.do(e.h, "DELETE", "/api/account", `{"password":"`+testPassword+`"}`), 400, "code")
	if rec := bob.do(e.h, "DELETE", "/api/account", `{"password":"`+testPassword+`","code":"`+e.b4Code(sec)+`"}`); rec.Code != 204 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestAccountRoutesNeedCSRF(t *testing.T) {
	e := b4NewEnv(t, nil)
	bob, _ := b4Login(t, e, "bob")
	for _, c := range [][2]string{
		{"POST", "/api/account/password"},
		{"POST", "/api/account/two-factor/setup"},
		{"POST", "/api/account/two-factor/enable"},
		{"POST", "/api/account/two-factor/disable"},
		{"POST", "/api/account/two-factor/recovery-codes"},
		{"DELETE", "/api/account"},
	} {
		rec := do(e.h, c[0], c[1], `{"password":"`+testPassword+`"}`, nil, bob.cookie)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "csrf") {
			t.Errorf("%s %s without CSRF: %d %s", c[0], c[1], rec.Code, rec.Body)
		}
		if rec := do(e.h, c[0], c[1], `{}`, nil); rec.Code != 401 {
			t.Errorf("%s %s without session: %d", c[0], c[1], rec.Code)
		}
	}
	if _, err := e.st.UserByID(context.Background(), e.bobID); err != nil {
		t.Fatal("deleted without CSRF")
	}
}

// Security review: turning two-factor sign-in on or off left the user's
// other (possibly stolen) sessions alive.
func TestTwoFactorEnableDisableEndOtherSessions(t *testing.T) {
	e := b4NewEnv(t, nil)
	stolen, _ := b4Login(t, e, "bob")
	mine, _ := b4Login(t, e, "bob")
	sec, _ := b4Enable2FA(t, e, mine)
	if code, _ := b4Me(t, e, stolen); code != 401 {
		t.Fatalf("other session after enabling: %d", code)
	}
	if code, _ := b4Me(t, e, mine); code != 200 {
		t.Fatalf("own session after enabling: %d", code)
	}

	_, ch := b4Login(t, e, "bob")
	rec := b4Second(e, ch, "code", e.b4Code(sec))
	var out struct{ CSRFToken string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	other := session{cookie: sessionCookie(t, rec), csrf: out.CSRFToken}
	e.advance(30 * time.Second)
	if rec := mine.do(e.h, "POST", "/api/account/two-factor/disable",
		`{"password":"`+testPassword+`","code":"`+e.b4Code(sec)+`"}`); rec.Code != 204 {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if code, _ := b4Me(t, e, other); code != 401 {
		t.Fatalf("other session after disabling: %d", code)
	}
	if code, _ := b4Me(t, e, mine); code != 200 {
		t.Fatalf("own session after disabling: %d", code)
	}
}

func TestAccountPasswordGuessesLimited(t *testing.T) {
	e := b4NewEnv(t, func(d *Deps) { d.Limiter = &auth.LoginLimiter{Max: 3} })
	bob, _ := b4Login(t, e, "bob")
	for range 3 {
		b4WantField(t, bob.do(e.h, "POST", "/api/account/two-factor/setup", `{"password":"wrong password!!"}`), 400, "password")
	}
	if rec := bob.do(e.h, "POST", "/api/account/two-factor/setup", `{"password":"`+testPassword+`"}`); rec.Code != 429 {
		t.Fatalf("after 3 failures: %d %s", rec.Code, rec.Body)
	}
}
