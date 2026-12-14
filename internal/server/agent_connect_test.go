package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

// b2Env is a server with a hub on a real HTTP listener, an admin session,
// a fake engine for agents, captured logs and a settable clock.
type b2Env struct {
	srv     *httptest.Server
	h       http.Handler
	st      *store.Store
	hub     *hosts.Hub
	local   *hosts.Local
	limiter *auth.LoginLimiter
	admin   session
	logs    *syncBuffer
	sock    string
	eng     *enginetest.Engine
	dbPath  string

	clockMu sync.Mutex
	clock   time.Time
}

func (e *b2Env) now() time.Time {
	e.clockMu.Lock()
	defer e.clockMu.Unlock()
	if e.clock.IsZero() {
		return time.Now()
	}
	return e.clock
}

func (e *b2Env) setClock(t time.Time) {
	e.clockMu.Lock()
	e.clock = t
	e.clockMu.Unlock()
}

func b2NewEnv(t *testing.T, mutate func(*Deps)) *b2Env {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "b2.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hash, _ := auth.HashPassword(testPassword)
	if _, err := st.CreateUser(context.Background(), "admin", hash, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(context.Background(), "bob", hash, false); err != nil {
		t.Fatal(err)
	}
	e := &b2Env{st: st, dbPath: dbPath, logs: &syncBuffer{}, limiter: &auth.LoginLimiter{Max: 5, Window: 15 * time.Minute}}
	logger := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.hub = hosts.NewHub(st, logger)
	e.hub.ProbeInterval = 50 * time.Millisecond
	e.hub.ProbeTimeout = 2 * time.Second
	e.hub.Now = e.now
	t.Cleanup(e.hub.CloseAll)
	fake := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}}
	e.local = hosts.NewLocal(fake, "local", "")
	e.hub.SetLocal(e.local)
	e.sock, e.eng = enginetest.Start(t)
	d := Deps{
		Cfg: config.Config{TrustedProxies: []netip.Prefix{
			netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128"),
		}},
		Store: st, Sessions: &auth.Sessions{Store: st}, Limiter: e.limiter, Logger: logger,
		Hosts: hosts.NewMulti(e.local, e.hub), Hub: e.hub, LocalHost: e.local, Now: e.now,
	}
	if mutate != nil {
		mutate(&d)
	}
	e.h = New(d)
	e.srv = httptest.NewServer(e.h)
	t.Cleanup(e.srv.Close)
	e.admin = signIn(t, e.h, "admin")
	return e
}

// addHost adds a host through the API and returns its id and token.
func (e *b2Env) addHost(t *testing.T, name string) (id, token string) {
	t.Helper()
	rec := e.admin.do(e.h, "POST", "/api/hosts", `{"name":"`+name+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add host: %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		Host      hosts.Host `json:"host"`
		JoinToken string     `json:"joinToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Host.ID, resp.JoinToken
}

// b2Forwarded adds X-Forwarded-For (the test server trusts loopback), so
// each test agent can come from its own client address.
type b2Forwarded struct{ ip string }

func (f b2Forwarded) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if f.ip != "" {
		r.Header.Set("X-Forwarded-For", f.ip)
	}
	return http.DefaultTransport.RoundTrip(r)
}

type b2Agent struct {
	key   ed25519.PrivateKey
	token string
	hello tunnel.Hello
	ip    string
}

type b2Conn struct {
	sess    *tunnel.AgentSession
	welcome tunnel.Welcome
	done    chan error
}

// dial connects an agent whose docker streams go to the fake engine.
func (e *b2Env) dial(t *testing.T, a b2Agent) (*b2Conn, error) {
	t.Helper()
	if a.key == nil {
		_, a.key, _ = ed25519.GenerateKey(rand.Reader)
	}
	if a.ip == "" {
		a.ip = "198.51.100.10"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, wel, err := tunnel.DialAgent(ctx, tunnel.AgentConfig{
		URL: e.srv.URL, Key: a.key, JoinToken: a.token, Hello: a.hello,
		HTTPClient: &http.Client{Transport: b2Forwarded{ip: a.ip}},
	})
	if err != nil {
		return nil, err
	}
	c := &b2Conn{sess: sess, welcome: wel, done: make(chan error, 1)}
	sctx, scancel := context.WithCancel(context.Background())
	go func() {
		c.done <- sess.Serve(sctx, map[tunnel.Kind]func(net.Conn){tunnel.KindDocker: tunnel.DialPipe("unix", e.sock)})
	}()
	t.Cleanup(func() {
		scancel()
		sess.Close()
	})
	return c, nil
}

func (e *b2Env) mustDial(t *testing.T, a b2Agent) *b2Conn {
	t.Helper()
	c, err := e.dial(t, a)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	return c
}

func b2Refused(t *testing.T, err error, code tunnel.CloseCode) *tunnel.RefusedError {
	t.Helper()
	var re *tunnel.RefusedError
	if !errors.As(err, &re) || re.Code != code {
		t.Fatalf("got %v, want refusal %d", err, code)
	}
	return re
}

func b2Closed(t *testing.T, c *b2Conn, code tunnel.CloseCode) {
	t.Helper()
	select {
	case err := <-c.done:
		var ce *tunnel.CloseError
		if !errors.As(err, &ce) {
			t.Fatalf("agent ended with %v, want close %d", err, code)
		}
		// The WebSocket library reports 1001 as a plain EOF.
		if ce.Code != code && !(code == tunnel.CloseGoingAway && ce.Code == 0) {
			t.Fatalf("agent closed with %d (%s), want %d", ce.Code, ce.Reason, code)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("agent not closed (want %d)", code)
	}
}

func (e *b2Env) waitStatus(t *testing.T, id string, want hosts.Status) hosts.Host {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		h, _, err := e.hub.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if h.Status == want {
			return h
		}
		if time.Now().After(deadline) {
			t.Fatalf("host %s is %s (%s), want %s", id, h.Status, h.Error, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func b2SetVersion(t *testing.T, v string) {
	t.Helper()
	old := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = old })
}

func TestEnrolWithToken(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	c := e.mustDial(t, b2Agent{token: token, hello: tunnel.Hello{Hostname: "nas-1"}})
	if c.welcome.HostID != id || c.welcome.HostName != "nas" || c.welcome.LogLevel == "" {
		t.Fatalf("welcome %+v", c.welcome)
	}
	h := e.waitStatus(t, id, hosts.Online)
	if h.Agent.Hostname != "nas-1" || h.Agent.FirstAddr != "198.51.100.10" || h.Agent.RemoteAddr != "198.51.100.10" ||
		!strings.HasPrefix(h.Agent.Fingerprint, "SHA256:") || h.Agent.JoinTokenExpiresAt != nil {
		t.Fatalf("agent %+v", h.Agent)
	}
	row, _ := e.st.HostByID(context.Background(), id)
	if !row.HasKey || row.JoinTokenExpiresAt != nil {
		t.Fatalf("row %+v", row)
	}
	// Engine routes work through the tunnel.
	rec := e.admin.do(e.h, "GET", "/api/hosts/"+id+"/containers", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"web"`) {
		t.Fatalf("containers: %d %s", rec.Code, rec.Body)
	}
}

func TestTokenSingleUse(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	e.mustDial(t, b2Agent{token: token})
	e.waitStatus(t, id, hosts.Online)
	_, err := e.dial(t, b2Agent{token: token, ip: "198.51.100.20"})
	re := b2Refused(t, err, tunnel.CloseAuthFailed)
	if !strings.Contains(re.Message, "join token rejected") {
		t.Fatalf("message %q", re.Message)
	}
	time.Sleep(100 * time.Millisecond)
	e.waitStatus(t, id, hosts.Online)
}

func TestTokenExpired(t *testing.T) {
	e := b2NewEnv(t, nil)
	start := time.Now()
	e.setClock(start)
	id, token := e.addHost(t, "nas")
	e.setClock(start.Add(25 * time.Hour)) // default lifetime 24 h
	_, err := e.dial(t, b2Agent{token: token})
	b2Refused(t, err, tunnel.CloseAuthFailed)
	if h := e.waitStatus(t, id, hosts.Pending); !strings.Contains(h.Error, "expired") {
		t.Fatalf("pending error %q", h.Error)
	}
}

func TestKeyAuthAfterRestart(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	c := e.mustDial(t, b2Agent{key: key, token: token})
	e.waitStatus(t, id, hosts.Online)
	c.sess.Close()
	e.waitStatus(t, id, hosts.Offline)
	c2 := e.mustDial(t, b2Agent{key: key})
	if c2.welcome.HostID != id {
		t.Fatalf("welcome %+v", c2.welcome)
	}
	e.waitStatus(t, id, hosts.Online)
}

func TestUnknownKeyRefused(t *testing.T) {
	e := b2NewEnv(t, nil)
	e.addHost(t, "nas")
	_, err := e.dial(t, b2Agent{})
	re := b2Refused(t, err, tunnel.CloseAuthFailed)
	if !strings.Contains(re.Message, "not known") {
		t.Fatalf("message %q", re.Message)
	}
}

// b2RawHello runs the handshake by hand so a test can break the hello.
func (e *b2Env) rawHello(t *testing.T, mutate func(h *tunnel.Hello, key ed25519.PrivateKey, nonce []byte)) tunnel.Refused {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.srv.URL, "http")+tunnel.Path,
		&websocket.DialOptions{Subprotocols: []string{tunnel.Subprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	_, b, err := ws.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ch tunnel.Challenge
	_ = json.Unmarshal(b, &ch)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	pub := key.Public().(ed25519.PublicKey)
	h := tunnel.Hello{Type: tunnel.TypeHello, Protocol: tunnel.Protocol, Version: "dev", PublicKey: pub,
		DialedHost: strings.TrimPrefix(e.srv.URL, "http://")}
	h.Signature = ed25519.Sign(key, tunnel.SignedPayload(ch.Nonce, pub, h.DialedHost))
	mutate(&h, key, ch.Nonce)
	b, _ = json.Marshal(h)
	if err := ws.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	_, b, err = ws.Read(ctx)
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	var ref tunnel.Refused
	_ = json.Unmarshal(b, &ref)
	return ref
}

func TestBadSignatureRefused(t *testing.T) {
	e := b2NewEnv(t, nil)
	_, token := e.addHost(t, "nas")
	ref := e.rawHello(t, func(h *tunnel.Hello, _ ed25519.PrivateKey, _ []byte) {
		h.JoinToken = token
		h.Signature[0] ^= 0xff
	})
	if ref.Type != tunnel.TypeRefused || ref.Code != tunnel.CloseAuthFailed {
		t.Fatalf("reply %+v", ref)
	}
	// The token was not consumed.
	if _, err := e.dial(t, b2Agent{token: token}); err != nil {
		t.Fatalf("token after a bad signature: %v", err)
	}
}

func TestDialedHostMismatchRefused(t *testing.T) {
	e := b2NewEnv(t, nil)
	_, token := e.addHost(t, "nas")
	ref := e.rawHello(t, func(h *tunnel.Hello, key ed25519.PrivateKey, nonce []byte) {
		h.JoinToken = token
		h.DialedHost = "boxship.example.com"
		h.Signature = ed25519.Sign(key, tunnel.SignedPayload(nonce, h.PublicKey, h.DialedHost))
	})
	if ref.Code != tunnel.CloseAuthFailed || !strings.Contains(ref.Message, "dialled") {
		t.Fatalf("reply %+v", ref)
	}
}

func TestAgentExpectedHostTrustsProxyOnly(t *testing.T) {
	s := &server{Deps: Deps{Cfg: config.Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}}}
	r := httptest.NewRequest("GET", tunnel.Path, nil)
	r.Host = "internal:8080"
	r.RemoteAddr = "10.1.2.3:4000"
	r.Header.Set("X-Forwarded-Host", "boxship.example.com")
	if got := s.agentExpectedHost(r); got != "boxship.example.com" {
		t.Fatalf("trusted proxy: %q", got)
	}
	// Regression (review L3): a proxy that appends puts its value last; a
	// client-sent value before it is ignored, in one header or several.
	r.Header.Set("X-Forwarded-Host", "attacker.example, boxship.example.com")
	if got := s.agentExpectedHost(r); got != "boxship.example.com" {
		t.Fatalf("appended list: %q", got)
	}
	r.Header.Set("X-Forwarded-Host", "attacker.example")
	r.Header.Add("X-Forwarded-Host", "boxship.example.com")
	if got := s.agentExpectedHost(r); got != "boxship.example.com" {
		t.Fatalf("repeated header: %q", got)
	}
	r.Header.Set("X-Forwarded-Host", "boxship.example.com")
	r.RemoteAddr = "203.0.113.5:4000"
	if got := s.agentExpectedHost(r); got != "internal:8080" {
		t.Fatalf("untrusted peer: %q", got)
	}
}

func TestVersionRefusedRecordsError(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	c := e.mustDial(t, b2Agent{key: key, token: token})
	e.waitStatus(t, id, hosts.Online)
	c.sess.Close()
	e.waitStatus(t, id, hosts.Offline)

	// A 1.x server accepts 0.x agents (to update them); 2.x and 1.x don't mix.
	b2SetVersion(t, "2.0.0")
	_, err := e.dial(t, b2Agent{key: key, hello: tunnel.Hello{Version: "1.0.0"}})
	re := b2Refused(t, err, tunnel.CloseIncompatible)
	if !strings.Contains(re.Message, "1.0.0") || strings.HasPrefix(re.Message, "incompatible") {
		t.Fatalf("message %q", re.Message)
	}
	h := e.waitStatus(t, id, hosts.Refused)
	if !strings.Contains(h.Error, "update") {
		t.Fatalf("host error %q", h.Error)
	}
	// A version refusal does not count against the address.
	if !e.limiter.Allowed(agentLimitKey("198.51.100.10")) {
		t.Fatal("version refusal counted as a failed authentication")
	}
	// A pending host (token not used yet) shows the refusal too, and the
	// token stays usable.
	id2, token2 := e.addHost(t, "nas2")
	_, err = e.dial(t, b2Agent{token: token2, hello: tunnel.Hello{Version: "0.3.0"}})
	b2Refused(t, err, tunnel.CloseIncompatible)
	e.waitStatus(t, id2, hosts.Refused)
	b2SetVersion(t, "0.3.0")
	e.mustDial(t, b2Agent{token: token2, hello: tunnel.Hello{Version: "0.3.0"}})
	e.waitStatus(t, id2, hosts.Online)
}

func TestVersionWarning(t *testing.T) {
	e := b2NewEnv(t, nil)
	b2SetVersion(t, "0.3.0")
	id, token := e.addHost(t, "nas")
	c := e.mustDial(t, b2Agent{token: token, hello: tunnel.Hello{Version: "0.3.1"}})
	if !strings.Contains(c.welcome.Warning, "newer") {
		t.Fatalf("welcome warning %q", c.welcome.Warning)
	}
	h := e.waitStatus(t, id, hosts.Online)
	if h.Agent.Version != "0.3.1" || !strings.Contains(h.Agent.Warning, "newer") {
		t.Fatalf("agent %+v", h.Agent)
	}
}

func TestReplacedSession(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	c1 := e.mustDial(t, b2Agent{key: key, token: token})
	e.waitStatus(t, id, hosts.Online)
	e.mustDial(t, b2Agent{key: key})
	b2Closed(t, c1, tunnel.CloseReplaced)
	time.Sleep(100 * time.Millisecond)
	e.waitStatus(t, id, hosts.Online)
}

func TestRepairRevokesKey(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	c := e.mustDial(t, b2Agent{key: key, token: token})
	e.waitStatus(t, id, hosts.Online)
	rec := e.admin.do(e.h, "POST", "/api/hosts/"+id+"/token", "")
	if rec.Code != 200 {
		t.Fatalf("re-pair: %d %s", rec.Code, rec.Body)
	}
	var tok struct {
		JoinToken string `json:"joinToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &tok)
	b2Closed(t, c, tunnel.CloseRepaired)
	_, err := e.dial(t, b2Agent{key: key})
	b2Refused(t, err, tunnel.CloseAuthFailed)
	e.waitStatus(t, id, hosts.Pending)
	// The old token is void too; the new one pairs a new key.
	_, err = e.dial(t, b2Agent{token: token, ip: "198.51.100.30"})
	b2Refused(t, err, tunnel.CloseAuthFailed)
	c2 := e.mustDial(t, b2Agent{token: tok.JoinToken, ip: "198.51.100.40"})
	if c2.welcome.HostID != id {
		t.Fatalf("welcome %+v", c2.welcome)
	}
	if h := e.waitStatus(t, id, hosts.Online); h.Agent.FirstAddr != "198.51.100.40" {
		t.Fatalf("first address after re-pair %q", h.Agent.FirstAddr)
	}
}

func TestRemoveHostClosesSession(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	c := e.mustDial(t, b2Agent{key: key, token: token})
	e.waitStatus(t, id, hosts.Online)
	if rec := e.admin.do(e.h, "DELETE", "/api/hosts/"+id, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	b2Closed(t, c, tunnel.CloseRemoved)
	_, err := e.dial(t, b2Agent{key: key})
	b2Refused(t, err, tunnel.CloseAuthFailed)
	if rec := e.admin.do(e.h, "GET", "/api/hosts", ""); strings.Contains(rec.Body.String(), id) {
		t.Fatalf("removed host still listed: %s", rec.Body)
	}
}

func TestAgentFailuresRateLimited(t *testing.T) {
	e := b2NewEnv(t, nil)
	e.addHost(t, "nas")
	bad := "bsj_" + strings.Repeat("A", 43)
	for i := 0; i < 5; i++ {
		_, err := e.dial(t, b2Agent{token: bad, ip: "203.0.113.7"})
		b2Refused(t, err, tunnel.CloseAuthFailed)
	}
	// The next token from that address is refused before it is looked at,
	// even a valid one.
	_, good := e.addHost(t, "nas2")
	_, err := e.dial(t, b2Agent{token: good, ip: "203.0.113.7"})
	if re := b2Refused(t, err, tunnel.CloseAuthFailed); !strings.Contains(re.Message, "too many") {
		t.Fatalf("after 5 failures: %q", re.Message)
	}
	// Another address is not affected, and the valid token still works there.
	e.mustDial(t, b2Agent{token: good, ip: "203.0.113.8"})
}

// A paired agent (pinned key, signature checked) is never limited, even
// from an address that guessed tokens.
func TestPinnedKeyNotRateLimited(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	ip := "203.0.113.9"
	c := e.mustDial(t, b2Agent{key: key, token: token, ip: ip})
	e.waitStatus(t, id, hosts.Online)
	c.sess.Close()
	e.waitStatus(t, id, hosts.Offline)
	// Each guess must be refused as a bad token (or, after 5, as too many):
	// any other failure is not counted and would hide here as "not counted".
	for i := 0; i < 6; i++ {
		_, err := e.dial(t, b2Agent{token: "bsj_" + strings.Repeat("Z", 43), ip: ip})
		b2Refused(t, err, tunnel.CloseAuthFailed)
	}
	if e.limiter.Allowed(agentLimitKey(ip)) {
		t.Fatal("rejected tokens not counted")
	}
	if _, err := e.dial(t, b2Agent{key: key, ip: ip}); err != nil {
		t.Fatalf("paired agent limited: %v", err)
	}
}

func TestSilentSocketsDoNotBlockOtherAgents(t *testing.T) {
	old := agentHandshakeTimeout
	agentHandshakeTimeout = 500 * time.Millisecond
	t.Cleanup(func() { agentHandshakeTimeout = old })
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")

	// 40 sockets from one address that never send a hello.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var opened, limited int
	var conns []*websocket.Conn
	for i := 0; i < 40; i++ {
		ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.srv.URL, "http")+tunnel.Path, &websocket.DialOptions{
			Subprotocols: []string{tunnel.Subprotocol},
			HTTPHeader:   http.Header{"X-Forwarded-For": []string{"203.0.113.66"}},
		})
		if err == nil {
			opened++
			conns = append(conns, ws)
		} else if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
			limited++
		}
	}
	defer func() {
		for _, c := range conns {
			c.CloseNow()
		}
	}()
	if opened > maxAgentPendingPerIP || limited < 40-maxAgentPendingPerIP {
		t.Fatalf("%d silent sockets accepted, %d limited", opened, limited)
	}
	// An agent elsewhere still connects.
	e.mustDial(t, b2Agent{token: token, ip: "198.51.100.99"})
	e.waitStatus(t, id, hosts.Online)

	// Once they time out, the slots are free again and nothing was counted
	// against the address (a NAT shared with an agent must not lock it out).
	for _, c := range conns {
		c.CloseNow()
	}
	conns = nil
	time.Sleep(2 * agentHandshakeTimeout)
	if !e.limiter.Allowed(agentLimitKey("203.0.113.66")) {
		t.Fatal("silent sockets counted as failed authentications")
	}
	id2, token2 := e.addHost(t, "nas2")
	e.mustDial(t, b2Agent{token: token2, ip: "203.0.113.66"})
	e.waitStatus(t, id2, hosts.Online)
}

// Regression (review M1): requests that never get to a hello (plain GETs,
// a browser's cross-site socket, a wrong subprotocol) do not lock out an
// agent at the same address.
func TestPreHelloFailuresDoNotLockOutAgent(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	ip := "198.51.100.10"
	c := e.mustDial(t, b2Agent{key: key, token: token, ip: ip})
	e.waitStatus(t, id, hosts.Online)
	c.sess.Close()
	e.waitStatus(t, id, hosts.Offline)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for i := 0; i < 8; i++ {
		req, _ := http.NewRequest("GET", e.srv.URL+tunnel.Path, nil)
		req.Header.Set("X-Forwarded-For", ip)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		// Cross-site browser socket and a wrong subprotocol.
		hdr := http.Header{"X-Forwarded-For": []string{ip}, "Origin": []string{"https://evil.example"}}
		if ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.srv.URL, "http")+tunnel.Path, &websocket.DialOptions{HTTPHeader: hdr}); err == nil {
			ws.CloseNow()
		}
	}
	if !e.limiter.Allowed(agentLimitKey(ip)) {
		t.Fatal("pre-hello failures counted")
	}
	if _, err := e.dial(t, b2Agent{key: key, ip: ip}); err != nil {
		t.Fatalf("paired agent locked out: %v", err)
	}
	e.waitStatus(t, id, hosts.Online)
}

// Regression (review L1): failed sign-ins of a user named like the agent
// key do not share the agent's limiter key.
func TestLoginFailuresDoNotShareAgentKey(t *testing.T) {
	e := b2NewEnv(t, nil)
	ip := "192.0.2.1" // do() uses this RemoteAddr
	for _, name := range []string{"agent", "#agent", "#AGENT", "Agent"} {
		for i := 0; i < 5; i++ {
			do(e.h, "POST", "/api/auth/login", `{"username":"`+name+`","password":"wrong-password-123"}`,
				map[string]string{"X-Requested-With": "boxship"})
		}
	}
	if !e.limiter.Allowed(agentLimitKey(ip)) {
		t.Fatal("sign-in failures reached the agent limiter key")
	}
	_, token := e.addHost(t, "nas")
	if _, err := e.dial(t, b2Agent{token: token, ip: ip}); err != nil {
		t.Fatalf("agent after failed sign-ins: %v", err)
	}
}

// Regression (review L2): a handshake that authenticated with a key that
// was revoked before it reached Attach does not kick the newly paired
// agent off, and is itself refused.
func TestStaleAttachDoesNotKickNewAgent(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	_, oldKey, _ := ed25519.GenerateKey(rand.Reader)
	c1 := e.mustDial(t, b2Agent{key: oldKey, token: token})
	e.waitStatus(t, id, hosts.Online)
	// An in-flight handshake that authenticated with oldKey.
	stale := tunnel.NewPair(t, tunnel.PairOptions{Key: oldKey, Auth: func(context.Context, tunnel.Hello, string) (tunnel.Welcome, error) {
		return tunnel.Welcome{HostID: id}, nil
	}})
	rec := e.admin.do(e.h, "POST", "/api/hosts/"+id+"/token", "")
	var tok struct {
		JoinToken string `json:"joinToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &tok)
	b2Closed(t, c1, tunnel.CloseRepaired)
	c2 := e.mustDial(t, b2Agent{token: tok.JoinToken, ip: "198.51.100.40"})
	e.waitStatus(t, id, hosts.Online)

	e.hub.Attach(id, stale.Server, hosts.AgentInfo{})
	select {
	case err := <-stale.AgentDone:
		var ce *tunnel.CloseError
		if !errors.As(err, &ce) || ce.Code != tunnel.CloseRepaired {
			t.Fatalf("stale session ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stale session not closed")
	}
	select {
	case err := <-c2.done:
		t.Fatalf("new agent kicked off: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	e.waitStatus(t, id, hosts.Online)
}

func TestServerShutdownClosesTunnels(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, token := e.addHost(t, "nas")
	c := e.mustDial(t, b2Agent{token: token})
	e.waitStatus(t, id, hosts.Online)
	e.hub.CloseAll()
	b2Closed(t, c, tunnel.CloseGoingAway)
	e.waitStatus(t, id, hosts.Offline)
}

func TestAgentConnectWithoutHub(t *testing.T) {
	h := newTestHandler(t, nil)
	rec := do(h, "GET", "/api/agent/connect", "", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no hub: %d %s", rec.Code, rec.Body)
	}
}

// The agent can never call the server's API through the tunnel: the
// server rejects streams agents open (tested in the tunnel package), and
// an agent's HTTP request without a session is refused like any other.
func TestAgentHasNoAPIAccess(t *testing.T) {
	e := b2NewEnv(t, nil)
	rec := do(e.h, "GET", "/api/hosts", "", map[string]string{"User-Agent": "boxship-agent/dev"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("agent without session: %d", rec.Code)
	}
}

// Join-token guesses from one IPv6 /64 share one limiter key; the hosts
// list still shows the agent's full address.
func TestAgentFailuresRateLimitedPerIPv6Slash64(t *testing.T) {
	e := b2NewEnv(t, nil)
	e.addHost(t, "nas")
	bad := "bsj_" + strings.Repeat("A", 43)
	for i := 1; i <= 5; i++ {
		_, err := e.dial(t, b2Agent{token: bad, ip: fmt.Sprintf("2001:db8:7:7::%d", i)})
		b2Refused(t, err, tunnel.CloseAuthFailed)
	}
	id, good := e.addHost(t, "nas2")
	_, err := e.dial(t, b2Agent{token: good, ip: "2001:db8:7:7:ffff::1"})
	if re := b2Refused(t, err, tunnel.CloseAuthFailed); !strings.Contains(re.Message, "too many") {
		t.Fatalf("same /64 after 5 failures: %q", re.Message)
	}
	e.mustDial(t, b2Agent{token: good, ip: "2001:db8:7:8::1"})
	e.waitStatus(t, id, hosts.Online)
	row, err := e.st.HostByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(row.LastAddr, "2001:db8:7:8::1") {
		t.Fatalf("last address %q, want the full address", row.LastAddr)
	}
}
