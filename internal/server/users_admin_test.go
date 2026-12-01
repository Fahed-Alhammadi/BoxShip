package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

// b3User decodes one user from the users API.
type b3User struct {
	ID                 int64    `json:"id"`
	Username           string   `json:"username"`
	IsAdmin            bool     `json:"isAdmin"`
	MustChangePassword bool     `json:"mustChangePassword"`
	TwoFactorEnabled   bool     `json:"twoFactorEnabled"`
	CreatedAt          string   `json:"createdAt"`
	TeamIDs            []int64  `json:"teamIds"`
	HostIDs            []string `json:"hostIds"`
	HostsVersion       string   `json:"hostsVersion"`
}

func b3Decode[T any](t *testing.T, rec *httptest.ResponseRecorder, want int) T {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body)
	}
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return v
}

// b3Expect checks the status and that the body contains every fragment.
func b3Expect(t *testing.T, rec *httptest.ResponseRecorder, code int, fragments ...string) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("status %d, want %d: %s", rec.Code, code, rec.Body)
	}
	for _, f := range fragments {
		if !strings.Contains(rec.Body.String(), f) {
			t.Fatalf("body %s does not contain %q", rec.Body, f)
		}
	}
}

// b3MakeUser creates a user through the API and returns it.
func b3MakeUser(t *testing.T, e *accessEnv, name string, admin bool) b3User {
	t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q,"isAdmin":%v}`, name, testPassword, admin)
	return b3Decode[b3User](t, e.admin.do(e.h, "POST", "/api/users", body), http.StatusCreated)
}

func (e *accessEnv) adminID(t *testing.T) int64 {
	t.Helper()
	u, err := e.st.UserByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func b3SignedIn(e *accessEnv, s session) bool {
	return s.do(e.h, "GET", "/api/auth/me", "").Code == http.StatusOK
}

func TestUsersListAndGet(t *testing.T) {
	e := newAccessEnv(t, nil)
	e.exec(t, `INSERT INTO host_users VALUES (?, ?)`, remoteID, e.bobID)
	list := b3Decode[[]b3User](t, e.admin.do(e.h, "GET", "/api/users", ""), 200)
	if len(list) != 2 || list[0].Username != "admin" || !list[0].IsAdmin || list[1].Username != "bob" {
		t.Fatalf("list %+v", list)
	}
	if list[1].HostIDs[0] != remoteID || list[1].TeamIDs == nil || list[1].CreatedAt == "" {
		t.Fatalf("bob %+v", list[1])
	}
	body := e.admin.do(e.h, "GET", "/api/users", "").Body.String()
	if strings.Contains(body, "argon2") || strings.Contains(strings.ToLower(body), "hash") {
		t.Fatalf("password hash leaked: %s", body)
	}
	one := b3Decode[b3User](t, e.admin.do(e.h, "GET", fmt.Sprintf("/api/users/%d", e.bobID), ""), 200)
	if one.Username != "bob" {
		t.Fatalf("one %+v", one)
	}
	for _, id := range []string{"999", "0", "-1", "abc", "1e3"} {
		b3Expect(t, e.admin.do(e.h, "GET", "/api/users/"+id, ""), 404, "unknown user")
	}
}

func TestCreateUserForcesPasswordChange(t *testing.T) {
	e := newAccessEnv(t, nil)
	u := b3MakeUser(t, e, "carol", false)
	if !u.MustChangePassword || u.IsAdmin || u.ID == 0 {
		t.Fatalf("created %+v", u)
	}
	carol := signIn(t, e.h, "carol")
	b3Expect(t, carol.do(e.h, "GET", "/api/hosts", ""), 403, "password_change_required")
	b3Expect(t, carol.do(e.h, "GET", "/api/auth/me", ""), 200, `"mustChangePassword":true`)

	admin2 := b3MakeUser(t, e, "Dana", true)
	if !admin2.IsAdmin {
		t.Fatalf("admin flag lost: %+v", admin2)
	}
}

func TestCreateUserValidation(t *testing.T) {
	e := newAccessEnv(t, nil)
	cases := []struct {
		name, body string
		code       int
		want       string
	}{
		{"short password", `{"username":"x","password":"short","isAdmin":false}`, 400, `"field":"password"`},
		{"placeholder", `{"username":"x","password":"change-me-to-a-long-password","isAdmin":false}`, 400, `"field":"password"`},
		{"bad username", `{"username":"-x","password":"` + testPassword + `","isAdmin":false}`, 400, `"field":"username"`},
		{"space in username", `{"username":"a b","password":"` + testPassword + `","isAdmin":false}`, 400, `"field":"username"`},
		{"empty username", `{"username":"","password":"` + testPassword + `","isAdmin":false}`, 400, `"field":"username"`},
		{"too long", `{"username":"` + strings.Repeat("a", 65) + `","password":"` + testPassword + `"}`, 400, `"field":"username"`},
		{"unknown field", `{"username":"x","password":"` + testPassword + `","role":"admin"}`, 400, "invalid request body"},
		{"duplicate", `{"username":"BOB","password":"` + testPassword + `","isAdmin":false}`, 409, "already exists"},
		{"huge", `{"username":"x","password":"` + strings.Repeat("a", 70<<10) + `"}`, 413, "too large"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b3Expect(t, e.admin.do(e.h, "POST", "/api/users", c.body), c.code, c.want)
		})
	}
	if list := b3Decode[[]b3User](t, e.admin.do(e.h, "GET", "/api/users", ""), 200); len(list) != 2 {
		t.Fatalf("users created by bad requests: %+v", list)
	}
}

func TestPatchUser(t *testing.T) {
	e := newAccessEnv(t, nil)
	path := fmt.Sprintf("/api/users/%d", e.bobID)

	u := b3Decode[b3User](t, e.admin.do(e.h, "PATCH", path, `{"username":"Robert"}`), 200)
	if u.Username != "Robert" || u.IsAdmin {
		t.Fatalf("renamed %+v", u)
	}
	b3Expect(t, e.admin.do(e.h, "PATCH", path, `{"username":"ADMIN"}`), 409, "already exists")
	b3Expect(t, e.admin.do(e.h, "PATCH", path, `{"username":"no spaces"}`), 400, `"field":"username"`)
	b3Expect(t, e.admin.do(e.h, "PATCH", "/api/users/999", `{"username":"zz"}`), 404, "unknown user")

	// Promote: bob's session keeps working and is now an admin.
	u = b3Decode[b3User](t, e.admin.do(e.h, "PATCH", path, `{"isAdmin":true}`), 200)
	if !u.IsAdmin {
		t.Fatalf("not promoted %+v", u)
	}
	b3Expect(t, e.bob.do(e.h, "GET", "/api/users", ""), 200)

	// Demote: bob's sessions end.
	u = b3Decode[b3User](t, e.admin.do(e.h, "PATCH", path, `{"isAdmin":false}`), 200)
	if u.IsAdmin {
		t.Fatalf("not demoted %+v", u)
	}
	if b3SignedIn(e, e.bob) {
		t.Fatal("bob's session survived the demotion")
	}
	// A rename alone keeps sessions.
	if !b3SignedIn(e, e.admin) {
		t.Fatal("admin signed out")
	}
}

func TestSelfGuards(t *testing.T) {
	e := newAccessEnv(t, nil)
	self := fmt.Sprintf("/api/users/%d", e.adminID(t))
	b3MakeUser(t, e, "second", true) // a second admin: the guards are about self, not the count

	b3Expect(t, e.admin.do(e.h, "PATCH", self, `{"isAdmin":false}`), 409, "ask another administrator to change your role")
	b3Expect(t, e.admin.do(e.h, "PATCH", self, `{"username":"boss","isAdmin":false}`), 409, "ask another administrator")
	b3Expect(t, e.admin.do(e.h, "DELETE", self, ""), 409, "delete your own account from Account settings")
	b3Expect(t, e.admin.do(e.h, "POST", self+"/password", `{"password":"`+testPassword+`x"}`), 409, "Change password")
	b3Expect(t, e.admin.do(e.h, "DELETE", self+"/two-factor", ""), 409, "Two-factor")

	me, _ := e.st.UserByID(context.Background(), e.adminID(t))
	if !me.IsAdmin || me.Username != "admin" || me.MustChangePassword {
		t.Fatalf("self changed: %+v", me)
	}
	if !b3SignedIn(e, e.admin) {
		t.Fatal("self guard ended the session")
	}
	// Renaming oneself and "promoting" oneself are harmless.
	b3Expect(t, e.admin.do(e.h, "PATCH", self, `{"username":"boss","isAdmin":true}`), 200, `"username":"boss"`)
}

func TestStoreErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		code int
		want string
	}{
		{store.ErrLastAdmin, 409, "BoxShip needs at least one administrator"},
		{store.ErrStale, 409, "changed by someone else; reload"},
		{store.ErrNotFound, 404, "unknown user"},
		{store.ErrConflict, 409, "a user with that name already exists"},
		{&store.UnknownIDError{Kind: "host", ID: "x"}, 400, `unknown host \"x\"`},
		{errors.New("disk on fire"), 500, "internal error"},
	}
	s := &server{Deps: Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		s.writeUserStoreError(rec, c.err, "user")
		b3Expect(t, rec, c.code, c.want)
	}
}

func TestAdminSetPassword(t *testing.T) {
	e := newAccessEnv(t, nil)
	path := fmt.Sprintf("/api/users/%d/password", e.bobID)
	b3Expect(t, e.admin.do(e.h, "POST", path, `{"password":"short"}`), 400, `"field":"password"`)
	if !b3SignedIn(e, e.bob) {
		t.Fatal("a rejected reset ended the session")
	}
	newPW := "a brand new password"
	b3Expect(t, e.admin.do(e.h, "POST", path, `{"password":"`+newPW+`"}`), 204)
	if b3SignedIn(e, e.bob) {
		t.Fatal("bob's session survived the reset")
	}
	if rec := login(e.h, "bob", testPassword, nil); rec.Code == 200 {
		t.Fatal("old password still works")
	}
	rec := login(e.h, "bob", newPW, nil)
	b3Expect(t, rec, 200, `"mustChangePassword":true`)
	b3Expect(t, e.admin.do(e.h, "POST", "/api/users/999/password", `{"password":"`+newPW+`"}`), 404, "unknown user")
}

func TestAdminResetTwoFactor(t *testing.T) {
	e := newAccessEnv(t, nil)
	e.exec(t, `UPDATE users SET totp_secret = x'01', totp_pending = x'02' WHERE id = ?`, e.bobID)
	e.exec(t, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, x'01')`, e.bobID)
	path := fmt.Sprintf("/api/users/%d/two-factor", e.bobID)
	b3Expect(t, e.admin.do(e.h, "DELETE", path, ""), 204)
	u, _ := e.st.UserByID(context.Background(), e.bobID)
	if u.TwoFactorEnabled {
		t.Fatal("2FA still on")
	}
	if n, _ := e.st.RecoveryCodesLeft(context.Background(), e.bobID); n != 0 {
		t.Fatalf("recovery codes left %d", n)
	}
	if b3SignedIn(e, e.bob) {
		t.Fatal("session survived the 2FA reset")
	}
	b3Expect(t, e.admin.do(e.h, "DELETE", "/api/users/999/two-factor", ""), 404, "unknown user")
}

func TestDeleteUser(t *testing.T) {
	e := newAccessEnv(t, nil)
	path := fmt.Sprintf("/api/users/%d", e.bobID)
	b3Expect(t, e.admin.do(e.h, "DELETE", path, ""), 204)
	if b3SignedIn(e, e.bob) {
		t.Fatal("deleted user still signed in")
	}
	b3Expect(t, e.admin.do(e.h, "DELETE", path, ""), 404, "unknown user")

	// Another admin may be deleted while one remains.
	other := b3MakeUser(t, e, "other", true)
	b3Expect(t, e.admin.do(e.h, "DELETE", fmt.Sprintf("/api/users/%d", other.ID), ""), 204)
	if n, _ := e.st.CountAdmins(context.Background()); n != 1 {
		t.Fatalf("admins %d", n)
	}
}

func TestSetUserHostsAPI(t *testing.T) {
	e := newAccessEnv(t, nil)
	path := fmt.Sprintf("/api/users/%d/hosts", e.bobID)
	u := b3Decode[b3User](t, e.admin.do(e.h, "PUT", path, b3HostList([]string{"local", remoteID, "local"}, b3V0)), 200)
	if len(u.HostIDs) != 2 || u.HostsVersion != store.ListVersion(u.HostIDs) {
		t.Fatalf("hosts %v %q", u.HostIDs, u.HostsVersion)
	}
	// A stale version, a missing one, or a user that is not the one the
	// client means: 409/400 and nothing changed.
	b3Expect(t, e.admin.do(e.h, "PUT", path, b3HostList(nil, b3V0)), 409, "changed by someone else; reload")
	b3Expect(t, e.admin.do(e.h, "PUT", path, `{"hostIds":[]}`), 400, `"field":"version"`)
	b3Expect(t, e.admin.do(e.h, "PUT", path+"?expectUsername=carol", b3HostList(nil, u.HostsVersion)), 409, "renamed or replaced")
	// Unknown or invalid ids: 400 naming the first one, nothing changed.
	b3Expect(t, e.admin.do(e.h, "PUT", path, b3HostList([]string{"local", "bbbbbbbbbbbb"}, u.HostsVersion)), 400, `"field":"hostIds[1]"`, "bbbbbbbbbbbb")
	b3Expect(t, e.admin.do(e.h, "PUT", path, `{"hostIds":["NOPE"]}`), 400, `"field":"hostIds[0]"`)
	b3Expect(t, e.admin.do(e.h, "PUT", path, `{}`), 400, `"field":"hostIds"`)
	many := strings.Repeat(`"local",`, 1001)
	b3Expect(t, e.admin.do(e.h, "PUT", path, `{"hostIds":[`+many[:len(many)-1]+`]}`), 400, `"field":"hostIds"`)
	got := b3Decode[b3User](t, e.admin.do(e.h, "GET", fmt.Sprintf("/api/users/%d", e.bobID), ""), 200)
	if len(got.HostIDs) != 2 {
		t.Fatalf("changed after failure: %v", got.HostIDs)
	}
	b3Expect(t, e.admin.do(e.h, "PUT", "/api/users/999/hosts", b3HostList(nil, b3V0)), 404, "unknown user")

	// Bob sees exactly the granted hosts.
	b3Expect(t, e.admin.do(e.h, "PUT", path+"?expectUsername=bob", b3HostList([]string{remoteID}, got.HostsVersion)), 200)
	hs := b3Decode[[]map[string]any](t, e.bob.do(e.h, "GET", "/api/hosts", ""), 200)
	if len(hs) != 1 || hs[0]["id"] != remoteID {
		t.Fatalf("bob sees %v", hs)
	}
	b3Expect(t, e.bob.do(e.h, "GET", "/api/hosts/local/overview", ""), 404, "unknown host")
}

// b3AdminRoutes lists every /api/users… and /api/teams… route with the
// path parameters filled in.
func b3AdminRoutes(t *testing.T, h http.Handler) [][2]string {
	t.Helper()
	param := regexp.MustCompile(`\{[^}]+\}`)
	var out [][2]string
	err := chi.Walk(h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/api/users") || strings.HasPrefix(route, "/api/teams") {
			out = append(out, [2]string{method, param.ReplaceAllString(route, "1")})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 15 {
		t.Fatalf("only %d user/team routes found: %v", len(out), out)
	}
	return out
}

// TestExpectUsernameGuards: a client whose view of a user id is stale
// (renamed, or deleted and the id reused) changes nothing.
func TestExpectUsernameGuards(t *testing.T) {
	e := newAccessEnv(t, nil)
	path := fmt.Sprintf("/api/users/%d", e.bobID)
	stale := "?expectUsername=carol"
	b3Expect(t, e.admin.do(e.h, "PATCH", path+stale, `{"isAdmin":true}`), 409, "renamed or replaced")
	b3Expect(t, e.admin.do(e.h, "POST", path+"/password"+stale, `{"password":"a brand new password"}`), 409, "renamed or replaced")
	b3Expect(t, e.admin.do(e.h, "DELETE", path+"/two-factor"+stale, ""), 409, "renamed or replaced")
	b3Expect(t, e.admin.do(e.h, "DELETE", path+stale, ""), 409, "renamed or replaced")
	u, _ := e.st.UserByID(context.Background(), e.bobID)
	if u.IsAdmin || u.MustChangePassword || !b3SignedIn(e, e.bob) {
		t.Fatalf("stale request changed bob: %+v", u)
	}
	// The name is compared exactly (a case-only rename is a rename).
	b3Expect(t, e.admin.do(e.h, "PATCH", path+"?expectUsername=Bob", `{"isAdmin":true}`), 409, "renamed or replaced")
	b3Expect(t, e.admin.do(e.h, "PATCH", path+"?expectUsername=bob", `{"username":"robert"}`), 200, `"robert"`)
	b3Expect(t, e.admin.do(e.h, "DELETE", path+"?expectUsername=bob", ""), 409, "renamed or replaced")
	b3Expect(t, e.admin.do(e.h, "DELETE", path+"?expectUsername=robert", ""), 204)
}

func TestAuditLinesNameTheTarget(t *testing.T) {
	var logs strings.Builder
	e := newAccessEnv(t, func(d *Deps) { d.Logger = slog.New(slog.NewTextHandler(&b3SyncWriter{w: &logs}, nil)) })
	team := b3MakeTeam(t, e, "ops")
	tp := fmt.Sprintf("/api/teams/%d", team.ID)
	up := fmt.Sprintf("/api/users/%d", e.bobID)
	steps := [][3]string{
		{"PUT", up + "/hosts", b3HostList([]string{"local"}, b3V0)},
		{"POST", up + "/password", `{"password":"a brand new password"}`},
		{"PUT", tp + "/members", b3Members([]int64{e.bobID}, b3V0)},
		{"PUT", tp + "/hosts", b3HostList([]string{"local"}, b3V0)},
		{"DELETE", fmt.Sprintf("%s/members/%d", tp, e.bobID), ""},
		{"PATCH", tp, `{"name":"ops2"}`},
		{"DELETE", tp, ""},
		{"DELETE", up, ""},
	}
	for _, st := range steps {
		if rec := e.admin.do(e.h, st[0], st[1], st[2]); rec.Code >= 300 {
			t.Fatalf("%s %s: %d %s", st[0], st[1], rec.Code, rec.Body)
		}
	}
	lines := 0
	for _, line := range strings.Split(logs.String(), "\n") {
		if !strings.Contains(line, "by=admin") {
			continue
		}
		lines++
		if strings.Contains(line, "userId=") && !strings.Contains(line, "user=bob") {
			t.Errorf("user id without name: %s", line)
		}
		if strings.Contains(line, "teamId=") && !strings.Contains(line, "team=ops") {
			t.Errorf("team id without name: %s", line)
		}
		if strings.Contains(line, "brand new") {
			t.Errorf("password logged: %s", line)
		}
	}
	if lines < len(steps)+1 {
		t.Fatalf("only %d audit lines:\n%s", lines, logs.String())
	}
}

// b3SyncWriter serialises log writes from handlers.
type b3SyncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *b3SyncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func TestUsersAndTeamsRoutesAreAdminOnly(t *testing.T) {
	e := newAccessEnv(t, nil)
	for _, rt := range b3AdminRoutes(t, e.h) {
		rec := e.bob.do(e.h, rt[0], rt[1], `{}`)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "admin only") {
			t.Errorf("non-admin %s %s → %d %s", rt[0], rt[1], rec.Code, rec.Body)
		}
		// Without a CSRF token a state change is refused before anything else.
		if rt[0] != "GET" {
			rec := do(e.h, rt[0], rt[1], `{}`, nil, e.admin.cookie)
			if rec.Code != 403 || !strings.Contains(rec.Body.String(), "csrf") {
				t.Errorf("no csrf %s %s → %d %s", rt[0], rt[1], rec.Code, rec.Body)
			}
		}
		if rec := do(e.h, rt[0], rt[1], `{}`, nil); rec.Code != 401 {
			t.Errorf("anonymous %s %s → %d", rt[0], rt[1], rec.Code)
		}
	}
}
