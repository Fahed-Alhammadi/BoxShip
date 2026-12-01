package tunnel

// Test helpers shared with other packages' tests (hosts, docker, server,
// agent, e2e). Nothing in the server or agent uses them; they do not import
// "testing" so the binary stays free of it.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"net/http"
	"time"
)

// TB is the part of testing.TB the helpers need.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
	Cleanup(func())
}

// PairOptions configure NewPair. Zero values: accept every agent as host
// "testhost", no handlers (every stream is closed), default tuning.
type PairOptions struct {
	Auth      Authenticator
	Handlers  map[Kind]func(net.Conn)
	Tuning    Tuning
	Hello     Hello  // Hostname, SelfContainerID, Version (default: this build)
	JoinToken string // sent in the hello
	Key       ed25519.PrivateKey
	Version   string // server version in the challenge ("dev" if empty)
}

// Pair is a connected server/agent tunnel in one process.
type Pair struct {
	Server  *ServerSession
	Agent   *AgentSession
	Welcome Welcome
	// AgentDone receives Serve's result once the agent side has ended.
	AgentDone <-chan error
	URL       string // the httptest server's base URL
}

// NewPair starts an httptest server whose handler accepts one agent, dials
// it with a new (or the given) key, starts Serve with o.Handlers and
// returns both sides. Everything is closed at test cleanup.
func NewPair(t TB, o PairOptions) *Pair {
	t.Helper()
	auth := o.Auth
	if auth == nil {
		auth = func(context.Context, Hello, string) (Welcome, error) {
			return Welcome{HostID: "testhost", HostName: "test", LogLevel: "info"}, nil
		}
	}
	ver := o.Version
	if ver == "" {
		ver = "dev"
	}
	sessc := make(chan *ServerSession, 1)
	errc := make(chan error, 1)
	baseURL, stopHTTP := serveLocal(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := AcceptAgent(w, r, auth, ServerOptions{Version: ver, Tuning: o.Tuning, Gate: NewHandshakeGate(32)})
		if err != nil {
			errc <- err
			return
		}
		sessc <- s
	}))
	t.Cleanup(stopHTTP)
	key := o.Key
	if key == nil {
		_, key, _ = ed25519.GenerateKey(rand.Reader)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	as, wel, err := DialAgent(ctx, AgentConfig{URL: baseURL, Key: key, JoinToken: o.JoinToken, Hello: o.Hello, Tuning: o.Tuning})
	if err != nil {
		t.Fatalf("dial agent: %v", err)
	}
	var ss *ServerSession
	select {
	case ss = <-sessc:
	case err := <-errc:
		t.Fatalf("accept agent: %v", err)
	case <-ctx.Done():
		t.Fatalf("accept agent: timeout")
	}
	sctx, scancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		done <- as.Serve(sctx, o.Handlers)
		close(finished)
	}()
	t.Cleanup(func() {
		scancel()
		_ = ss.Close(CloseGoingAway, "test done")
		<-finished
	})
	return &Pair{Server: ss, Agent: as, Welcome: wel, AgentDone: done, URL: baseURL}
}

// serveLocal serves h on a loopback port and returns its base URL and a
// stop function (no httptest, so the package stays out of the binary).
func serveLocal(t TB, h http.Handler) (string, func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	return "http://" + l.Addr().String(), func() { srv.Close() }
}

// DialPipe returns a stream handler that dials network/addr (for example a
// fake engine's unix socket) for each stream and pipes the two, like the
// agent's docker handler. A failed dial closes the stream.
func DialPipe(network, addr string) func(net.Conn) {
	return func(c net.Conn) {
		d := net.Dialer{Timeout: 5 * time.Second}
		e, err := d.Dial(network, addr)
		if err != nil {
			c.Close()
			return
		}
		_ = Pipe(c, e)
	}
}
