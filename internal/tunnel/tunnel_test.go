package tunnel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// checkGoroutines fails the test if goroutines started during it are still
// running after cleanup (a dependency-free leak check with a settle loop).
func checkGoroutines(t *testing.T) {
	t.Helper()
	before := runtime.NumGoroutine()
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for {
			n := runtime.NumGoroutine()
			if n <= before {
				return
			}
			if time.Now().After(deadline) {
				buf := make([]byte, 1<<20)
				buf = buf[:runtime.Stack(buf, true)]
				t.Errorf("goroutines: %d before, %d after\n%s", before, n, buf)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

// acceptServer is an httptest server running AcceptAgent; results arrive
// on the channels.
type acceptServer struct {
	*httptest.Server
	sessions chan *ServerSession
	errs     chan error
}

func newAcceptServer(t *testing.T, auth Authenticator, o ServerOptions) *acceptServer {
	t.Helper()
	if auth == nil {
		auth = func(context.Context, Hello, string) (Welcome, error) {
			return Welcome{HostID: "h1", HostName: "nas", LogLevel: "debug"}, nil
		}
	}
	if o.Gate == nil {
		o.Gate = NewHandshakeGate(32)
	}
	a := &acceptServer{sessions: make(chan *ServerSession, 64), errs: make(chan error, 64)}
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := AcceptAgent(w, r, auth, o)
		if err != nil {
			a.errs <- err
			return
		}
		a.sessions <- s
	}))
	t.Cleanup(func() {
		a.Server.Close()
		for {
			select {
			case s := <-a.sessions:
				s.Close(CloseGoingAway, "")
			default:
				return
			}
		}
	})
	return a
}

func newKey(t *testing.T) ed25519.PrivateKey {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestHandshakeOK(t *testing.T) {
	checkGoroutines(t)
	var got Hello
	var gotAddr string
	srv := newAcceptServer(t, func(_ context.Context, h Hello, addr string) (Welcome, error) {
		got, gotAddr = h, addr
		return Welcome{HostID: "h1", HostName: "nas", LogLevel: "debug", Warning: "w"}, nil
	}, ServerOptions{Version: "0.3.0"})
	key := newKey(t)
	self := strings.Repeat("c", 64)
	as, wel, err := DialAgent(ctxT(t), AgentConfig{URL: srv.URL, Key: key, JoinToken: "bsj_" + strings.Repeat("x", 43),
		Hello: Hello{Hostname: "nas-1", SelfContainerID: self, Version: "0.3.0"}})
	if err != nil {
		t.Fatal(err)
	}
	defer as.Close()
	if wel.HostID != "h1" || wel.HostName != "nas" || wel.LogLevel != "debug" || wel.Warning != "w" || wel.Type != TypeWelcome {
		t.Fatalf("welcome %+v", wel)
	}
	ss := <-srv.sessions
	defer ss.Close(CloseGoingAway, "")
	if !bytes.Equal(got.PublicKey, key.Public().(ed25519.PublicKey)) || got.Hostname != "nas-1" ||
		got.SelfContainerID != self || got.JoinToken == "" || got.Version != "0.3.0" {
		t.Fatalf("hello %+v", got)
	}
	if !strings.HasPrefix(gotAddr, "127.0.0.1:") || ss.RemoteAddr() != gotAddr || ss.Hello().Hostname != "nas-1" {
		t.Fatalf("remote %q / %q", gotAddr, ss.RemoteAddr())
	}
	if _, err := ss.Ping(); err != nil {
		t.Fatal(err)
	}
}

func TestRefusedCarriesCodeAndMessage(t *testing.T) {
	checkGoroutines(t)
	srv := newAcceptServer(t, func(context.Context, Hello, string) (Welcome, error) {
		return Welcome{}, &RefusedError{Code: CloseIncompatible, Message: "agent 0.3.0 / server 1.0.0: update"}
	}, ServerOptions{Version: "1.0.0"})
	_, _, err := DialAgent(ctxT(t), AgentConfig{URL: srv.URL, Key: newKey(t)})
	var re *RefusedError
	if !errors.As(err, &re) || re.Code != CloseIncompatible || re.Message != "agent 0.3.0 / server 1.0.0: update" {
		t.Fatalf("agent got %v", err)
	}
	if serr := <-srv.errs; !errors.As(serr, &re) || re.Code != CloseIncompatible {
		t.Fatalf("server got %v", serr)
	}
	// Any other error is a generic 4004.
	srv2 := newAcceptServer(t, func(context.Context, Hello, string) (Welcome, error) {
		return Welcome{}, errors.New("database is locked")
	}, ServerOptions{})
	_, _, err = DialAgent(ctxT(t), AgentConfig{URL: srv2.URL, Key: newKey(t)})
	if !errors.As(err, &re) || re.Code != CloseAuthFailed || strings.Contains(re.Message, "database") {
		t.Fatalf("generic refusal %v", err)
	}
}

// rawDial opens the socket and reads the challenge, for tests that send
// their own hello.
func rawDial(t *testing.T, url string, hdr http.Header) (*websocket.Conn, Challenge) {
	t.Helper()
	ws, _, err := websocket.Dial(ctxT(t), url+Path, &websocket.DialOptions{Subprotocols: []string{Subprotocol}, HTTPHeader: hdr})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	var ch Challenge
	if err := readJSON(ctxT(t), ws, &ch); err != nil {
		t.Fatal(err)
	}
	return ws, ch
}

func signedHello(key ed25519.PrivateKey, nonce []byte, host string) Hello {
	pub := key.Public().(ed25519.PublicKey)
	return Hello{Type: TypeHello, Protocol: Protocol, Version: "0.3.0", PublicKey: pub, DialedHost: host,
		Hostname: "nas", Signature: ed25519.Sign(key, SignedPayload(nonce, pub, host))}
}

func readRefused(t *testing.T, ws *websocket.Conn) (Refused, websocket.StatusCode) {
	t.Helper()
	var r Refused
	if err := readJSON(ctxT(t), ws, &r); err != nil {
		t.Fatalf("read refused: %v", err)
	}
	_, _, err := ws.Read(ctxT(t))
	return r, websocket.CloseStatus(err)
}

func TestBadSignatureRefused(t *testing.T) {
	srv := newAcceptServer(t, nil, ServerOptions{})
	ws, ch := rawDial(t, srv.URL, nil)
	host := strings.TrimPrefix(srv.URL, "http://")
	h := signedHello(newKey(t), ch.Nonce, host)
	h.PublicKey = newKey(t).Public().(ed25519.PublicKey) // signature by another key
	if err := writeJSON(ctxT(t), ws, h); err != nil {
		t.Fatal(err)
	}
	r, code := readRefused(t, ws)
	if r.Code != CloseAuthFailed || code != 4004 {
		t.Fatalf("refused %+v close %d", r, code)
	}
}

func TestDialedHostMismatchRefusedInTunnel(t *testing.T) {
	srv := newAcceptServer(t, nil, ServerOptions{})
	ws, ch := rawDial(t, srv.URL, nil)
	// A valid signature, but for the host name a rogue server relayed.
	h := signedHello(newKey(t), ch.Nonce, "evil.example.com")
	if err := writeJSON(ctxT(t), ws, h); err != nil {
		t.Fatal(err)
	}
	r, code := readRefused(t, ws)
	if r.Code != CloseAuthFailed || code != 4004 || !strings.Contains(r.Message, "evil.example.com") {
		t.Fatalf("refused %+v close %d", r, code)
	}
	// ExpectedHost overrides r.Host (X-Forwarded-Host from a trusted proxy).
	srv2 := newAcceptServer(t, nil, ServerOptions{ExpectedHost: func(*http.Request) string { return "boxship.example.com" }})
	ws2, ch2 := rawDial(t, srv2.URL, nil)
	if err := writeJSON(ctxT(t), ws2, signedHello(newKey(t), ch2.Nonce, "BoxShip.Example.com")); err != nil {
		t.Fatal(err)
	}
	var wel Welcome
	if err := readJSON(ctxT(t), ws2, &wel); err != nil || wel.Type != TypeWelcome {
		t.Fatalf("welcome %+v %v", wel, err)
	}
}

func TestProtocolMismatchRefused(t *testing.T) {
	srv := newAcceptServer(t, nil, ServerOptions{Version: "0.3.0"})
	_, _, err := DialAgent(ctxT(t), AgentConfig{URL: srv.URL, Key: newKey(t), Hello: Hello{Protocol: Protocol + 1}})
	var re *RefusedError
	if !errors.As(err, &re) || re.Code != CloseIncompatible || !strings.Contains(re.Message, "protocol") {
		t.Fatalf("got %v", err)
	}
}

func TestHandshakeTimeout(t *testing.T) {
	checkGoroutines(t)
	srv := newAcceptServer(t, nil, ServerOptions{Tuning: Tuning{HandshakeTimeout: 300 * time.Millisecond}})
	ws, _ := rawDial(t, srv.URL, nil)
	start := time.Now()
	_, _, err := ws.Read(ctxT(t))
	if err == nil {
		t.Fatal("socket still open")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("closed after %v", d)
	}
	if serr := <-srv.errs; serr == nil {
		t.Fatal("no server error")
	}
}

func TestPendingHandshakeCap(t *testing.T) {
	srv := newAcceptServer(t, nil, ServerOptions{Gate: NewHandshakeGate(32), Tuning: Tuning{HandshakeTimeout: 5 * time.Second}})
	for i := 0; i < 32; i++ {
		rawDial(t, srv.URL, nil) // never answers the challenge
	}
	_, resp, err := websocket.Dial(ctxT(t), srv.URL+Path, &websocket.DialOptions{Subprotocols: []string{Subprotocol}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("33rd handshake: %v %v", resp, err)
	}
	select {
	case serr := <-srv.errs:
		if !errors.Is(serr, ErrHandshakeLimit) {
			t.Fatalf("server error %v, want ErrHandshakeLimit", serr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no server error for the 33rd handshake")
	}
}

func TestOversizedHelloRejected(t *testing.T) {
	srv := newAcceptServer(t, nil, ServerOptions{})
	ws, _ := rawDial(t, srv.URL, nil)
	big := `{"type":"hello","hostname":"` + strings.Repeat("a", 9<<10) + `"}`
	_ = ws.Write(ctxT(t), websocket.MessageText, []byte(big))
	_, _, err := ws.Read(ctxT(t))
	if code := websocket.CloseStatus(err); code != websocket.StatusMessageTooBig {
		t.Fatalf("close %d (%v)", code, err)
	}
	if serr := <-srv.errs; serr == nil {
		t.Fatal("no server error")
	}
}

func TestCrossOriginBrowserRejected(t *testing.T) {
	srv := newAcceptServer(t, nil, ServerOptions{})
	_, resp, err := websocket.Dial(ctxT(t), srv.URL+Path, &websocket.DialOptions{
		Subprotocols: []string{Subprotocol},
		HTTPHeader:   http.Header{"Origin": []string{"https://evil.example.com"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin: %v %v", resp, err)
	}
}

func TestMissingSubprotocolRefused(t *testing.T) {
	srv := newAcceptServer(t, nil, ServerOptions{})
	ws, _, err := websocket.Dial(ctxT(t), srv.URL+Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	r, code := readRefused(t, ws)
	if r.Code != CloseIncompatible || code != 4003 {
		t.Fatalf("%+v %d", r, code)
	}
}

// ---- streams ----

func echo(c net.Conn) {
	_, _ = io.Copy(c, c)
	c.Close()
}

func TestDockerStreamPipesBytes(t *testing.T) {
	checkGoroutines(t)
	p := NewPair(t, PairOptions{Handlers: map[Kind]func(net.Conn){KindDocker: echo}})
	c, err := p.Server.Open(ctxT(t), KindDocker)
	if err != nil {
		t.Fatal(err)
	}
	const size = 64 << 20
	sent := sha256.New()
	go func() {
		_, _ = io.Copy(io.MultiWriter(c, sent), io.LimitReader(rand.Reader, size))
		c.(interface{ CloseWrite() error }).CloseWrite()
	}()
	got := sha256.New()
	n, err := io.Copy(got, c)
	if err != nil || n != size {
		t.Fatalf("read %d, %v", n, err)
	}
	if !bytes.Equal(sent.Sum(nil), got.Sum(nil)) {
		t.Fatal("SHA-256 differs")
	}
	c.Close()
}

func TestHalfClose(t *testing.T) {
	p := NewPair(t, PairOptions{Handlers: map[Kind]func(net.Conn){KindDocker: func(c net.Conn) {
		defer c.Close()
		b, _ := io.ReadAll(c) // returns at the server's CloseWrite
		_, _ = c.Write([]byte("got " + string(b)))
	}}})
	c, err := p.Server.Open(ctxT(t), KindDocker)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte("ping"))
	if err := c.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(c)
	if err != nil || string(b) != "got ping" {
		t.Fatalf("%q %v", b, err)
	}
}

func TestPipeHalfCloseToUnixSocket(t *testing.T) {
	dir := shortTempDir(t)
	sock := dir + "/e.sock"
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b, _ := io.ReadAll(c) // EOF only after the half-close reached the socket
				_, _ = c.Write(bytes.ToUpper(b))
			}()
		}
	}()
	p := NewPair(t, PairOptions{Handlers: map[Kind]func(net.Conn){KindDocker: DialPipe("unix", sock)}})
	c, err := p.Server.Open(ctxT(t), KindDocker)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte("hello"))
	_ = c.(interface{ CloseWrite() error }).CloseWrite()
	b, err := io.ReadAll(c)
	if err != nil || string(b) != "HELLO" {
		t.Fatalf("%q %v", b, err)
	}
}

func TestHundredConcurrentStreams(t *testing.T) {
	checkGoroutines(t)
	p := NewPair(t, PairOptions{Handlers: map[Kind]func(net.Conn){KindDocker: echo}})
	var wg sync.WaitGroup
	errs := make(chan error, 100)
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := p.Server.Open(ctxT(t), KindDocker)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			msg := bytes.Repeat([]byte{byte(i)}, 100_000)
			go func() {
				_, _ = c.Write(msg)
				_ = c.(interface{ CloseWrite() error }).CloseWrite()
			}()
			b, err := io.ReadAll(c)
			if err != nil || !bytes.Equal(b, msg) {
				errs <- fmt.Errorf("stream %d: %d bytes, %v", i, len(b), err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestStreamLimit(t *testing.T) {
	block := make(chan struct{})
	p := NewPair(t, PairOptions{Handlers: map[Kind]func(net.Conn){KindDocker: func(c net.Conn) {
		<-block
		c.Close()
	}}})
	defer close(block)
	var conns []net.Conn
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	for i := 0; i < maxStreams; i++ {
		c, err := p.Server.Open(ctxT(t), KindDocker)
		if err != nil {
			t.Fatalf("stream %d: %v", i, err)
		}
		conns = append(conns, c)
	}
	if _, err := p.Server.Open(ctxT(t), KindDocker); !errors.Is(err, ErrTooManyStreams) {
		t.Fatalf("257th stream: %v", err)
	}
	conns[0].Close()
	c, err := p.Server.Open(ctxT(t), KindDocker)
	if err != nil {
		t.Fatalf("after closing one: %v", err)
	}
	conns[0] = c
}

func TestAgentOpenedStreamsRejected(t *testing.T) {
	p := NewPair(t, PairOptions{})
	for i := 0; i < 17; i++ {
		st, err := p.Agent.mux.OpenStream()
		if err != nil {
			break // the server may already have dropped the session
		}
		st.Close()
	}
	select {
	case <-p.Server.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("server kept a session whose agent opens streams")
	}
	err := <-p.AgentDone
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != CloseAuthFailed {
		t.Fatalf("agent saw %v", err)
	}
}

func TestUnknownKindClosed(t *testing.T) {
	p := NewPair(t, PairOptions{Handlers: map[Kind]func(net.Conn){KindDocker: echo}})
	for _, k := range []Kind{"nope", KindAgent} { // KindAgent has no handler here
		c, err := p.Server.Open(ctxT(t), k)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := c.Read(make([]byte, 1))
		if n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("%s: read %d %v", k, n, err)
		}
		c.Close()
	}
}

func TestLongKindLineClosed(t *testing.T) {
	if _, err := readKind(fakeConn{strings.NewReader(strings.Repeat("a", 40) + "\n")}); err == nil {
		t.Fatal("long kind line accepted")
	}
	k, err := readKind(fakeConn{strings.NewReader("docker\nGET / HTTP/1.1")})
	if err != nil || k != KindDocker {
		t.Fatalf("%q %v", k, err)
	}
}

type fakeConn struct{ io.Reader }

func (fakeConn) Write(b []byte) (int, error)      { return len(b), nil }
func (fakeConn) Close() error                     { return nil }
func (fakeConn) LocalAddr() net.Addr              { return tunnelAddr{} }
func (fakeConn) RemoteAddr() net.Addr             { return tunnelAddr{} }
func (fakeConn) SetDeadline(time.Time) error      { return nil }
func (fakeConn) SetReadDeadline(time.Time) error  { return nil }
func (fakeConn) SetWriteDeadline(time.Time) error { return nil }

// shortTempDir is a temp dir with a short path: macOS limits unix socket
// paths to about 104 bytes, which t.TempDir() can exceed.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestSessionEndClosesStreams(t *testing.T) {
	checkGoroutines(t)
	block := make(chan struct{})
	defer close(block)
	p := NewPair(t, PairOptions{Handlers: map[Kind]func(net.Conn){KindDocker: func(c net.Conn) {
		<-block
		c.Close()
	}}})
	c, err := p.Server.Open(ctxT(t), KindDocker)
	if err != nil {
		t.Fatal(err)
	}
	readErr := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		readErr <- err
	}()
	time.Sleep(50 * time.Millisecond)
	_ = p.Server.Close(CloseRemoved, "host removed")
	select {
	case err := <-readErr:
		if err == nil {
			t.Fatal("read returned data")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocked read did not return")
	}
	if _, err := p.Server.Open(ctxT(t), KindDocker); !errors.Is(err, ErrSessionClosed) {
		t.Fatalf("open after close: %v", err)
	}
	err = <-p.AgentDone
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != CloseRemoved || ce.Reason != "host removed" {
		t.Fatalf("agent saw %v", err)
	}
}

func TestCloseCodesReachAgent(t *testing.T) {
	for _, code := range []CloseCode{CloseReplaced, CloseRepaired, CloseIncompatible, CloseAuthFailed} {
		p := NewPair(t, PairOptions{})
		_ = p.Server.Close(code, "bye")
		var ce *CloseError
		if err := <-p.AgentDone; !errors.As(err, &ce) || ce.Code != code {
			t.Fatalf("code %d: agent saw %v", code, err)
		}
	}
	// Shutting down (1001) reads as a normal close: no code.
	p := NewPair(t, PairOptions{})
	_ = p.Server.Close(CloseGoingAway, "shutdown")
	var ce *CloseError
	if err := <-p.AgentDone; !errors.As(err, &ce) || ce.Code >= 4000 {
		t.Fatalf("going away: %v", err)
	}
}

func TestPingAndDeadAgent(t *testing.T) {
	tun := Tuning{KeepAlive: 200 * time.Millisecond, WriteTimeout: 300 * time.Millisecond}
	srv := newAcceptServer(t, nil, ServerOptions{Tuning: tun})
	// An agent that completes the handshake, then never reads again.
	ws, ch := rawDial(t, srv.URL, nil)
	host := strings.TrimPrefix(srv.URL, "http://")
	if err := writeJSON(ctxT(t), ws, signedHello(newKey(t), ch.Nonce, host)); err != nil {
		t.Fatal(err)
	}
	var wel Welcome
	if err := readJSON(ctxT(t), ws, &wel); err != nil {
		t.Fatal(err)
	}
	ss := <-srv.sessions
	start := time.Now()
	select {
	case <-ss.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("dead agent not detected")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("detected after %v", d)
	}
}

func TestAgentHTTPOverStream(t *testing.T) {
	checkGoroutines(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /agent/v1/info", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version":"0.3.0"}`))
	})
	handle, shutdown := ServeHTTP(mux)
	t.Cleanup(func() { _ = shutdown(context.Background()) })
	p := NewPair(t, PairOptions{Handlers: map[Kind]func(net.Conn){KindAgent: handle}})
	for i := 0; i < 3; i++ { // reuses the kept-alive stream
		resp, err := p.Server.AgentHTTP().Get("http://agent/agent/v1/info")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || string(b) != `{"version":"0.3.0"}` {
			t.Fatalf("%d %s", resp.StatusCode, b)
		}
	}
	p.Server.AgentHTTP().CloseIdleConnections()
}

func TestServeReturnsOnContextCancel(t *testing.T) {
	srv := newAcceptServer(t, nil, ServerOptions{})
	as, _, err := DialAgent(ctxT(t), AgentConfig{URL: srv.URL, Key: newKey(t)})
	if err != nil {
		t.Fatal(err)
	}
	ss := <-srv.sessions
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- as.Serve(ctx, nil) }()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	select {
	case <-ss.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("server did not notice the agent leaving")
	}
}
