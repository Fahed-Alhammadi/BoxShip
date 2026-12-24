package server

import (
	"context"
	"encoding/json"
	"io"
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
	"github.com/fahed-alhammadi/boxship/internal/store"
)

const testPassword = "correct horse battery"

func newTestHandler(t *testing.T, mutate func(*Deps)) http.Handler {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(context.Background(), "Admin", hash, true); err != nil {
		t.Fatal(err)
	}
	d := Deps{
		Cfg:      config.Config{},
		Store:    st,
		Sessions: &auth.Sessions{Store: st},
		Limiter:  &auth.LoginLimiter{},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if mutate != nil {
		mutate(&d)
	}
	return New(d)
}

func do(h http.Handler, method, path, body string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "192.0.2.1:5555"
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var xrw = map[string]string{"X-Requested-With": "boxship"}

func login(h http.Handler, user, pw string, extra map[string]string) *httptest.ResponseRecorder {
	hdr := map[string]string{"X-Requested-With": "boxship"}
	for k, v := range extra {
		hdr[k] = v
	}
	return do(h, "POST", "/api/auth/login", `{"username":"`+user+`","password":"`+pw+`"}`, hdr)
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "boxship_session" {
			return c
		}
	}
	t.Fatal("no boxship_session cookie")
	return nil
}

// TestHealthNoAuth: /api/health answers without a session but names the
// version only to a signed-in caller (a stale or forged cookie gets none).
func TestHealthNoAuth(t *testing.T) {
	h := newTestHandler(t, nil)
	health := func(cookies ...*http.Cookie) map[string]string {
		t.Helper()
		rec := do(h, "GET", "/api/health", "", nil, cookies...)
		if rec.Code != 200 {
			t.Fatalf("code %d", rec.Code)
		}
		var m map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		if m["status"] != "ok" {
			t.Fatalf("body %s", rec.Body)
		}
		return m
	}
	if m := health(); m["version"] != "" {
		t.Fatalf("anonymous health tells the version: %v", m)
	}
	if m := health(&http.Cookie{Name: "boxship_session", Value: "made-up"}); m["version"] != "" {
		t.Fatalf("a made-up cookie gets the version: %v", m)
	}
	c := sessionCookie(t, login(h, "admin", testPassword, nil))
	if m := health(c); m["version"] == "" {
		t.Fatalf("signed-in health has no version: %v", m)
	}
}

func TestLoginSuccessSetsCookieAndReturnsCSRF(t *testing.T) {
	rec := login(newTestHandler(t, nil), "admin", testPassword, nil)
	if rec.Code != 200 {
		t.Fatalf("code %d body %s", rec.Code, rec.Body)
	}
	var resp struct {
		User struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
			IsAdmin  bool   `json:"isAdmin"`
		} `json:"user"`
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.User.Username != "Admin" || !resp.User.IsAdmin || resp.User.ID == 0 || resp.CSRFToken == "" {
		t.Fatalf("resp %+v", resp)
	}
	c := sessionCookie(t, rec)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge != 604800 || c.Value == "" {
		t.Fatalf("cookie %+v", c)
	}
	if strings.Contains(rec.Body.String(), "passwordHash") || strings.Contains(rec.Body.String(), "argon") {
		t.Fatal("leaks hash")
	}
}

func TestLoginUnknownUserAndWrongPasswordSameResponse(t *testing.T) {
	h := newTestHandler(t, nil)
	a := login(h, "admin", "wrong password!!", nil)
	b := login(h, "nobody", "wrong password!!", nil)
	if a.Code != 401 || b.Code != 401 || a.Body.String() != b.Body.String() {
		t.Fatalf("%d %q vs %d %q", a.Code, a.Body, b.Code, b.Body)
	}
	if !strings.Contains(a.Body.String(), "invalid username or password") {
		t.Fatalf("body %s", a.Body)
	}
}

func TestLoginRateLimited(t *testing.T) {
	h := newTestHandler(t, nil)
	for i := 0; i < 5; i++ {
		if rec := login(h, "admin", "wrong password!!", nil); rec.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	rec := login(h, "ADMIN", testPassword, nil)
	if rec.Code != 429 || !strings.Contains(rec.Body.String(), "too many failed attempts") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestLoginRateLimitHoldsUnderConcurrency(t *testing.T) {
	h := newTestHandler(t, nil)
	const n = 20
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- login(h, "admin", "wrong password!!", nil).Code
		}()
	}
	wg.Wait()
	close(codes)
	var c401, c429 int
	for c := range codes {
		switch c {
		case 401:
			c401++
		case 429:
			c429++
		default:
			t.Fatalf("unexpected status %d", c)
		}
	}
	if c401 > 5 || c401+c429 != n {
		t.Fatalf("401s=%d 429s=%d, want at most 5 verified guesses", c401, c429)
	}
	if rec := login(h, "admin", testPassword, nil); rec.Code != 429 {
		t.Fatalf("correct password after burst: %d", rec.Code)
	}
}

func TestLoginRequiresRequestedWithHeader(t *testing.T) {
	rec := do(newTestHandler(t, nil), "POST", "/api/auth/login", `{"username":"admin","password":"`+testPassword+`"}`, nil)
	if rec.Code != 403 {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestLoginBadBody(t *testing.T) {
	rec := do(newTestHandler(t, nil), "POST", "/api/auth/login", `{nope`, xrw)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid request body") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestMeRequiresSession(t *testing.T) {
	h := newTestHandler(t, nil)
	rec := do(h, "GET", "/api/auth/me", "", nil)
	if rec.Code != 401 || !strings.Contains(rec.Body.String(), "not signed in") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	c := sessionCookie(t, login(h, "admin", testPassword, nil))
	rec = do(h, "GET", "/api/auth/me", "", nil, c)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"csrfToken"`) || !strings.Contains(rec.Body.String(), `"username":"Admin"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestPostWithoutCSRFRejected(t *testing.T) {
	h := newTestHandler(t, nil)
	lr := login(h, "admin", testPassword, nil)
	c := sessionCookie(t, lr)
	var resp struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(lr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}

	if rec := do(h, "POST", "/api/auth/logout", "", nil, c); rec.Code != 403 || !strings.Contains(rec.Body.String(), "invalid csrf token") {
		t.Fatalf("no header: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/api/auth/logout", "", map[string]string{"X-CSRF-Token": "wrong"}, c); rec.Code != 403 {
		t.Fatalf("wrong header: %d", rec.Code)
	}
	rec := do(h, "POST", "/api/auth/logout", "", map[string]string{"X-CSRF-Token": resp.CSRFToken}, c)
	if rec.Code != 204 {
		t.Fatalf("logout: %d", rec.Code)
	}
	cleared := sessionCookie(t, rec)
	if cleared.MaxAge >= 0 || cleared.Value != "" || !cleared.HttpOnly {
		t.Fatalf("cookie not cleared: %+v", cleared)
	}
	if rec := do(h, "GET", "/api/auth/me", "", nil, c); rec.Code != 401 {
		t.Fatalf("me after logout: %d", rec.Code)
	}
}

func TestUnknownAPIRoute(t *testing.T) {
	h := newTestHandler(t, nil)
	if rec := do(h, "GET", "/api/nope", "", nil); rec.Code != 401 {
		t.Fatalf("unauth: %d", rec.Code)
	}
	c := sessionCookie(t, login(h, "admin", testPassword, nil))
	rec := do(h, "GET", "/api/nope", "", nil, c)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"error":"not found"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestNilUIGives404(t *testing.T) {
	if rec := do(newTestHandler(t, nil), "GET", "/", "", nil); rec.Code != 404 {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestSecureCookieAuto(t *testing.T) {
	h := newTestHandler(t, nil)
	if c := sessionCookie(t, login(h, "admin", testPassword, nil)); c.Secure {
		t.Fatal("plain request should not be Secure")
	}
	c := sessionCookie(t, login(h, "admin", testPassword, map[string]string{"X-Forwarded-Proto": "https"}))
	if !c.Secure {
		t.Fatal("forwarded https should be Secure")
	}
}

func TestSecureCookieAlwaysAndNever(t *testing.T) {
	h := newTestHandler(t, func(d *Deps) { d.Cfg.SecureCookies = config.SecureAlways })
	if !sessionCookie(t, login(h, "admin", testPassword, nil)).Secure {
		t.Fatal("always should be Secure")
	}
	h = newTestHandler(t, func(d *Deps) { d.Cfg.SecureCookies = config.SecureNever })
	if sessionCookie(t, login(h, "admin", testPassword, map[string]string{"X-Forwarded-Proto": "https"})).Secure {
		t.Fatal("never should not be Secure")
	}
}

func TestSecurityHeadersPresent(t *testing.T) {
	rec := do(newTestHandler(t, nil), "GET", "/api/health", "", nil)
	want := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "same-origin",
		"Content-Security-Policy": "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; connect-src 'self'",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q", k, got)
		}
	}
}

// When a request slides the session's expiry, the cookie must be re-sent with
// a fresh lifetime, or an active user is still signed out when the first
// cookie expires.
func TestSessionCookieRefreshedWhenSessionSlides(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	h := newTestHandler(t, func(d *Deps) { d.Sessions.Now = clock })
	c := sessionCookie(t, login(h, "admin", testPassword, nil))

	// Within the slide interval: no new cookie.
	rec := do(h, "GET", "/api/auth/me", "", nil, c)
	if rec.Code != 200 {
		t.Fatalf("me %d", rec.Code)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("cookie re-sent without a slide: %v", rec.Result().Cookies())
	}

	mu.Lock()
	now = now.Add(2 * 24 * time.Hour)
	mu.Unlock()
	rec = do(h, "GET", "/api/auth/me", "", nil, c)
	if rec.Code != 200 {
		t.Fatalf("me after 2 days %d", rec.Code)
	}
	got := sessionCookie(t, rec)
	if got.Value != c.Value || got.MaxAge != 7*24*60*60 || !got.HttpOnly || got.SameSite != http.SameSiteStrictMode {
		t.Fatalf("refreshed cookie %+v", got)
	}
}

// With every verification slot taken, a sign-in is refused with 503 after
// verifyWait instead of waiting for as long as the client does.
func TestLoginBusyWhenVerifySlotsFull(t *testing.T) {
	old := verifyWait
	verifyWait = 50 * time.Millisecond
	t.Cleanup(func() { verifyWait = old })
	s := &server{
		Deps:          Deps{Limiter: &auth.LoginLimiter{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		verifySem:     make(chan struct{}, 1),
		loginAttempts: newAttemptLimiter(loginAttemptBurst, loginAttemptInterval, loginAttemptClients),
	}
	s.verifySem <- struct{}{} // every slot busy
	rec := do(http.HandlerFunc(s.handleLogin), "POST", "/api/auth/login",
		`{"username":"admin","password":"x"}`, xrw)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("code %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

// API answers are never cached (some hold secrets); the UI's files may be
// (auth-access-9).
func TestAPIAnswersAreNotCached(t *testing.T) {
	h := newTestHandler(t, func(d *Deps) {
		d.UI = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	})
	rec := login(h, "admin", testPassword, nil)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("login: %q", got)
	}
	if got := do(h, "GET", "/api/auth/me", "", nil, sessionCookie(t, rec)).Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("me: %q", got)
	}
	if got := do(h, "GET", "/assets/app.js", "", nil).Header().Get("Cache-Control"); got != "" {
		t.Fatalf("UI file: %q", got)
	}
}

// A password reset while a sign-in with the old password is being checked
// leaves no session behind (auth-access-7). The write lock held here stops
// the sign-in at the point where it stores its session.
func TestLoginDuringPasswordReset(t *testing.T) {
	e := newAccessEnv(t, nil)
	ctx := context.Background()
	conn, err := e.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	code := make(chan int, 1)
	go func() { code <- login(e.h, "bob", testPassword, nil).Code }()
	time.Sleep(1500 * time.Millisecond) // the password check is over
	for _, q := range []string{`UPDATE users SET password_hash = 'changed' WHERE username = 'bob'`,
		`DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE username = 'bob')`, `COMMIT`} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if got := <-code; got != http.StatusUnauthorized {
		t.Fatalf("sign-in with the old password: %d", got)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE user_id = ?`, e.bobID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d sessions left, %v", n, err)
	}
}
