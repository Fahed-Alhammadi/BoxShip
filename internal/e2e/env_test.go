package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/agent"
	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/server"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

const testPassword = "correct horse battery staple"

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// env is a BoxShip server as cmd/boxship wires it (store, secret
// box, local host, hub, server.New) on a real HTTP listener, with its
// local host on a fake engine.
type env struct {
	t     *testing.T
	srv   *httptest.Server
	url   *url.URL
	st    *store.Store
	hub   *hosts.Hub
	logs  *syncBuf
	local *xEngine
	admin *browser
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, nil)
}

// newEnvWith is newEnv with a hook that changes the server's dependencies
// before server.New (localAPI is the local host's engine client).
func newEnvWith(t *testing.T, with func(d *server.Deps, localAPI docker.API)) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "boxship.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := secret.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(context.Background(), "admin", hash, true); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, st: st, logs: &syncBuf{}}
	logger := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	e.local = startXEngine(t, "server-host", "ENGINE-LOCAL")
	localAPI, err := docker.NewClient("unix://" + e.local.Sock)
	if err != nil {
		t.Fatal(err)
	}
	local := hosts.NewLocal(localAPI, "local", "")
	e.hub = hosts.NewHub(st, logger)
	e.hub.ProbeInterval = 200 * time.Millisecond
	e.hub.ProbeTimeout = 5 * time.Second
	e.hub.SetLocal(local)
	t.Cleanup(e.hub.CloseAll)

	deps := server.Deps{
		Cfg:       config.Config{},
		Store:     st,
		Sessions:  &auth.Sessions{Store: st},
		Limiter:   &auth.LoginLimiter{Max: 100, Window: time.Minute},
		Hosts:     hosts.NewMulti(local, e.hub),
		Logger:    logger,
		Secrets:   box,
		Hub:       e.hub,
		LocalHost: local,
	}
	if with != nil {
		with(&deps, localAPI)
	}
	h := server.New(deps)
	e.srv = httptest.NewServer(h)
	t.Cleanup(e.srv.Close)
	e.url, _ = url.Parse(e.srv.URL)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("server log:\n%s", e.logs.String())
		}
	})
	e.admin = e.signIn("admin", testPassword)
	return e
}

// createUser adds a regular user directly in the store (no forced
// password change) and returns its ID.
func (e *env) createUser(name string) int64 {
	e.t.Helper()
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		e.t.Fatal(err)
	}
	u, err := e.st.CreateUser(context.Background(), name, hash, false)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.ID
}

// browser is a signed-in client: cookie jar, CSRF token, same-origin
// WebSockets.
type browser struct {
	e    *env
	hc   *http.Client
	csrf string
}

func (e *env) signIn(user, password string) *browser {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &browser{e: e, hc: &http.Client{Jar: jar, Timeout: 60 * time.Second}}
	var resp struct {
		CSRFToken string `json:"csrfToken"`
	}
	if code := b.json("POST", "/api/auth/login", map[string]string{"username": user, "password": password}, &resp); code != 200 {
		e.t.Fatalf("sign in as %s: %d", user, code)
	}
	b.csrf = resp.CSRFToken
	return b
}

// do sends a request with the session and CSRF token; the caller closes
// the body.
func (b *browser) do(method, path string, body io.Reader, header ...string) *http.Response {
	b.e.t.Helper()
	req, err := http.NewRequest(method, b.e.srv.URL+path, body)
	if err != nil {
		b.e.t.Fatal(err)
	}
	req.Header.Set("X-Requested-With", "boxship")
	if b.csrf != "" {
		req.Header.Set("X-CSRF-Token", b.csrf)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := b.hc.Do(req)
	if err != nil {
		b.e.t.Fatalf("%s %s: %v", method, path, err)
	}
	return res
}

// json sends in as JSON (nil: no body), decodes the answer into out (when
// not nil and the status is 2xx) and returns the status.
func (b *browser) json(method, path string, in, out any) int {
	b.e.t.Helper()
	var body io.Reader
	var hdr []string
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			b.e.t.Fatal(err)
		}
		body, hdr = bytes.NewReader(raw), []string{"Content-Type", "application/json"}
	}
	res := b.do(method, path, body, hdr...)
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if out != nil && res.StatusCode/100 == 2 {
		if err := json.Unmarshal(raw, out); err != nil {
			b.e.t.Fatalf("%s %s: decode %q: %v", method, path, raw, err)
		}
	}
	if res.StatusCode/100 != 2 {
		b.e.t.Logf("%s %s → %d %s", method, path, res.StatusCode, bytes.TrimSpace(raw))
	}
	return res.StatusCode
}

// body sends a request and returns the status and the whole body.
func (b *browser) body(method, path string, body io.Reader, header ...string) (int, []byte) {
	b.e.t.Helper()
	res := b.do(method, path, body, header...)
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		b.e.t.Fatalf("%s %s: read body: %v", method, path, err)
	}
	return res.StatusCode, raw
}

// ws opens a WebSocket on path the way the browser does (session cookie,
// same Origin). The status of a refused handshake is returned with err.
func (b *browser) ws(ctx context.Context, path string) (*websocket.Conn, int, error) {
	u := *b.e.url
	u.Scheme = "ws"
	full := u.String() + path
	hdr := http.Header{"Origin": []string{b.e.srv.URL}}
	for _, c := range b.hc.Jar.Cookies(b.e.url) {
		hdr.Add("Cookie", c.Name+"="+c.Value)
	}
	conn, res, err := websocket.Dial(ctx, full, &websocket.DialOptions{HTTPHeader: hdr})
	code := 0
	if res != nil {
		code = res.StatusCode
	}
	if err == nil {
		conn.SetReadLimit(8 << 20)
	}
	return conn, code, err
}

// listHosts returns GET /api/hosts.
func (b *browser) listHosts() []hosts.Host {
	b.e.t.Helper()
	var hs []hosts.Host
	if code := b.json("GET", "/api/hosts", nil, &hs); code != 200 {
		b.e.t.Fatalf("list hosts: %d", code)
	}
	return hs
}

func findHost(hs []hosts.Host, id string) (hosts.Host, bool) {
	for _, h := range hs {
		if h.ID == id {
			return h, true
		}
	}
	return hosts.Host{}, false
}

// waitHost waits until cond holds for host id in the admin's host list.
func (e *env) waitHost(id, what string, cond func(hosts.Host, bool) bool) hosts.Host {
	e.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		h, ok := findHost(e.admin.listHosts(), id)
		if cond(h, ok) {
			return h
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("host %s: not %s within 15s (status %q, error %q)", id, what, h.Status, h.Error)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (e *env) waitOnline(id string) hosts.Host {
	e.t.Helper()
	return e.waitHost(id, "online", func(h hosts.Host, ok bool) bool { return ok && h.Status == hosts.Online })
}

// addHost adds an agent host through the API; returns its ID and token.
func (e *env) addHost(name string) (id, token string) {
	e.t.Helper()
	var resp struct {
		Host      hosts.Host `json:"host"`
		JoinToken string     `json:"joinToken"`
	}
	if code := e.admin.json("POST", "/api/hosts", map[string]string{"name": name}, &resp); code != http.StatusCreated {
		e.t.Fatalf("add host %s: %d", name, code)
	}
	return resp.Host.ID, resp.JoinToken
}

// runningAgent is a real agent.Agent connected to the env's server.
type runningAgent struct {
	*agent.Agent
	logs   *syncBuf
	engine *xEngine
	cancel context.CancelFunc
	done   chan error
}

// startAgent runs an agent for engine with the join token, from dataDir
// ("" = a new one). The agent believes it runs in the container selfID (its
// mount table says so, and the engine lists that container). opts change
// the agent before it runs (its Docker client is already set).
func (e *env) startAgent(name, token string, engine *xEngine, selfID, dataDir string, opts ...func(*agent.Agent)) *runningAgent {
	e.t.Helper()
	if dataDir == "" {
		dataDir = e.t.TempDir()
	}
	api, err := docker.NewClient("unix://" + engine.Sock)
	if err != nil {
		e.t.Fatal(err)
	}
	logs := &syncBuf{}
	mountinfo := "1 0 0:1 / / rw - overlay overlay rw\n"
	if selfID != "" {
		mountinfo += "2 1 0:2 /var/lib/docker/containers/" + selfID + "/hostname /etc/hostname rw - ext4 /dev/sda1 rw\n"
	}
	a := &agent.Agent{
		Config: agent.Config{ServerURL: e.url, JoinToken: token, AllowInsecure: true,
			DataDir: dataDir, DockerHost: "unix://" + engine.Sock},
		Docker: api,
		Logger: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Level:  new(slog.LevelVar),
		Root:   fstest.MapFS{"proc/self/mountinfo": {Data: []byte(mountinfo)}},
	}
	for _, o := range opts {
		o(a)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ra := &runningAgent{Agent: a, logs: logs, engine: engine, cancel: cancel, done: make(chan error, 1)}
	go func() { ra.done <- a.Run(ctx) }()
	e.t.Cleanup(func() {
		ra.stop(e.t)
		if e.t.Failed() {
			e.t.Logf("agent %s log:\n%s", name, logs.String())
		}
	})
	return ra
}

// stop cancels the agent and waits for Run to return (idempotent).
func (ra *runningAgent) stop(t *testing.T) {
	ra.cancel()
	select {
	case err, ok := <-ra.done:
		if ok && err != nil {
			t.Errorf("agent ended with %v", err)
		}
		if ok {
			close(ra.done)
		}
	case <-time.After(15 * time.Second):
		t.Error("agent did not stop within 15s")
	}
}

// selfContainer is the container an agent runs in on its fake engine.
func selfContainer(id string) enginetest.Container {
	return enginetest.Container{ID: id, Name: "boxship-agent", Image: "ghcr.io/fahed-alhammadi/boxship:latest",
		State: "running", Labels: map[string]string{}}
}

// webContainer is an ordinary container on a fake engine.
func webContainer(id, name string) enginetest.Container {
	return enginetest.Container{ID: id, Name: name, Image: "nginx:latest", State: "running", Labels: map[string]string{}}
}

// eventually polls cond until it holds or the timeout passes.
func eventually(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %s", what, timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// readUntil reads WebSocket frames until match returns true for one of
// them; it fails the test on a read error or timeout.
func readUntil(t *testing.T, ctx context.Context, conn *websocket.Conn, what string, match func(websocket.MessageType, []byte) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if match(typ, data) {
			return
		}
	}
}

// closeStatus waits for the server to close conn and returns the status
// and the last text frame before the close.
func closeStatus(ctx context.Context, conn *websocket.Conn, timeout time.Duration) (websocket.StatusCode, string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	last := ""
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return 0, last, errors.New("socket still open")
			}
			return websocket.CloseStatus(err), last, nil
		}
		if typ == websocket.MessageText {
			last = string(data)
		}
	}
}

// hexID is a 64-hex container ID made of one repeated byte pair.
func hexID(pair string) string { return strings.Repeat(pair, 32) }
