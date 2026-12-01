package tunnel

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/fahed-alhammadi/boxship/internal/version"
)

// AgentConfig configures DialAgent.
type AgentConfig struct {
	// URL is the server's base address (https://host[:port]); Path is added.
	URL string
	// Key is the agent's identity key.
	Key ed25519.PrivateKey
	// JoinToken is sent to enrol (first connect or re-pair); "" for key auth.
	JoinToken string
	// Hello carries Hostname and SelfContainerID. Version "" means this
	// build's version; Protocol 0 means Protocol. The other fields are set
	// by DialAgent.
	Hello Hello
	// HTTPClient dials the WebSocket (TLS settings); nil means the default.
	HTTPClient *http.Client
	Tuning     Tuning
	Logger     *slog.Logger
}

// AgentSession is the agent's side of a connected tunnel.
type AgentSession struct {
	ws     *websocket.Conn
	rc     *recordConn
	mux    *yamux.Session
	cancel context.CancelFunc
	logger *slog.Logger
}

// DialAgent connects to the server and runs the handshake. A refusal is
// returned as *RefusedError (code and the server's message).
func DialAgent(ctx context.Context, c AgentConfig) (*AgentSession, Welcome, error) {
	logger := loggerOr(c.Logger)
	base, err := url.Parse(c.URL)
	if err != nil || base.Host == "" {
		return nil, Welcome{}, fmt.Errorf("invalid server URL %q", c.URL)
	}
	if len(c.Key) != ed25519.PrivateKeySize {
		return nil, Welcome{}, errors.New("invalid agent key")
	}
	u := *base
	u.Path = strings.TrimSuffix(u.Path, "/") + Path

	hctx, hcancel := context.WithTimeout(ctx, c.Tuning.handshake())
	defer hcancel()
	ws, resp, err := websocket.Dial(hctx, u.String(), &websocket.DialOptions{
		HTTPClient:   c.HTTPClient,
		HTTPHeader:   http.Header{"User-Agent": []string{"boxship-agent/" + version.Version}},
		Subprotocols: []string{Subprotocol},
	})
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			return nil, Welcome{}, fmt.Errorf("connect to %s: server answered %s", u.Redacted(), resp.Status)
		}
		return nil, Welcome{}, fmt.Errorf("connect to %s: %w", u.Redacted(), err)
	}
	ws.SetReadLimit(handshakeLimit)
	fail := func(err error) (*AgentSession, Welcome, error) {
		ws.CloseNow()
		return nil, Welcome{}, err
	}

	var ch Challenge
	if err := readJSON(hctx, ws, &ch); err != nil {
		return fail(refusedFromClose(err, "read challenge"))
	}
	if ch.Type != TypeChallenge || len(ch.Nonce) != 32 {
		return fail(errors.New("unexpected first message from the server"))
	}
	if ch.Protocol != Protocol {
		return fail(&RefusedError{Code: CloseIncompatible, Message: fmt.Sprintf(
			"server %s speaks tunnel protocol %d, this agent %s speaks %d: update the agent and the server to the same version",
			ch.Version, ch.Protocol, version.Version, Protocol)})
	}
	h := c.Hello
	h.Type = TypeHello
	if h.Protocol == 0 {
		h.Protocol = Protocol
	}
	if h.Version == "" {
		h.Version = version.Version
	}
	pub := c.Key.Public().(ed25519.PublicKey)
	h.PublicKey = pub
	h.DialedHost = base.Host
	h.JoinToken = c.JoinToken
	h.Signature = ed25519.Sign(c.Key, SignedPayload(ch.Nonce, pub, h.DialedHost))
	if err := writeJSON(hctx, ws, h); err != nil {
		return fail(fmt.Errorf("send hello: %w", err))
	}

	var reply struct {
		Welcome
		Code    CloseCode `json:"code"`
		Message string    `json:"message"`
	}
	if err := readJSON(hctx, ws, &reply); err != nil {
		return fail(refusedFromClose(err, "read welcome"))
	}
	switch reply.Type {
	case TypeWelcome:
	case TypeRefused:
		return fail(&RefusedError{Code: reply.Code, Message: reply.Message})
	default:
		return fail(errors.New("unexpected reply from the server"))
	}

	sctx, scancel := context.WithCancel(context.Background())
	rc := &recordConn{Conn: websocket.NetConn(sctx, ws, websocket.MessageBinary)}
	ws.SetReadLimit(sessionReadLimit)
	mux, err := yamux.Server(rc, yamuxConfig(c.Tuning, logger))
	if err != nil {
		scancel()
		return fail(err)
	}
	go func() {
		<-mux.CloseChan()
		scancel()
	}()
	return &AgentSession{ws: ws, rc: rc, mux: mux, cancel: scancel, logger: logger}, reply.Welcome, nil
}

// refusedFromClose turns a socket closed with one of our codes into a
// *RefusedError.
func refusedFromClose(err error, what string) error {
	if code := websocket.CloseStatus(err); code >= 4000 {
		var ce websocket.CloseError
		reason := ""
		if errors.As(err, &ce) {
			reason = ce.Reason
		}
		return &RefusedError{Code: CloseCode(code), Message: reason}
	}
	return fmt.Errorf("%s: %w", what, err)
}

// Serve accepts the server's streams and runs the handler of each stream's
// kind (unknown kinds are closed) until the session ends. A handler owns
// its conn and must close it. At most 256 streams are handled at once;
// more are closed. Serve returns ctx.Err() when ctx ends (the session is
// closed then) or a *CloseError carrying the server's close code.
func (a *AgentSession) Serve(ctx context.Context, handlers map[Kind]func(net.Conn)) error {
	stop := context.AfterFunc(ctx, func() { a.Close() })
	defer stop()
	slots := make(chan struct{}, maxStreams)
	// Handlers are not waited for: once the session ends their streams
	// fail, and a handler must return when its conn does.
	for {
		st, err := a.mux.AcceptStream()
		if err != nil {
			a.Close()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return a.closeError()
		}
		select {
		case slots <- struct{}{}:
		default:
			a.logger.Warn("too many tunnel streams at once; closing one", "limit", maxStreams)
			st.Close()
			continue
		}
		go func() {
			c := &halfCloseStream{Stream: st, release: func() { <-slots }}
			k, err := readKind(c)
			h := handlers[k]
			if err != nil || h == nil {
				c.Close()
				return
			}
			h(c)
		}()
	}
}

// closeError describes why the session ended.
func (a *AgentSession) closeError() error {
	err := a.rc.readErr()
	ce := &CloseError{Err: err}
	var wce websocket.CloseError
	if errors.As(err, &wce) {
		ce.Code, ce.Reason = CloseCode(wce.Code), wce.Reason
	}
	if ce.Err == nil {
		ce.Err = errors.New("session ended")
	}
	return ce
}

// Close ends the session.
func (a *AgentSession) Close() error {
	err := a.mux.Close()
	a.cancel()
	return err
}

// Done is closed when the session has ended.
func (a *AgentSession) Done() <-chan struct{} { return a.mux.CloseChan() }
