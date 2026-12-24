package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// staticRegistry is a Registry with fixed hosts (agent hosts without a
// tunnel), for access and protection tests.
type staticRegistry struct {
	hosts []hosts.Host
	apis  map[string]docker.API
}

func (s *staticRegistry) List(context.Context) []hosts.Host {
	return append([]hosts.Host(nil), s.hosts...)
}

func (s *staticRegistry) Get(_ context.Context, id string) (hosts.Host, docker.API, error) {
	for _, h := range s.hosts {
		if h.ID == id {
			return h, s.apis[id], nil
		}
	}
	return hosts.Host{}, nil, hosts.ErrUnknownHost
}

// session is a signed-in browser.
type session struct {
	cookie *http.Cookie
	csrf   string
}

func (s session) do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	return do(h, method, path, body, map[string]string{csrfHeader: s.csrf}, s.cookie)
}

// accessEnv has an admin, a regular user "bob" and direct SQL access for
// grants (their store methods belong to the users-and-teams area).
type accessEnv struct {
	h     http.Handler
	s     *server
	st    *store.Store
	db    *sql.DB
	fake  *dockertest.FakeAPI
	admin session
	bob   session
	bobID int64
}

const remoteID = "aaaaaaaaaaaa"

var remoteSelfID = strings.Repeat("ab", 32)

func newAccessEnv(t *testing.T, mutate func(*Deps)) *accessEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	hash, _ := auth.HashPassword(testPassword)
	if _, err := st.CreateUser(context.Background(), "admin", hash, true); err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser(context.Background(), "bob", hash, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateHost(context.Background(), remoteID, "nas"); err != nil {
		t.Fatal(err)
	}
	fake := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}}
	fake.AddContainer(dockertest.Container{Name: "web"})
	remote := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}}
	remote.AddContainer(dockertest.Container{ID: remoteSelfID, Name: "boxship-agent"})
	reg := &staticRegistry{
		hosts: []hosts.Host{
			{ID: "local", Name: "local", Kind: hosts.KindLocal, Status: hosts.Online},
			{ID: remoteID, Name: "nas", Kind: hosts.KindAgent, Status: hosts.Online, SelfContainerID: remoteSelfID,
				ProtectedContainerIDs: []string{remoteSelfID},
				Agent:                 &hosts.AgentInfo{Version: "0.3.0", Fingerprint: "SHA256:secretish", RemoteAddr: "198.51.100.7:4000", FirstAddr: "198.51.100.7:4000"}},
		},
		apis: map[string]docker.API{"local": fake, remoteID: remote},
	}
	d := Deps{
		Cfg: config.Config{}, Store: st, Sessions: &auth.Sessions{Store: st}, Limiter: &auth.LoginLimiter{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Hosts: reg,
	}
	if mutate != nil {
		mutate(&d)
	}
	s, h := newServer(d)
	e := &accessEnv{h: h, s: s, st: st, db: db, fake: fake, bobID: bob.ID}
	e.admin = signIn(t, h, "admin")
	e.bob = signIn(t, h, "bob")
	return e
}

func signIn(t *testing.T, h http.Handler, user string) session {
	t.Helper()
	rec := login(h, user, testPassword, nil)
	if rec.Code != 200 {
		t.Fatalf("login %s: %d %s", user, rec.Code, rec.Body)
	}
	var resp struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return session{cookie: sessionCookie(t, rec), csrf: resp.CSRFToken}
}

func (e *accessEnv) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// hostRoutes walks the router and returns every route under
// /api/hosts/{hostID}/, with the other parameters filled in.
func hostRoutes(t *testing.T, h http.Handler, hostID string) [][2]string {
	t.Helper()
	routes, ok := h.(chi.Routes)
	if !ok {
		t.Fatalf("handler %T is not a chi router", h)
	}
	param := regexp.MustCompile(`\{[^}]+\}`)
	var out [][2]string
	err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/hosts/{hostID}") {
			return nil
		}
		p := strings.Replace(route, "{hostID}", hostID, 1)
		p = param.ReplaceAllString(p, "web")
		p = strings.ReplaceAll(p, "/*", "/x")
		out = append(out, [2]string{method, p})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 30 {
		t.Fatalf("only %d host routes found", len(out))
	}
	return out
}

func isUnknownHost(rec *httptest.ResponseRecorder) bool {
	return rec.Code == 404 && strings.Contains(rec.Body.String(), `"unknown host"`)
}

// TestEveryHostRouteChecksAccess walks every /api/hosts/{hostID}/… route
// registered in chi, so a route added later cannot skip the check.
func TestEveryHostRouteChecksAccess(t *testing.T) {
	e := newAccessEnv(t, nil)
	routes := hostRoutes(t, e.h, "local")
	before := len(e.fake.Recorded())
	for _, rt := range routes {
		rec := e.bob.do(e.h, rt[0], rt[1], `{}`)
		adminOnly := rec.Code == 403 && strings.Contains(rec.Body.String(), "admin only")
		// 400 and 415 are input checks that run before the host lookup and
		// reveal nothing about the host.
		if !isUnknownHost(rec) && !adminOnly && rec.Code != 400 && rec.Code != 415 {
			t.Errorf("no access: %s %s → %d %s", rt[0], rt[1], rec.Code, rec.Body)
		}
	}
	if calls := e.fake.Recorded()[before:]; len(calls) != 0 {
		t.Fatalf("the engine was called for a user without access: %v", calls)
	}

	check := func(name string, s session) {
		for _, rt := range routes {
			if rec := s.do(e.h, rt[0], rt[1], `{}`); isUnknownHost(rec) {
				t.Errorf("%s: %s %s → unknown host", name, rt[0], rt[1])
			}
		}
	}
	check("admin", e.admin)

	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	check("direct grant", e.bob)

	e.exec(t, `DELETE FROM host_users`)
	e.exec(t, `INSERT INTO teams (id, name, created_at) VALUES (1, 'ops', '2026-01-01T00:00:00.000000000Z')`)
	e.exec(t, `INSERT INTO team_members VALUES (1, ?)`, e.bobID)
	e.exec(t, `INSERT INTO host_teams VALUES ('local', 1)`)
	check("team grant", e.bob)

	// Invalid and unknown host ids look the same as denied ones.
	for _, id := range []string{"nope", "zzzzzzzzzzzz", "LOCAL", "local1"} {
		if rec := e.admin.do(e.h, "GET", "/api/hosts/"+id+"/overview", ""); !isUnknownHost(rec) {
			t.Errorf("%s: %d %s", id, rec.Code, rec.Body)
		}
	}
}

func TestHostListFilteredAndAdminFieldsStripped(t *testing.T) {
	e := newAccessEnv(t, nil)
	list := func(s session) []map[string]any {
		rec := s.do(e.h, "GET", "/api/hosts", "")
		if rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		var out []map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	if hs := list(e.admin); len(hs) != 2 || !strings.Contains(e.admin.do(e.h, "GET", "/api/hosts", "").Body.String(), "SHA256:secretish") {
		t.Fatalf("admin list %v", hs)
	}
	if hs := list(e.bob); len(hs) != 0 {
		t.Fatalf("bob without grants sees %v", hs)
	}
	e.exec(t, `INSERT INTO host_users VALUES (?, ?)`, remoteID, e.bobID)
	hs := list(e.bob)
	if len(hs) != 1 || hs[0]["id"] != remoteID {
		t.Fatalf("bob sees %v", hs)
	}
	body := e.bob.do(e.h, "GET", "/api/hosts", "").Body.String()
	for _, secret := range []string{"SHA256:secretish", "198.51.100.7", "firstAddr", "remoteAddr"} {
		if strings.Contains(body, secret) {
			t.Errorf("non-admin list contains %q: %s", secret, body)
		}
	}
	if !strings.Contains(body, `"version":"0.3.0"`) {
		t.Errorf("agent version missing for users: %s", body)
	}
	if strings.Contains(body, "engineId") || strings.Contains(body, "EngineID") {
		t.Errorf("engine id leaked: %s", body)
	}
}

func TestMustChangePasswordGate(t *testing.T) {
	e := newAccessEnv(t, nil)
	e.exec(t, `UPDATE users SET must_change_password = 1 WHERE id = ?`, e.bobID)
	for _, c := range []struct {
		method, path string
		allowed      bool
	}{
		{"GET", "/api/auth/me", true},
		{"POST", "/api/account/password", true},
		{"DELETE", "/api/account", true},
		{"GET", "/api/hosts", false},
		{"GET", "/api/hosts/local/containers", false},
		{"GET", "/api/settings/server", false},
		{"POST", "/api/account/two-factor/setup", false},
		{"GET", "/api/users", false},
	} {
		rec := e.bob.do(e.h, c.method, c.path, `{}`)
		gated := rec.Code == 403 && strings.Contains(rec.Body.String(), `"code":"password_change_required"`)
		if gated == c.allowed {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	var me struct {
		User userJSON `json:"user"`
	}
	_ = json.Unmarshal(e.bob.do(e.h, "GET", "/api/auth/me", "").Body.Bytes(), &me)
	if !me.User.MustChangePassword || me.User.TwoFactorEnabled {
		t.Fatalf("me %+v", me.User)
	}
	// Sign-out still works (last: it ends the session).
	if rec := e.bob.do(e.h, "POST", "/api/auth/logout", ""); rec.Code != 204 {
		t.Fatalf("logout %d", rec.Code)
	}
	// The admin is not affected.
	if rec := e.admin.do(e.h, "GET", "/api/hosts", ""); rec.Code != 200 {
		t.Fatalf("admin %d", rec.Code)
	}
}

func TestMeReportsTwoFactorAndRecoveryCodes(t *testing.T) {
	e := newAccessEnv(t, nil)
	e.exec(t, `UPDATE users SET totp_secret = x'01' WHERE id = ?`, e.bobID)
	e.exec(t, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, x'01'), (?, x'02')`, e.bobID, e.bobID)
	var me struct {
		User userJSON `json:"user"`
	}
	_ = json.Unmarshal(e.bob.do(e.h, "GET", "/api/auth/me", "").Body.Bytes(), &me)
	if !me.User.TwoFactorEnabled || me.User.RecoveryCodesLeft != 2 {
		t.Fatalf("me %+v", me.User)
	}
}

func TestRefuseProtectedOnRemoteView(t *testing.T) {
	// The local view protects the agent's container too: same engine.
	e := newAccessEnv(t, func(d *Deps) {
		reg := d.Hosts.(*staticRegistry)
		reg.hosts[0].ProtectedContainerIDs = []string{remoteSelfID}
		reg.apis["local"].(*dockertest.FakeAPI).AddContainer(dockertest.Container{ID: remoteSelfID, Name: "boxship-agent"})
	})
	for _, host := range []string{"local", remoteID} {
		for _, ref := range []string{remoteSelfID, remoteSelfID[:12], "boxship-agent"} {
			wantError(t, e.admin.do(e.h, "POST", "/api/hosts/"+host+"/containers/"+ref+"/stop", ""), 409, selfContainerMessage)
			wantError(t, e.admin.do(e.h, "DELETE", "/api/hosts/"+host+"/containers/"+ref+"?force=1", ""), 409, selfContainerMessage)
		}
	}
	if rec := e.admin.do(e.h, "POST", "/api/hosts/local/containers/web/stop", ""); rec.Code != 204 {
		t.Fatalf("stop web: %d %s", rec.Code, rec.Body)
	}
}

func TestNonAdminConsoleInSelfRefused(t *testing.T) {
	e := newAccessEnv(t, nil)
	e.exec(t, `INSERT INTO host_users VALUES (?, ?)`, remoteID, e.bobID)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := wsURL(srv) + "/api/hosts/" + remoteID + "/containers/boxship-agent/exec"
	_, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": []string{e.bob.cookie.String()}}})
	if err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("non-admin console in the agent's container: %v %v", resp, err)
	}
	// The admin may open it.
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": []string{e.admin.cookie.String()}}})
	if err != nil {
		t.Fatalf("admin: %v %v", resp, err)
	}
	conn.CloseNow()
}

func shortRecheck(t *testing.T) {
	old := wsSessionRecheck.Load()
	wsSessionRecheck.Store(int64(100 * time.Millisecond))
	t.Cleanup(func() { wsSessionRecheck.Store(old) })
}

func TestSocketClosesWhenAccessRevoked(t *testing.T) {
	shortRecheck(t)
	e := newAccessEnv(t, nil)
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hdr := http.Header{"Cookie": []string{e.bob.cookie.String()}}

	logs, _, err := websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/containers/web/logs?follow=1", &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		t.Fatal(err)
	}
	defer logs.CloseNow()
	console, _, err := websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/containers/web/exec", &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		t.Fatal(err)
	}
	defer console.CloseNow()
	execSendJSON(t, ctx, console, map[string]string{"type": "auth", "csrf": e.bob.csrf})

	time.Sleep(300 * time.Millisecond) // both open past a recheck
	e.exec(t, `DELETE FROM host_users`)

	for name, c := range map[string]*websocket.Conn{"logs": logs, "console": console} {
		var lastText string
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
					t.Errorf("%s: closed with %v", name, err)
				}
				var ce websocket.CloseError
				if name == "logs" && (!asCloseError(err, &ce) || ce.Reason != reasonAccessEnded) {
					t.Errorf("logs close reason %v", err)
				}
				break
			}
			if typ == websocket.MessageText {
				lastText = string(data)
			}
		}
		if name == "console" && !strings.Contains(lastText, reasonAccessEnded) {
			t.Errorf("console last frame %q", lastText)
		}
	}
}

func asCloseError(err error, ce *websocket.CloseError) bool { return errors.As(err, ce) }

func TestPublicPathsNeedNoSession(t *testing.T) {
	h := newTestHandler(t, nil)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/agent/connect"},
		{"POST", "/api/auth/login/2fa"},
	} {
		rec := do(h, c.method, c.path, `{}`, nil)
		if rec.Code == 401 {
			t.Errorf("%s %s needs a session", c.method, c.path)
		}
	}
	// Everything else still does, including the new areas' routes.
	for _, p := range []string{"/api/users", "/api/teams", "/api/account", "/api/agent/connectx"} {
		if rec := do(h, "GET", p, "", nil); rec.Code != 401 {
			t.Errorf("GET %s without session: %d", p, rec.Code)
		}
	}
}

func TestAdminRoutesRefuseUsers(t *testing.T) {
	e := newAccessEnv(t, nil)
	for _, c := range [][2]string{
		{"POST", "/api/hosts"}, {"PATCH", "/api/hosts/" + remoteID}, {"POST", "/api/hosts/" + remoteID + "/token"},
		{"DELETE", "/api/hosts/" + remoteID}, {"GET", "/api/hosts/" + remoteID + "/access"},
		{"GET", "/api/users"}, {"POST", "/api/users"}, {"GET", "/api/teams"}, {"PUT", "/api/teams/1/hosts"},
	} {
		if rec := e.bob.do(e.h, c[0], c[1], `{}`); rec.Code != 403 {
			t.Errorf("%s %s: %d %s", c[0], c[1], rec.Code, rec.Body)
		}
	}
}

// A console opened by an admin in a protected (BoxShip) container
// closes once the user is no longer an admin, even when the demotion did
// not end the session; a console in an ordinary container stays open.
func TestProtectedConsoleClosesWhenDemoted(t *testing.T) {
	shortRecheck(t)
	e := newAccessEnv(t, nil)
	e.exec(t, `INSERT INTO host_users VALUES (?, ?), ('local', ?)`, remoteID, e.bobID, e.bobID)
	e.exec(t, `UPDATE users SET is_admin = 1 WHERE id = ?`, e.bobID)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hdr := http.Header{"Cookie": []string{e.bob.cookie.String()}}
	open := func(host, container string) *websocket.Conn {
		c, resp, err := websocket.Dial(ctx, wsURL(srv)+"/api/hosts/"+host+"/containers/"+container+"/exec", &websocket.DialOptions{HTTPHeader: hdr})
		if err != nil {
			t.Fatalf("console in %s: %v %v", container, resp, err)
		}
		t.Cleanup(func() { c.CloseNow() })
		execSendJSON(t, ctx, c, map[string]string{"type": "auth", "csrf": e.bob.csrf})
		return c
	}
	self := open(remoteID, "boxship-agent")
	plain := open("local", "web")

	time.Sleep(300 * time.Millisecond) // open past a recheck while still admin
	if err := self.Write(ctx, websocket.MessageBinary, []byte("x")); err != nil {
		t.Fatalf("closed while admin: %v", err)
	}
	e.exec(t, `UPDATE users SET is_admin = 0 WHERE id = ?`, e.bobID)

	var lastText string
	for {
		typ, data, err := self.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("closed with %v", err)
			}
			break
		}
		if typ == websocket.MessageText {
			lastText = string(data)
		}
	}
	if !strings.Contains(lastText, reasonAdminEnded) {
		t.Fatalf("last frame %q", lastText)
	}
	time.Sleep(300 * time.Millisecond) // past more rechecks
	if err := plain.Write(ctx, websocket.MessageBinary, []byte("still here")); err != nil {
		t.Fatal(err)
	}
	execReadOutput(t, ctx, plain, "still here")
}
