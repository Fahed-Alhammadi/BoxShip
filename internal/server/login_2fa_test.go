package server

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/secret"
)

func b4Second(e *b4Env, challenge, field, code string) *httptest.ResponseRecorder {
	return do(e.h, "POST", "/api/auth/login/2fa", `{"challenge":"`+challenge+`","`+field+`":"`+code+`"}`, xrw)
}

// b4TwoFactorBob is an env where bob has two-factor sign-in on.
func b4TwoFactorBob(t *testing.T, mutate func(*Deps)) (*b4Env, []byte, []string) {
	t.Helper()
	e := b4NewEnv(t, mutate)
	bob, _ := b4Login(t, e, "bob")
	sec, codes := b4Enable2FA(t, e, bob)
	return e, sec, codes
}

func TestLogin2FATwoSteps(t *testing.T) {
	e, sec, _ := b4TwoFactorBob(t, nil)
	_, ch := b4Login(t, e, "bob")
	if ch == "" {
		t.Fatal("no challenge for a two-factor user")
	}
	if rec := b4Second(e, ch, "code", auth.TOTPCode(sec, e.clock().Add(10*time.Minute))); rec.Code != 401 ||
		!strings.Contains(rec.Body.String(), "wrong code") {
		t.Fatalf("wrong code: %d %s", rec.Code, rec.Body)
	}
	code := e.b4Code(sec)
	rec := b4Second(e, ch, "code", code)
	if rec.Code != 200 {
		t.Fatalf("second step: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		User      userJSON `json:"user"`
		CSRFToken string   `json:"csrfToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.User.Username != "bob" || !out.User.TwoFactorEnabled || out.User.RecoveryCodesLeft != 10 || out.CSRFToken == "" {
		t.Fatalf("body %s", rec.Body)
	}
	s := session{cookie: sessionCookie(t, rec), csrf: out.CSRFToken}
	if code, _ := b4Me(t, e, s); code != 200 {
		t.Fatal("session from the second step does not work")
	}
	// The challenge is spent.
	if rec := b4Second(e, ch, "code", code); rec.Code != 401 || !strings.Contains(rec.Body.String(), "sign-in expired") {
		t.Fatalf("challenge reused: %d %s", rec.Code, rec.Body)
	}
	// The same code is refused on a new sign-in (replay guard).
	_, ch2 := b4Login(t, e, "bob")
	if rec := b4Second(e, ch2, "code", code); rec.Code != 401 {
		t.Fatalf("replayed code: %d %s", rec.Code, rec.Body)
	}
	// One step later a fresh code works.
	e.advance(30 * time.Second)
	if rec := b4Second(e, ch2, "code", e.b4Code(sec)); rec.Code != 200 {
		t.Fatalf("next code: %d %s", rec.Code, rec.Body)
	}
}

func TestLogin2FAWrongPasswordSameAsWithout2FA(t *testing.T) {
	e, _, _ := b4TwoFactorBob(t, nil)
	a := login(e.h, "bob", "wrong password!!", nil)
	b := login(e.h, "admin", "wrong password!!", nil)
	c := login(e.h, "nobody", "wrong password!!", nil)
	if a.Code != 401 || a.Body.String() != b.Body.String() || a.Body.String() != c.Body.String() {
		t.Fatalf("%d %s / %s / %s", a.Code, a.Body, b.Body, c.Body)
	}
}

func TestLogin2FAExpiredChallenge(t *testing.T) {
	e, sec, _ := b4TwoFactorBob(t, nil)
	_, ch := b4Login(t, e, "bob")
	e.advance(5 * time.Minute)
	if rec := b4Second(e, ch, "code", e.b4Code(sec)); rec.Code != 401 || !strings.Contains(rec.Body.String(), "sign-in expired") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := b4Second(e, "made-up-challenge", "code", e.b4Code(sec)); rec.Code != 401 {
		t.Fatalf("unknown challenge: %d", rec.Code)
	}
}

func TestLogin2FARecoveryCodeOnce(t *testing.T) {
	e, _, codes := b4TwoFactorBob(t, nil)
	_, ch := b4Login(t, e, "bob")
	rec := b4Second(e, ch, "recoveryCode", strings.ToUpper(strings.ReplaceAll(codes[3], "-", "")))
	if rec.Code != 200 {
		t.Fatalf("recovery code: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		User userJSON `json:"user"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.User.RecoveryCodesLeft != 9 {
		t.Fatalf("left %d", out.User.RecoveryCodesLeft)
	}
	_, ch = b4Login(t, e, "bob")
	if rec := b4Second(e, ch, "recoveryCode", codes[3]); rec.Code != 401 {
		t.Fatalf("used code again: %d", rec.Code)
	}
}

func TestLogin2FAAttemptLimitPerChallenge(t *testing.T) {
	e, sec, _ := b4TwoFactorBob(t, nil)
	_, ch := b4Login(t, e, "bob")
	for range auth.PendingMaxAttempts {
		if rec := b4Second(e, ch, "code", "000000"); rec.Code != 401 {
			t.Fatalf("%d", rec.Code)
		}
	}
	if rec := b4Second(e, ch, "code", e.b4Code(sec)); rec.Code != 401 || !strings.Contains(rec.Body.String(), "sign-in expired") {
		t.Fatalf("after the attempts ran out: %d %s", rec.Code, rec.Body)
	}
}

func TestLogin2FALimiterCountsCodeFailures(t *testing.T) {
	e, sec, _ := b4TwoFactorBob(t, func(d *Deps) { d.Limiter = &auth.LoginLimiter{Max: 3} })
	_, ch := b4Login(t, e, "bob")
	for range 3 {
		b4Second(e, ch, "code", "000000")
	}
	// The account and address are now limited: the right code and the
	// password step are both refused.
	if rec := b4Second(e, ch, "code", e.b4Code(sec)); rec.Code != 429 {
		t.Fatalf("code after limit: %d %s", rec.Code, rec.Body)
	}
	if rec := login(e.h, "bob", testPassword, nil); rec.Code != 429 {
		t.Fatalf("password after limit: %d", rec.Code)
	}
}

func TestLogin2FABadRequests(t *testing.T) {
	e, sec, _ := b4TwoFactorBob(t, nil)
	_, ch := b4Login(t, e, "bob")
	code := e.b4Code(sec)
	if rec := do(e.h, "POST", "/api/auth/login/2fa", `{"challenge":"`+ch+`","code":"`+code+`"}`, nil); rec.Code != 403 {
		t.Fatalf("no X-Requested-With: %d", rec.Code)
	}
	for _, body := range []string{
		`{"challenge":"` + ch + `"}`,
		`{"challenge":"` + ch + `","code":"` + code + `","recoveryCode":"abcd-efgh-ij"}`,
		`{"challenge":"` + ch + `","code":"12345"}`,
		`{"challenge":"` + ch + `","recoveryCode":"abcd-efgh-i1"}`,
		`{"challenge":"` + ch + `","code":"` + code + `","extra":1}`,
	} {
		if rec := do(e.h, "POST", "/api/auth/login/2fa", body, xrw); rec.Code != 400 {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	// None of those used up an attempt: the challenge still works.
	if rec := b4Second(e, ch, "code", code); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestLogin2FANoSecretsInLogs(t *testing.T) {
	e, sec, codes := b4TwoFactorBob(t, nil)
	_, ch := b4Login(t, e, "bob")
	b4Second(e, ch, "code", "000000")
	b4Second(e, ch, "recoveryCode", codes[0])
	logs := e.log.String()
	secText := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sec)
	for _, s := range append([]string{secText, ch, testPassword, "000000"}, codes...) {
		if strings.Contains(logs, s) {
			t.Fatalf("log contains a secret %q:\n%s", s, logs)
		}
	}
}

func TestLogin2FATurnedOffMeanwhile(t *testing.T) {
	e, sec, _ := b4TwoFactorBob(t, nil)
	_, ch := b4Login(t, e, "bob")
	if err := e.st.DisableTOTP(t.Context(), e.bobID, false); err != nil {
		t.Fatal(err)
	}
	if rec := b4Second(e, ch, "code", e.b4Code(sec)); rec.Code != 401 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// b4ReqFrom posts body to path from the peer address ip.
func b4ReqFrom(e *b4Env, path, body, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.RemoteAddr = ip
	req.Header.Set("X-Requested-With", "boxship")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func b4ChallengeOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var r struct{ TwoFactor *struct{ Challenge string } }
	_ = json.Unmarshal(rec.Body.Bytes(), &r)
	if r.TwoFactor == nil {
		t.Fatalf("no challenge: %d %s", rec.Code, rec.Body)
	}
	return r.TwoFactor.Challenge
}

// Security review: wrong codes were limited only per username|address, so
// many addresses (one IPv6 /64) could test hundreds of codes per window.
func TestLogin2FACodeGuessesCappedPerAccount(t *testing.T) {
	e, sec, _ := b4TwoFactorBob(t, func(d *Deps) { d.Limiter = &auth.LoginLimiter{Max: 5} })
	checked := 0
	for i := range 40 {
		ip := fmt.Sprintf("[2001:db8:%x::1]:4444", i+1) // one /64 each: the per-address key never blocks
		ch := b4ChallengeOf(t, b4ReqFrom(e, "/api/auth/login", `{"username":"bob","password":"`+testPassword+`"}`, ip))
		for j := range 5 {
			rec := b4ReqFrom(e, "/api/auth/login/2fa", `{"challenge":"`+ch+`","code":"`+fmt.Sprintf("%06d", i*5+j)+`"}`, ip)
			if rec.Code == 401 && strings.Contains(rec.Body.String(), "wrong code") {
				checked++
			}
		}
	}
	if checked > 5 {
		t.Fatalf("%d codes checked against one account within a window, want at most 5", checked)
	}
	// Even the right code waits until the window has passed.
	ip := "198.51.100.200:1"
	ch := b4ChallengeOf(t, b4ReqFrom(e, "/api/auth/login", `{"username":"bob","password":"`+testPassword+`"}`, ip))
	if rec := b4ReqFrom(e, "/api/auth/login/2fa", `{"challenge":"`+ch+`","code":"`+e.b4Code(sec)+`"}`, ip); rec.Code != 429 {
		t.Fatalf("right code while the account is limited: %d %s", rec.Code, rec.Body)
	}
}

func TestAccountCodeGuessesShareTheAccountCap(t *testing.T) {
	e := b4NewEnv(t, func(d *Deps) { d.Limiter = &auth.LoginLimiter{Max: 5} })
	bob, _ := b4Login(t, e, "bob")
	sec, _ := b4Enable2FA(t, e, bob)
	// Five wrong codes at sign-in from five addresses...
	for i := range 5 {
		ip := fmt.Sprintf("203.0.113.%d:1", i+1)
		ch := b4ChallengeOf(t, b4ReqFrom(e, "/api/auth/login", `{"username":"bob","password":"`+testPassword+`"}`, ip))
		b4ReqFrom(e, "/api/auth/login/2fa", `{"challenge":"`+ch+`","code":"000000"}`, ip)
	}
	// ...and the account routes that check codes are limited too.
	for _, c := range [][2]string{
		{"POST", "/api/account/two-factor/disable"},
		{"POST", "/api/account/two-factor/recovery-codes"},
		{"DELETE", "/api/account"},
	} {
		rec := bob.do(e.h, c[0], c[1], `{"password":"`+testPassword+`","code":"`+e.b4Code(sec)+`"}`)
		if rec.Code != 429 {
			t.Errorf("%s %s: %d %s", c[0], c[1], rec.Code, rec.Body)
		}
	}
}

// Security review: one 2FA user signing in in a loop filled the global
// table and every other 2FA sign-in got 503.
func TestLogin2FAOneUserCannotCrowdOutOthers(t *testing.T) {
	e, _, _ := b4TwoFactorBob(t, nil)
	adm, _ := b4Login(t, e, "admin")
	admSec, _ := b4Enable2FA(t, e, adm)
	var first string
	for i := range auth.PendingMaxPerUser + 2 {
		_, ch := b4Login(t, e, "bob")
		if i == 0 {
			first = ch
		}
	}
	if rec := b4Second(e, first, "code", "000000"); rec.Code != 401 || !strings.Contains(rec.Body.String(), "sign-in expired") {
		t.Fatalf("bob's oldest challenge kept: %d %s", rec.Code, rec.Body)
	}
	_, ch := b4Login(t, e, "admin")
	if rec := b4Second(e, ch, "code", e.b4Code(admSec)); rec.Code != 200 {
		t.Fatalf("admin sign-in: %d %s", rec.Code, rec.Body)
	}
}

// Security review: a challenge from before a password change, an admin
// reset or a CLI set-password (another process) stayed usable.
func TestLogin2FAChallengeVoidedByCredentialChange(t *testing.T) {
	ctx := context.Background()
	t.Run("password change", func(t *testing.T) {
		e, sec, _ := b4TwoFactorBob(t, nil)
		_, oldCh := b4Login(t, e, "bob")
		_, ch := b4Login(t, e, "bob")
		rec := b4Second(e, ch, "code", e.b4Code(sec))
		var out struct{ CSRFToken string }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		s := session{cookie: sessionCookie(t, rec), csrf: out.CSRFToken}
		if r := s.do(e.h, "POST", "/api/account/password", `{"current":"`+testPassword+`","new":"another long password 123"}`); r.Code != 200 {
			t.Fatalf("change: %d %s", r.Code, r.Body)
		}
		e.advance(30 * time.Second)
		if r := b4Second(e, oldCh, "code", e.b4Code(sec)); r.Code != 401 || !strings.Contains(r.Body.String(), "sign-in expired") {
			t.Fatalf("old challenge: %d %s", r.Code, r.Body)
		}
	})
	t.Run("password set elsewhere", func(t *testing.T) {
		e, sec, _ := b4TwoFactorBob(t, nil)
		_, ch := b4Login(t, e, "bob")
		hash, _ := auth.HashPassword("set by the cli 12345")
		if err := e.st.SetPassword(ctx, e.bobID, hash, true); err != nil {
			t.Fatal(err)
		}
		if r := b4Second(e, ch, "code", e.b4Code(sec)); r.Code != 401 {
			t.Fatalf("%d %s", r.Code, r.Body)
		}
	})
	t.Run("two-factor reset and set up again", func(t *testing.T) {
		e, _, _ := b4TwoFactorBob(t, nil)
		_, ch := b4Login(t, e, "bob")
		if err := e.st.DisableTOTP(ctx, e.bobID, false); err != nil {
			t.Fatal(err)
		}
		bob, _ := b4Login(t, e, "bob")
		sec2, _ := b4Enable2FA(t, e, bob)
		if r := b4Second(e, ch, "code", e.b4Code(sec2)); r.Code != 401 {
			t.Fatalf("%d %s", r.Code, r.Body)
		}
	})
}

// Pending sign-ins belong to one server: a challenge from one handler is
// unknown to another built over the same database.
func TestLogin2FAPendingPerServer(t *testing.T) {
	e, sec, _ := b4TwoFactorBob(t, nil)
	_, ch := b4Login(t, e, "bob")
	other := New(Deps{
		Cfg: config.Config{}, Store: e.st, Sessions: &auth.Sessions{Store: e.st}, Limiter: &auth.LoginLimiter{Max: 100},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Secrets: e.box, Now: e.clock,
	})
	rec := do(other, "POST", "/api/auth/login/2fa", `{"challenge":"`+ch+`","code":"`+e.b4Code(sec)+`"}`, xrw)
	if rec.Code != 401 || !strings.Contains(rec.Body.String(), "sign-in expired") {
		t.Fatalf("other server: %d %s", rec.Code, rec.Body)
	}
	if rec := b4Second(e, ch, "code", e.b4Code(sec)); rec.Code != 200 {
		t.Fatalf("own server: %d %s", rec.Code, rec.Body)
	}
}

// Recovery codes are stored as MAC("recovery:<id>:<code>") under the
// server's secret key: a server with another key does not accept them.
func TestRecoveryCodesKeyedBySecretKey(t *testing.T) {
	e, _, codes := b4TwoFactorBob(t, nil)
	// Same database, another secret.key: the stored hashes do not match.
	otherBox, err := secret.New(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	other := New(Deps{
		Cfg: config.Config{}, Store: e.st, Sessions: &auth.Sessions{Store: e.st}, Limiter: &auth.LoginLimiter{Max: 100},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Secrets: otherBox, Now: e.clock,
	})
	rec := login(other, "bob", testPassword, nil)
	ch := b4ChallengeOf(t, rec)
	if rec := do(other, "POST", "/api/auth/login/2fa", `{"challenge":"`+ch+`","recoveryCode":"`+codes[0]+`"}`, xrw); rec.Code != 401 {
		t.Fatalf("code accepted under another key: %d %s", rec.Code, rec.Body)
	}
	// Under the right key the stored form is exactly that MAC.
	norm := strings.ReplaceAll(codes[0], "-", "")
	ok, err := e.st.UseRecoveryCode(t.Context(), e.bobID, e.box.MAC([]byte(fmt.Sprintf("recovery:%d:%s", e.bobID, norm))))
	if err != nil || !ok {
		t.Fatalf("stored hash is not the keyed MAC: %v %v", ok, err)
	}
}
