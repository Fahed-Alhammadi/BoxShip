package tunnel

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
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
)

// ErrTooManyStreams is returned by Open when a session has maxStreams open.
var ErrTooManyStreams = errors.New("too many open streams to this agent")

// ErrSessionClosed is returned by Open on a session that has ended.
var ErrSessionClosed = errors.New("agent disconnected")

// Authenticator decides whether a verified hello may connect: the version
// rule (CheckCompat) and the join-token or pinned-key lookup. The tunnel
// has already checked the hello's fields, the dialled host name and the
// signature. Returning a *RefusedError chooses the code and message the
// agent sees; any other error refuses with 4004 "authentication failed".
// remoteAddr is ServerOptions.RemoteAddr(r).
type Authenticator func(ctx context.Context, h Hello, remoteAddr string) (Welcome, error)

// HandshakeGate caps concurrent handshakes (pending, unauthenticated
// sockets). The zero value is not usable; use NewHandshakeGate.
type HandshakeGate struct{ ch chan struct{} }

// NewHandshakeGate allows n concurrent handshakes.
func NewHandshakeGate(n int) *HandshakeGate { return &HandshakeGate{ch: make(chan struct{}, n)} }

// ErrHandshakeLimit is returned by AcceptAgent when its HandshakeGate is
// full: the request was answered with 503 and Retry-After, and no
// handshake took place (not a failed authentication).
var ErrHandshakeLimit = errors.New("handshake limit reached")

// defaultGate is shared by every AcceptAgent call without its own gate.
var defaultGate = NewHandshakeGate(32)

// ServerOptions configure AcceptAgent.
type ServerOptions struct {
	// Version is the server's version, sent in the challenge.
	Version string
	// ExpectedHost returns the host name agents must have dialled: r.Host,
	// or X-Forwarded-Host when the request came through a trusted proxy.
	// nil means r.Host.
	ExpectedHost func(r *http.Request) string
	// RemoteAddr returns the address recorded for the agent (the client IP
	// behind trusted proxies). nil means r.RemoteAddr.
	RemoteAddr func(r *http.Request) string
	// Gate caps concurrent handshakes; nil means a shared gate of 32.
	Gate   *HandshakeGate
	Tuning Tuning
	Logger *slog.Logger
}

// ServerSession is one connected agent, as the server sees it.
type ServerSession struct {
	ws     *websocket.Conn
	rc     *recordConn
	mux    *yamux.Session
	cancel context.CancelFunc
	hello  Hello
	remote string
	logger *slog.Logger

	slots     chan struct{}
	closeOnce sync.Once
	agentHTTP *http.Client
}

// AcceptAgent runs the server side of the handshake on r. On success the
// agent is connected and the returned session is ready to open streams.
// On failure the response or close frame has been sent already; a refusal
// is returned as *RefusedError (count it as a failed authentication).
func AcceptAgent(w http.ResponseWriter, r *http.Request, auth Authenticator, o ServerOptions) (*ServerSession, error) {
	logger := loggerOr(o.Logger)
	gate := o.Gate
	if gate == nil {
		gate = defaultGate
	}
	select {
	case gate.ch <- struct{}{}:
	default:
		w.Header().Set("Retry-After", "5")
		http.Error(w, "too many agent connections in progress, try again shortly", http.StatusServiceUnavailable)
		return nil, ErrHandshakeLimit
	}
	released := false
	release := func() {
		if !released {
			released = true
			<-gate.ch
		}
	}
	defer release()

	// Default options: a browser page from another site (an Origin that is
	// not this host) is refused; agents send no Origin.
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{Subprotocol}})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(handshakeLimit)
	remote := r.RemoteAddr
	if o.RemoteAddr != nil {
		remote = o.RemoteAddr(r)
	}
	expected := r.Host
	if o.ExpectedHost != nil {
		expected = o.ExpectedHost(r)
	}

	hctx, hcancel := context.WithTimeout(context.Background(), o.Tuning.handshake())
	defer hcancel()
	refuse := func(code CloseCode, msg string) error {
		_ = writeJSON(hctx, ws, Refused{Type: TypeRefused, Code: code, Message: msg})
		ws.Close(websocket.StatusCode(code), closeReason(msg))
		return &RefusedError{Code: code, Message: msg}
	}
	if ws.Subprotocol() != Subprotocol {
		return nil, refuse(CloseIncompatible, "unsupported tunnel protocol: update the agent")
	}

	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		ws.Close(websocket.StatusInternalError, "")
		return nil, err
	}
	if err := writeJSON(hctx, ws, Challenge{Type: TypeChallenge, Nonce: nonce, Protocol: Protocol, Version: o.Version}); err != nil {
		ws.CloseNow()
		return nil, err
	}
	var h Hello
	if err := readJSON(hctx, ws, &h); err != nil {
		ws.CloseNow()
		return nil, fmt.Errorf("read hello: %w", err)
	}
	if h.Protocol != Protocol {
		return nil, refuse(CloseIncompatible, fmt.Sprintf(
			"agent %s speaks tunnel protocol %d, server %s speaks %d: update the agent and the server to the same version",
			h.Version, h.Protocol, o.Version, Protocol))
	}
	if err := h.Validate(); err != nil {
		return nil, refuse(CloseAuthFailed, err.Error())
	}
	if !strings.EqualFold(h.DialedHost, expected) {
		return nil, refuse(CloseAuthFailed, fmt.Sprintf(
			"the agent dialled %q but the server sees %q: set BOXSHIP_SERVER_URL to the server's address (behind a reverse proxy, forward the Host header)",
			h.DialedHost, expected))
	}
	if !ed25519.Verify(ed25519.PublicKey(h.PublicKey), SignedPayload(nonce, h.PublicKey, h.DialedHost), h.Signature) {
		return nil, refuse(CloseAuthFailed, "authentication failed")
	}
	welcome, err := auth(hctx, h, remote)
	if err != nil {
		var re *RefusedError
		if errors.As(err, &re) {
			return nil, refuse(re.Code, re.Message)
		}
		logger.Warn("agent authentication error", "remote", remote, "err", err)
		return nil, refuse(CloseAuthFailed, "authentication failed")
	}
	welcome.Type = TypeWelcome
	if err := writeJSON(hctx, ws, welcome); err != nil {
		ws.CloseNow()
		return nil, err
	}
	release()

	// The session outlives the HTTP handler: its context is not r's.
	sctx, scancel := context.WithCancel(context.Background())
	rc := &recordConn{Conn: websocket.NetConn(sctx, ws, websocket.MessageBinary)}
	ws.SetReadLimit(sessionReadLimit) // NetConn lifts the limit; put a bound back
	mux, err := yamux.Client(rc, yamuxConfig(o.Tuning, logger))
	if err != nil {
		scancel()
		ws.CloseNow()
		return nil, err
	}
	s := &ServerSession{
		ws: ws, rc: rc, mux: mux, cancel: scancel, hello: h, remote: remote, logger: logger,
		slots: make(chan struct{}, maxStreams),
	}
	s.agentHTTP = &http.Client{Transport: &http.Transport{
		DialContext:         func(ctx context.Context, _, _ string) (net.Conn, error) { return s.Open(ctx, KindAgent) },
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
		DisableCompression:  true,
	}}
	go s.rejectInbound()
	go func() {
		<-mux.CloseChan()
		scancel()
		s.agentHTTP.CloseIdleConnections()
	}()
	return s, nil
}

// rejectInbound closes every stream the agent opens: agents never get to
// call the server. Past maxInboundOnSrv such streams the session is dropped.
func (s *ServerSession) rejectInbound() {
	n := 0
	for {
		st, err := s.mux.AcceptStream()
		if err != nil {
			return
		}
		st.Close()
		n++
		if n > maxInboundOnSrv {
			s.logger.Warn("agent opened streams to the server; disconnecting it", "remote", s.remote)
			_ = s.Close(CloseAuthFailed, "agents must not open streams")
			return
		}
	}
}

// Open opens a stream of kind k to the agent. The returned conn's
// CloseWrite is a half-close.
func (s *ServerSession) Open(ctx context.Context, k Kind) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.mux.IsClosed() {
		return nil, ErrSessionClosed
	}
	select {
	case s.slots <- struct{}{}:
	default:
		return nil, ErrTooManyStreams
	}
	release := func() { <-s.slots }
	st, err := s.mux.OpenStream()
	if err != nil {
		release()
		if s.mux.IsClosed() {
			return nil, ErrSessionClosed
		}
		return nil, err
	}
	c := &halfCloseStream{Stream: st, release: release}
	if err := writeKind(c, k); err != nil {
		c.Close()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// DockerDialer returns a dialer for docker.NewDialerClient: every
// connection is a new KindDocker stream to this agent.
func (s *ServerSession) DockerDialer() func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) { return s.Open(ctx, KindDocker) }
}

// AgentHTTP is an HTTP client for the agent API; use any host in the URL,
// for example "http://agent/agent/v1/info".
func (s *ServerSession) AgentHTTP() *http.Client { return s.agentHTTP }

// Ping measures the round trip to the agent.
func (s *ServerSession) Ping() (time.Duration, error) { return s.mux.Ping() }

// Close ends the session, sending code and reason to the agent first.
func (s *ServerSession) Close(code CloseCode, reason string) error {
	var err error
	s.closeOnce.Do(func() {
		// The close frame must go out before yamux closes the net.Conn,
		// which would close the socket with 1000 instead.
		// The result travels over a buffered channel: on timeout the
		// goroutine may finish after Close returned, and must not write a
		// variable Close already read (data race seen under -race).
		res := make(chan error, 1)
		go func() {
			res <- s.ws.Close(websocket.StatusCode(code), closeReason(reason))
		}()
		select {
		case err = <-res:
		case <-time.After(5 * time.Second):
		}
		_ = s.mux.Close()
		s.cancel()
	})
	return err
}

// Done is closed when the session has ended for any reason.
func (s *ServerSession) Done() <-chan struct{} { return s.mux.CloseChan() }

// Hello is what the agent sent (verified).
func (s *ServerSession) Hello() Hello { return s.hello }

// RemoteAddr is the agent's address as recorded at connect.
func (s *ServerSession) RemoteAddr() string { return s.remote }

// NumStreams is the number of streams open on the session.
func (s *ServerSession) NumStreams() int { return s.mux.NumStreams() }

// closeReason fits a message into a close frame (123 bytes).
func closeReason(s string) string {
	if len(s) <= 123 {
		return s
	}
	return strings.ToValidUTF8(s[:120], "") + "..."
}

func writeJSON(ctx context.Context, ws *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return ws.Write(ctx, websocket.MessageText, b)
}

func readJSON(ctx context.Context, ws *websocket.Conn, v any) error {
	typ, b, err := ws.Read(ctx)
	if err != nil {
		return err
	}
	if typ != websocket.MessageText {
		return errors.New("expected a text message")
	}
	return json.Unmarshal(b, v)
}
