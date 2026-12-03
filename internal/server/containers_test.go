package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

type env struct {
	h      http.Handler
	fake   *dockertest.FakeAPI
	cookie *http.Cookie
	csrf   string
}

func newEnv(t *testing.T, mutate func(*dockertest.FakeAPI)) *env {
	t.Helper()
	return newEnvSelf(t, mutate, "")
}

// newEnvSelf is newEnv with BoxShip's own container ID set on the host.
func newEnvSelf(t *testing.T, mutate func(*dockertest.FakeAPI), selfID string) *env {
	t.Helper()
	fake := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0", OS: "linux", Arch: "amd64"}}
	if mutate != nil {
		mutate(fake)
	}
	h := newTestHandler(t, func(d *Deps) { d.Hosts = hosts.NewLocal(fake, "local", selfID) })
	rec := login(h, "admin", testPassword, nil)
	if rec.Code != 200 {
		t.Fatalf("login %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return &env{h: h, fake: fake, cookie: sessionCookie(t, rec), csrf: resp.CSRFToken}
}

func (e *env) req(method, path string) *httptest.ResponseRecorder {
	return do(e.h, method, path, "", map[string]string{csrfHeader: e.csrf}, e.cookie)
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, code int, msg string) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("code %d, want %d, body %s", rec.Code, code, rec.Body)
	}
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || m["error"] != msg {
		t.Fatalf("body %s, want error %q", rec.Body, msg)
	}
}

func TestHostsList(t *testing.T) {
	e := newEnv(t, nil)
	rec := e.req("GET", "/api/hosts")
	if rec.Code != 200 {
		t.Fatalf("code %d", rec.Code)
	}
	want := `[{"id":"local","name":"local","kind":"local","status":"online","error":"","engine":{"version":"27.0","os":"linux","arch":"amd64"}}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestListContainers(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.Containers = []docker.ContainerSummary{{
			ID: "abc", Name: "web", Image: "nginx", State: "running", Status: "Up 1 hour",
			Created: created, Ports: []docker.Port{{IP: "0.0.0.0", Private: 80, Public: 8080, Type: "tcp"}},
			Labels: map[string]string{"com.docker.compose.project": "shop"}, ComposeProject: "shop",
		}}
	})
	rec := e.req("GET", "/api/hosts/local/containers?all=1")
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	want := `[{"id":"abc","name":"web","image":"nginx","state":"running","status":"Up 1 hour","created":"2026-01-02T03:04:05Z","ports":[{"ip":"0.0.0.0","private":80,"public":8080,"type":"tcp"}],"labels":{"com.docker.compose.project":"shop"},"composeProject":"shop"}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if calls := e.fake.Recorded(); calls[len(calls)-1] != "list all=true" {
		t.Fatalf("calls %v", calls)
	}
	e.req("GET", "/api/hosts/local/containers")
	if calls := e.fake.Recorded(); calls[len(calls)-1] != "list all=false" {
		t.Fatalf("calls %v", calls)
	}
}

func TestListContainersEmptyIsArray(t *testing.T) {
	e := newEnv(t, nil)
	if got := strings.TrimSpace(e.req("GET", "/api/hosts/local/containers").Body.String()); got != "[]" {
		t.Fatalf("got %s", got)
	}
}

func TestContainerActionCallsAPI(t *testing.T) {
	for _, a := range []string{"start", "stop", "restart", "pause", "unpause", "kill"} {
		t.Run(a, func(t *testing.T) {
			e := newEnv(t, nil)
			rec := e.req("POST", "/api/hosts/local/containers/abc/"+a)
			if rec.Code != 204 {
				t.Fatalf("code %d %s", rec.Code, rec.Body)
			}
			calls := e.fake.Recorded()
			if calls[len(calls)-1] != "action abc "+a {
				t.Fatalf("calls %v", calls)
			}
		})
	}
}

func TestUnknownAction400(t *testing.T) {
	e := newEnv(t, nil)
	wantError(t, e.req("POST", "/api/hosts/local/containers/abc/explode"), 400, "unknown action")
	for _, c := range e.fake.Recorded() {
		if strings.HasPrefix(c, "action") {
			t.Fatalf("action called: %v", e.fake.Recorded())
		}
	}
}

func TestActionOnMissingContainer404(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.ActionErr = docker.ErrNotFound })
	wantError(t, e.req("POST", "/api/hosts/local/containers/gone/start"), 404, "container not found")
}

func TestOtherDockerErrorIs502(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.ActionErr = errors.New("container is paused") })
	wantError(t, e.req("POST", "/api/hosts/local/containers/abc/stop"), 502, "container is paused")
}

func TestRemoveContainer(t *testing.T) {
	e := newEnv(t, nil)
	rec := e.req("DELETE", "/api/hosts/local/containers/abc?force=1&volumes=1")
	if rec.Code != 204 {
		t.Fatalf("code %d", rec.Code)
	}
	calls := e.fake.Recorded()
	if calls[len(calls)-1] != "remove abc force=true volumes=true" {
		t.Fatalf("calls %v", calls)
	}
	e.req("DELETE", "/api/hosts/local/containers/abc")
	calls = e.fake.Recorded()
	if calls[len(calls)-1] != "remove abc force=false volumes=false" {
		t.Fatalf("calls %v", calls)
	}
	e.fake.RemoveErr = docker.ErrNotFound
	wantError(t, e.req("DELETE", "/api/hosts/local/containers/abc"), 404, "container not found")
}

// stop=1 stops the container first and then removes it, so removing a running
// container does not end in the engine's "stop it first" error.
func TestRemoveContainerStopsFirst(t *testing.T) {
	e := newEnv(t, nil)
	rec := e.req("DELETE", "/api/hosts/local/containers/abc?stop=1&volumes=1")
	if rec.Code != 204 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body)
	}
	calls := e.fake.Recorded()
	if n := len(calls); n < 2 || calls[n-2] != "action abc stop" || calls[n-1] != "remove abc force=true volumes=true" {
		t.Fatalf("calls %v", calls)
	}
	// A stop that fails for another reason does not block the removal.
	e.fake.ActionErr = errors.New("cannot stop")
	if rec := e.req("DELETE", "/api/hosts/local/containers/abc?stop=1"); rec.Code != 204 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body)
	}
	e.fake.ActionErr = docker.ErrNotFound
	wantError(t, e.req("DELETE", "/api/hosts/local/containers/abc?stop=1"), 404, "container not found")
}

func TestUnreachableHost503(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.PingErr = errors.New("permission denied on /var/run/docker.sock") })
	wantError(t, e.req("GET", "/api/hosts/local/containers"), 503, "permission denied on /var/run/docker.sock")
	wantError(t, e.req("POST", "/api/hosts/local/containers/abc/start"), 503, "permission denied on /var/run/docker.sock")
	// the host list still works and shows the error
	rec := e.req("GET", "/api/hosts")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"unreachable"`) || !strings.Contains(rec.Body.String(), "permission denied") {
		t.Fatalf("hosts: %d %s", rec.Code, rec.Body)
	}
}

func TestUnknownHost404(t *testing.T) {
	e := newEnv(t, nil)
	wantError(t, e.req("GET", "/api/hosts/nope/containers"), 404, "unknown host")
	wantError(t, e.req("POST", "/api/hosts/nope/containers/abc/start"), 404, "unknown host")
}

func TestLogsTailDefaultAndCap(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.LogChunks = []string{"x"} })
	for _, tc := range []struct {
		query string
		want  int
	}{{"", 500}, {"?tail=99999", 10000}, {"?tail=10000", 10000}, {"?tail=0", 0}, {"?tail=20", 20}} {
		rec := e.req("GET", "/api/hosts/local/containers/abc/logs"+tc.query)
		if rec.Code != 200 {
			t.Fatalf("%q code %d %s", tc.query, rec.Code, rec.Body)
		}
		if got := e.fake.LastLogOptions().Tail; got != tc.want {
			t.Fatalf("%q tail = %d, want %d", tc.query, got, tc.want)
		}
	}
	for _, q := range []string{"?tail=all", "?tail=-1", "?tail=abc", "?tail="} {
		wantError(t, e.req("GET", "/api/hosts/local/containers/abc/logs"+q), 400, "invalid tail")
	}
}

func TestLogsSinceValidation(t *testing.T) {
	e := newEnv(t, nil)
	for _, q := range []string{"2026-01-02T03:04:05Z", "1700000000"} {
		if rec := e.req("GET", "/api/hosts/local/containers/abc/logs?since="+q); rec.Code != 200 {
			t.Fatalf("since %s: %d", q, rec.Code)
		}
		if got := e.fake.LastLogOptions().Since; got != q {
			t.Fatalf("since %q, want %q", got, q)
		}
	}
	wantError(t, e.req("GET", "/api/hosts/local/containers/abc/logs?since=yesterday"), 400, "invalid since")
}

func TestLogsNonFollowPlainText(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.LogChunks = []string{"line one\n", "line two\n"} })
	rec := e.req("GET", "/api/hosts/local/containers/abc/logs?timestamps=1&follow=0")
	if rec.Code != 200 {
		t.Fatalf("code %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("content-type %q", ct)
	}
	if rec.Body.String() != "line one\nline two\n" {
		t.Fatalf("body %q", rec.Body)
	}
	o := e.fake.LastLogOptions()
	if !o.Timestamps || o.Follow || !o.Stdout || !o.Stderr {
		t.Fatalf("opts %+v", o)
	}
	if !e.fake.LogStreams()[0].Closed() {
		t.Fatal("log stream not closed")
	}
}

func TestLogsMissingContainer404(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.LogsErr = docker.ErrNotFound })
	wantError(t, e.req("GET", "/api/hosts/local/containers/abc/logs"), 404, "container not found")
	wantError(t, e.req("GET", "/api/hosts/local/containers/abc/logs?follow=1"), 404, "container not found")
}

func wsURL(srv *httptest.Server) string { return "ws" + strings.TrimPrefix(srv.URL, "http") }

func TestLogsFollowWebSocket(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.LogChunks = []string{"first\n", "second\n"} })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/containers/abc/logs?follow=1&tail=5", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{e.cookie.String()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	for _, want := range []string{"first\n", "second\n"} {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ != websocket.MessageText || string(data) != want {
			t.Fatalf("got %v %q, want %q", typ, data, want)
		}
	}
	if o := e.fake.LastLogOptions(); !o.Follow || o.Tail != 5 {
		t.Fatalf("opts %+v", o)
	}
	// Client disconnect must close the docker stream.
	conn.Close(websocket.StatusNormalClosure, "")
	deadline := time.Now().Add(3 * time.Second)
	for !e.fake.LogStreams()[0].Closed() {
		if time.Now().After(deadline) {
			t.Fatal("docker log stream not closed after client disconnect")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLogsFollowRejectsCrossOrigin(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.LogChunks = []string{"x"} })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/containers/abc/logs?follow=1", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{e.cookie.String()}, "Origin": []string{"https://evil.example"}},
	})
	if err == nil {
		t.Fatal("cross-origin websocket accepted")
	}
	if resp == nil || resp.StatusCode != 403 {
		t.Fatalf("resp %+v err %v", resp, err)
	}
	for _, s := range e.fake.LogStreams() {
		if !s.Closed() {
			t.Fatal("docker log stream leaked after rejected handshake")
		}
	}
}

func TestLogsFollowRequiresAuth(t *testing.T) {
	e := newEnv(t, nil)
	rec := do(e.h, "GET", "/api/hosts/local/containers/abc/logs?follow=1", "", nil)
	wantError(t, rec, 401, "not signed in")
}

func TestContainerRoutesRequireAuth(t *testing.T) {
	e := newEnv(t, nil)
	for _, rt := range [][2]string{
		{"GET", "/api/hosts"},
		{"GET", "/api/hosts/local/containers"},
		{"POST", "/api/hosts/local/containers/abc/start"},
		{"DELETE", "/api/hosts/local/containers/abc"},
		{"GET", "/api/hosts/local/containers/abc/logs"},
	} {
		wantError(t, do(e.h, rt[0], rt[1], "", nil), 401, "not signed in")
	}
	// state-changing calls also need the CSRF token
	rec := do(e.h, "POST", "/api/hosts/local/containers/abc/start", "", nil, e.cookie)
	wantError(t, rec, 403, "invalid csrf token")
}

func TestMethodNotAllowedDoesNotLeakRoutes(t *testing.T) {
	e := newEnv(t, nil)
	wantError(t, do(e.h, "POST", "/api/auth/me", "", nil), 401, "not signed in")
	wantError(t, e.req("POST", "/api/auth/me"), 405, "method not allowed")
	wantError(t, e.req("PUT", "/api/hosts"), 405, "method not allowed")
	wantError(t, e.req("GET", "/api/nope"), 404, "not found")
	wantError(t, do(e.h, "GET", "/api/nope", "", nil), 401, "not signed in")
}

// setLogPing shortens the WebSocket keepalive for a test and counts pings.
func setLogPing(t *testing.T, interval, timeout time.Duration) (ok, failed *atomic.Int32) {
	t.Helper()
	ok, failed = new(atomic.Int32), new(atomic.Int32)
	logPing.Lock()
	oldI, oldT, oldH := logPing.interval, logPing.timeout, logPing.hook
	logPing.interval, logPing.timeout = interval, timeout
	logPing.hook = func(err error) {
		if err != nil {
			failed.Add(1)
			return
		}
		ok.Add(1)
	}
	logPing.Unlock()
	t.Cleanup(func() {
		logPing.Lock()
		logPing.interval, logPing.timeout, logPing.hook = oldI, oldT, oldH
		logPing.Unlock()
	})
	return ok, failed
}

func dialLogs(t *testing.T, ctx context.Context, srv *httptest.Server, e *env) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/containers/abc/logs?follow=1", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{e.cookie.String()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestLogsFollowKeepalivePings(t *testing.T) {
	pings, _ := setLogPing(t, 50*time.Millisecond, time.Second)
	e := newEnv(t, nil) // no log output: a quiet container
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialLogs(t, ctx, srv, e)
	defer conn.CloseNow()

	readErr := make(chan error, 1)
	go func() { // Read answers the server's pings while it waits for data.
		_, _, err := conn.Read(ctx)
		readErr <- err
	}()
	select {
	case err := <-readErr:
		t.Fatalf("stream ended on a quiet container: %v", err)
	case <-time.After(350 * time.Millisecond):
	}
	if n := pings.Load(); n < 3 {
		t.Fatalf("%d successful pings in 350ms, want >= 3", n)
	}
	if e.fake.LogStreams()[0].Closed() {
		t.Fatal("docker log stream closed while the client is alive")
	}
}

func TestLogsFollowFailedPingEndsStream(t *testing.T) {
	_, failed := setLogPing(t, 50*time.Millisecond, 50*time.Millisecond)
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialLogs(t, ctx, srv, e) // never Reads, so never answers pings
	defer conn.CloseNow()

	deadline := time.Now().Add(3 * time.Second)
	for !e.fake.LogStreams()[0].Closed() {
		if time.Now().After(deadline) {
			t.Fatal("docker log stream not closed after an unanswered ping")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if failed.Load() == 0 {
		t.Fatal("no failed ping recorded")
	}
}

// The production http.Server sets ReadTimeout; the hijacked WebSocket
// connection must not inherit it.
func TestLogsFollowSurvivesServerReadTimeout(t *testing.T) {
	e := newEnv(t, nil)
	srv := httptest.NewUnstartedServer(e.h)
	srv.Config.ReadTimeout = 100 * time.Millisecond
	srv.Start()
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialLogs(t, ctx, srv, e)
	defer conn.CloseNow()

	readErr := make(chan error, 1)
	go func() {
		_, _, err := conn.Read(ctx)
		readErr <- err
	}()
	select {
	case err := <-readErr:
		t.Fatalf("stream ended within 4x ReadTimeout: %v", err)
	case <-time.After(400 * time.Millisecond):
	}
}

// A plain log download must not be cut off by the server's ReadTimeout while
// it is still streaming (net/http cancels the request context at that deadline).
func TestLogsDownloadOutlivesServerReadTimeout(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.LogChunks = []string{"one\n", "two\n", "three\n", "four\n", "five\n"}
		f.LogChunkDelay = 60 * time.Millisecond // 300ms in total
	})
	srv := httptest.NewUnstartedServer(e.h)
	srv.Config.ReadTimeout = 100 * time.Millisecond
	srv.Start()
	defer srv.Close()

	req, err := http.NewRequest("GET", srv.URL+"/api/hosts/local/containers/abc/logs?tail=10", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(e.cookie)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if want := "one\ntwo\nthree\nfour\nfive\n"; string(body) != want {
		t.Fatalf("body %q, want %q", body, want)
	}
}
