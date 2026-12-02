package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
)

func authOptions(t *testing.T, e *emailEnv) bool {
	t.Helper()
	rec := do(e.h, "GET", "/api/auth/options", "", nil)
	var out map[string]bool
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 || len(out) != 2 {
		t.Fatalf("options: %d %s", rec.Code, rec.Body)
	}
	return out["forgotPassword"]
}

func forgot(e *emailEnv, username string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]string{"username": username})
	return do(e.h, "POST", "/api/auth/forgot", string(b), xrw)
}

func resetPassword(e *emailEnv, token, password string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]string{"token": token, "password": password})
	return do(e.h, "POST", "/api/auth/reset", string(b), xrw)
}

var reResetLink = regexp.MustCompile(`https://boxship\.example\.com/reset-password#token=([A-Za-z0-9_-]{43})\n`)

// askLink asks for a reset link for user and returns the token from the mail.
func askLink(t *testing.T, e *emailEnv, user string) string {
	t.Helper()
	if rec := forgot(e, user); rec.Code != 204 {
		t.Fatalf("forgot: %d %s", rec.Code, rec.Body)
	}
	sent := e.mails()
	if len(sent) != 1 {
		t.Fatalf("%d mails, want 1", len(sent))
	}
	m := reResetLink.FindStringSubmatch(sent[0].Body)
	if m == nil {
		t.Fatalf("no link in:\n%s", sent[0].Body)
	}
	return m[1]
}

const newPassword = "a brand new password"

func TestAuthOptions(t *testing.T) {
	e := newEmailEnv(t, nil)
	if authOptions(t, e) {
		t.Fatal("offered while email is off")
	}
	e.enable(t, "")
	if !authOptions(t, e) {
		t.Fatal("not offered")
	}
	for _, off := range []string{`{"forgotPassword":false}`, `{"forgotPassword":true,"publicUrl":""}`, `{"publicUrl":"https://boxship.example.com","enabled":false}`} {
		e.enable(t, off)
		if authOptions(t, e) {
			t.Fatalf("offered after %s", off)
		}
	}
	// Reading is public; nothing else is allowed on the path.
	if rec := do(e.h, "POST", "/api/auth/options", "{}", xrw); rec.Code != 401 {
		t.Fatalf("POST: %d", rec.Code)
	}
}

func TestForgotPasswordDoesNotEnumerate(t *testing.T) {
	e := newEmailEnv(t, nil)
	e.setEmail(t, e.bobID, "bob@example.com")
	e.enable(t, "")
	// An existing user with an address, one without, an unknown one and
	// text that is no user name at all: the same answer every time.
	var answers []string
	for _, name := range []string{"bob", "admin", "nobody", "not a name!", ""} {
		rec := forgot(e, name)
		answers = append(answers, rec.Result().Status+"|"+rec.Body.String()+"|"+rec.Header().Get("Content-Type"))
	}
	for _, a := range answers {
		if a != "204 No Content||" {
			t.Fatalf("answers differ or are not 204: %q", answers)
		}
	}
	sent := e.mails()
	if len(sent) != 1 || sent[0].To != "bob@example.com" || sent[0].Subject != "Reset your BoxShip password" {
		t.Fatalf("mails %+v", sent)
	}
	body := sent[0].Body
	m := reResetLink.FindStringSubmatch(body)
	if m == nil || !strings.Contains(body, "Hello bob,") || !strings.Contains(body, "one hour") || !strings.HasSuffix(body, "\n\nBoxShip\n") {
		t.Fatalf("body:\n%s", body)
	}
	// Only the hash is stored, and neither token nor link is logged.
	token := m[1]
	if u, err := e.st.PasswordResetUser(context.Background(), resetTokenHash(token), e.clock()); err != nil || u.ID != e.bobID {
		t.Fatalf("stored hash: %+v %v", u, err)
	}
	if _, err := e.st.PasswordResetUser(context.Background(), []byte(token), e.clock()); err == nil {
		t.Fatal("the token itself is stored")
	}
	if strings.Contains(e.log.String(), token) || strings.Contains(e.log.String(), "reset-password#") {
		t.Fatal("the token was logged")
	}
	if !strings.Contains(e.log.String(), "password reset link sent") {
		t.Fatalf("no audit line:\n%s", e.log)
	}

	// Email off or the feature off: still 204, no mail, no token.
	e.enable(t, `{"forgotPassword":false}`)
	if rec := forgot(e, "bob"); rec.Code != 204 {
		t.Fatalf("feature off: %d", rec.Code)
	}
	if got := e.mails(); len(got) != 0 {
		t.Fatalf("mail with the feature off: %+v", got)
	}
}

func TestForgotPasswordNeedsHeaderAndIsLimited(t *testing.T) {
	e := newEmailEnv(t, func(d *Deps) { d.Limiter = &auth.LoginLimiter{Max: 3} })
	e.setEmail(t, e.bobID, "bob@example.com")
	e.enable(t, "")
	// As sign-in: no cross-site form can send it.
	if rec := do(e.h, "POST", "/api/auth/forgot", `{"username":"bob"}`, nil); rec.Code != 403 {
		t.Fatalf("without X-Requested-With: %d", rec.Code)
	}
	if rec := do(e.h, "POST", "/api/auth/reset", `{"token":"x","password":"y"}`, nil); rec.Code != 403 {
		t.Fatalf("reset without X-Requested-With: %d", rec.Code)
	}
	if rec := do(e.h, "POST", "/api/auth/forgot", `{"username":`, xrw); rec.Code != 400 {
		t.Fatalf("bad body: %d", rec.Code)
	}
	// Three requests from one client, whatever the names; then 429 for
	// everyone from there, existing user or not.
	for _, name := range []string{"bob", "nobody", "admin"} {
		if rec := forgot(e, name); rec.Code != 204 {
			t.Fatalf("%s: %d", name, rec.Code)
		}
	}
	for _, name := range []string{"bob", "nobody"} {
		if rec := forgot(e, name); rec.Code != 429 {
			t.Fatalf("%s over the limit: %d", name, rec.Code)
		}
	}
	if got := e.mails(); len(got) != 1 {
		t.Fatalf("%d mails", len(got))
	}
	// Per user name too: other clients cannot keep asking for one account.
	from := func(ip, name string) int {
		req := httptest.NewRequest("POST", "/api/auth/forgot", strings.NewReader(`{"username":"`+name+`"}`))
		req.RemoteAddr = ip + ":1234"
		req.Header.Set("X-Requested-With", "boxship")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c1, c2, c3 := from("198.51.100.1", "BOB"), from("198.51.100.2", "bob"), from("198.51.100.3", "bob"); c1 != 204 || c2 != 204 || c3 != 429 {
		t.Fatalf("per user: %d %d %d", c1, c2, c3)
	}
	if c := from("198.51.100.3", "carol"); c != 204 {
		t.Fatalf("another name from that client: %d", c)
	}
	// The window passes.
	e.advance(16 * time.Minute)
	e.mails()
}

func TestResetPassword(t *testing.T) {
	e := newEmailEnv(t, nil)
	ctx := context.Background()
	e.setEmail(t, e.bobID, "bob@example.com")
	e.enable(t, "")
	// Bob must change his password and has a session open somewhere.
	hash, _ := auth.HashPassword(testPassword)
	if err := e.st.SetPasswordRevokeSessions(ctx, e.bobID, hash, true); err != nil {
		t.Fatal(err)
	}
	bob, _ := b4Login(t, e.b4Env, "bob")
	token := askLink(t, e, "bob")
	other := askLink(t, e, "bob")

	// Wrong tokens: a field error on "token", whatever is wrong with them.
	for _, bad := range []string{"", "short", strings.Repeat("A", 43), token + "x", token[:42] + "!"} {
		rec := resetPassword(e, bad, newPassword)
		b4WantField(t, rec, 400, "token")
		if !strings.Contains(rec.Body.String(), "this link is no longer valid; ask for a new one") {
			t.Fatalf("message %s", rec.Body)
		}
	}
	// A password the rules refuse: a field error, and the link still works.
	b4WantField(t, resetPassword(e, token, "short"), 400, "password")
	if rec := login(e.h, "bob", testPassword, nil); rec.Code != 200 {
		t.Fatalf("old password stopped working early: %d", rec.Code)
	}

	if rec := resetPassword(e, token, newPassword); rec.Code != 204 {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body)
	}
	// Single use, and the user's other links are gone too.
	b4WantField(t, resetPassword(e, token, "another long password"), 400, "token")
	b4WantField(t, resetPassword(e, other, "another long password"), 400, "token")
	// Sessions ended, the old password is gone, the new one works and
	// must-change is cleared.
	if rec := bob.do(e.h, "GET", "/api/auth/me", ""); rec.Code != 401 {
		t.Fatalf("old session: %d", rec.Code)
	}
	if rec := login(e.h, "bob", testPassword, nil); rec.Code != 401 {
		t.Fatalf("old password: %d", rec.Code)
	}
	rec := login(e.h, "bob", newPassword, nil)
	var resp sessionJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != 200 || resp.User.MustChangePassword || resp.User.Email != "bob@example.com" {
		t.Fatalf("sign in with the new password: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(e.log.String(), "password reset with an emailed link") || strings.Contains(e.log.String(), token) {
		t.Fatalf("audit line missing or token logged:\n%s", e.log)
	}
	if strings.Contains(e.log.String(), newPassword) {
		t.Fatal("the password was logged")
	}
}

func TestResetPasswordExpiryAndLimits(t *testing.T) {
	e := newEmailEnv(t, nil)
	e.setEmail(t, e.bobID, "bob@example.com")
	e.enable(t, "")
	// A link works for one hour.
	token := askLink(t, e, "bob")
	e.advance(61 * time.Minute)
	b4WantField(t, resetPassword(e, token, newPassword), 400, "token")
	fresh := askLink(t, e, "bob")
	e.advance(59 * time.Minute)
	if rec := resetPassword(e, fresh, newPassword); rec.Code != 204 {
		t.Fatalf("within the hour: %d %s", rec.Code, rec.Body)
	}
	e.advance(16 * time.Minute) // the request limit's window

	// At most three unexpired links per user: the fourth request answers
	// the same and sends nothing.
	tokens := []string{askLink(t, e, "bob"), askLink(t, e, "bob"), askLink(t, e, "bob")}
	if rec := forgot(e, "bob"); rec.Code != 204 {
		t.Fatalf("fourth: %d", rec.Code)
	}
	if got := e.mails(); len(got) != 0 {
		t.Fatalf("fourth link mailed: %+v", got)
	}
	// Any password change ends all of them: here the user's own.
	bob := signInWith(t, e, "bob", newPassword)
	if rec := bob.do(e.h, "POST", "/api/account/password", `{"current":"`+newPassword+`","new":"yet another password"}`); rec.Code != 200 {
		t.Fatalf("change password: %d %s", rec.Code, rec.Body)
	}
	for _, tok := range tokens {
		b4WantField(t, resetPassword(e, tok, "one more long password"), 400, "token")
	}

	// Links stop working when an administrator turns the feature off.
	e.advance(16 * time.Minute)
	tok := askLink(t, e, "bob")
	e.enable(t, `{"forgotPassword":false}`)
	b4WantField(t, resetPassword(e, tok, "one more long password"), 400, "token")
	e.enable(t, `{"forgotPassword":true}`)
	if rec := resetPassword(e, tok, "one more long password"); rec.Code != 204 {
		t.Fatalf("feature back on: %d %s", rec.Code, rec.Body)
	}
}

func TestResetPasswordGuessesLimited(t *testing.T) {
	e := newEmailEnv(t, func(d *Deps) { d.Limiter = &auth.LoginLimiter{Max: 3} })
	e.enable(t, "")
	for i := 0; i < 3; i++ {
		b4WantField(t, resetPassword(e, strings.Repeat("B", 43), newPassword), 400, "token")
	}
	if rec := resetPassword(e, strings.Repeat("B", 43), newPassword); rec.Code != 429 {
		t.Fatalf("fourth guess: %d", rec.Code)
	}
}

func TestResetPasswordKeepsTwoFactor(t *testing.T) {
	e := newEmailEnv(t, nil)
	e.setEmail(t, e.bobID, "bob@example.com")
	e.enable(t, "")
	bob, _ := b4Login(t, e.b4Env, "bob")
	b4Enable2FA(t, e.b4Env, bob)
	token := askLink(t, e, "bob")
	if rec := resetPassword(e, token, newPassword); rec.Code != 204 {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body)
	}
	// The new password alone does not sign in: the code step still follows.
	rec := login(e.h, "bob", newPassword, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"twoFactor"`) || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("sign in after a reset with two-factor on: %d %s", rec.Code, rec.Body)
	}
}

// signInWith signs in with a given password.
func signInWith(t *testing.T, e *emailEnv, user, pw string) session {
	t.Helper()
	rec := login(e.h, user, pw, nil)
	if rec.Code != 200 {
		t.Fatalf("login %s: %d %s", user, rec.Code, rec.Body)
	}
	var resp sessionJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return session{cookie: sessionCookie(t, rec), csrf: resp.CSRFToken}
}
