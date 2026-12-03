package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

// rawAgent speaks the tunnel protocol by hand (it does not use
// internal/tunnel's agent side), so it can do what a compromised agent
// would: open streams to the server, answer the server's docker streams
// with anything, write oversized WebSocket messages, drop the session in
// the middle of a response.
type rawAgent struct {
	ws      *websocket.Conn
	mux     *yamux.Session
	welcome tunnel.Welcome
	cancel  context.CancelFunc
	// docker handles the request head of each docker stream; nil pipes
	// the stream to the agent's engine.
	docker atomic.Pointer[func(st net.Conn, head []byte, br *bufio.Reader)]
	// agentAPI answers the server's agent streams (GET path → status and
	// body); nil drops them, like an agent without an API.
	agentAPI atomic.Pointer[func(path string) (int, []byte)]
	engine   string // socket of its honest engine
}

// dialRaw runs the handshake (signature over the server's nonce, the key
// and the dialled host) and starts yamux like a real agent.
func dialRaw(t *testing.T, e *env, key ed25519.PrivateKey, token, engineSock string) (*rawAgent, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u := *e.url
	u.Scheme, u.Path = "ws", tunnel.Path
	// Every test's agents come from 127.0.0.1 and share the server's limit on
	// handshakes in progress per address, so a busy run can answer 429 for a
	// moment. A real agent tries again; so does this one.
	var ws *websocket.Conn
	for {
		c, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
			Subprotocols: []string{tunnel.Subprotocol},
			HTTPHeader:   http.Header{"User-Agent": []string{"boxship-agent/" + version.Version}},
		})
		if err == nil {
			ws = c
			break
		}
		if resp == nil || resp.StatusCode != http.StatusTooManyRequests || ctx.Err() != nil {
			return nil, err
		}
		time.Sleep(100 * time.Millisecond)
	}
	readMsg := func(v any) error {
		_, b, err := ws.Read(ctx)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, v)
	}
	var ch tunnel.Challenge
	if err := readMsg(&ch); err != nil {
		ws.CloseNow()
		return nil, err
	}
	pub := key.Public().(ed25519.PublicKey)
	hello := tunnel.Hello{
		Type: tunnel.TypeHello, Protocol: tunnel.Protocol, Version: version.Version,
		PublicKey: pub, DialedHost: e.url.Host, JoinToken: token, Hostname: "evil",
		Signature: ed25519.Sign(key, tunnel.SignedPayload(ch.Nonce, pub, e.url.Host)),
	}
	b, _ := json.Marshal(hello)
	if err := ws.Write(ctx, websocket.MessageText, b); err != nil {
		ws.CloseNow()
		return nil, err
	}
	var reply struct {
		tunnel.Welcome
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := readMsg(&reply); err != nil {
		ws.CloseNow()
		return nil, err
	}
	if reply.Type != tunnel.TypeWelcome {
		ws.CloseNow()
		return nil, fmt.Errorf("refused %d: %s", reply.Code, reply.Message)
	}
	sctx, scancel := context.WithCancel(context.Background())
	nc := websocket.NetConn(sctx, ws, websocket.MessageBinary)
	ws.SetReadLimit(4 << 20)
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	mux, err := yamux.Server(nc, cfg)
	if err != nil {
		scancel()
		ws.CloseNow()
		return nil, err
	}
	ra := &rawAgent{ws: ws, mux: mux, welcome: reply.Welcome, cancel: scancel, engine: engineSock}
	go ra.serve()
	t.Cleanup(ra.close)
	return ra, nil
}

func (ra *rawAgent) close() {
	_ = ra.mux.Close()
	ra.cancel()
	ra.ws.CloseNow()
}

// closed reports whether the server ended the session within d.
func (ra *rawAgent) closed(d time.Duration) bool {
	select {
	case <-ra.mux.CloseChan():
		return true
	case <-time.After(d):
		return false
	}
}

// setDocker sets the handler for the request heads of docker streams.
func (ra *rawAgent) setDocker(h func(st net.Conn, head []byte, br *bufio.Reader)) {
	ra.docker.Store(&h)
}

func (ra *rawAgent) serve() {
	for {
		st, err := ra.mux.AcceptStream()
		if err != nil {
			return
		}
		go func() {
			defer st.Close()
			br := bufio.NewReader(st)
			kind, err := br.ReadString('\n')
			if err == nil && kind == "agent\n" {
				ra.answerAgent(st, br)
				return
			}
			if err != nil || kind != "docker\n" {
				return
			}
			head, err := readHead(br)
			if err != nil {
				return
			}
			if h := ra.docker.Load(); h != nil {
				(*h)(st, head, br)
				return
			}
			pipeToEngine(st, head, br, ra.engine)
		}()
	}
}

// answerAgent answers one request on an agent stream with agentAPI, as
// the raw bytes of an HTTP/1.1 response (Connection: close).
func (ra *rawAgent) answerAgent(st net.Conn, br *bufio.Reader) {
	h := ra.agentAPI.Load()
	if h == nil {
		return
	}
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	code, body := (*h)(req.URL.Path)
	fmt.Fprintf(st, "HTTP/1.1 %d %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		code, http.StatusText(code), len(body))
	_, _ = st.Write(body)
}

// readHead reads one HTTP request head (up to the blank line).
func readHead(br *bufio.Reader) ([]byte, error) {
	var head bytes.Buffer
	for head.Len() < 64<<10 {
		line, err := br.ReadString('\n')
		head.WriteString(line)
		if err != nil {
			return nil, err
		}
		if line == "\r\n" {
			return head.Bytes(), nil
		}
	}
	return nil, errors.New("request head too long")
}

// pipeToEngine replays head and pipes the rest of the stream to the engine
// (the honest path). The request gets "Connection: close", so the server's
// client opens a new stream for its next request and every request head
// passes through the docker handler.
func pipeToEngine(st net.Conn, head []byte, br *bufio.Reader, sock string) {
	eng, err := net.Dial("unix", sock)
	if err != nil {
		return
	}
	defer eng.Close()
	if !bytes.Contains(bytes.ToLower(head), []byte("\r\nconnection:")) {
		head = append(bytes.TrimSuffix(head, []byte("\r\n")), "Connection: close\r\n\r\n"...)
	}
	if _, err := eng.Write(head); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(eng, br); done <- struct{}{} }()
	go func() { _, _ = io.Copy(st, eng); done <- struct{}{} }()
	<-done
}

// onContainerList returns a docker handler that runs hostile for the
// container list (GET /containers/json) and is honest for everything else,
// so the hub's probes (ping, info) keep the host online.
func (ra *rawAgent) onContainerList(hostile func(st net.Conn)) func(net.Conn, []byte, *bufio.Reader) {
	return func(st net.Conn, head []byte, br *bufio.Reader) {
		line, _, _ := strings.Cut(string(head), "\r\n")
		if strings.HasPrefix(line, "GET ") && strings.Contains(line, "/containers/json") {
			hostile(st)
			return
		}
		pipeToEngine(st, head, br, ra.engine)
	}
}

func TestHostileAgent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	// An honest host next to the hostile one: it must keep working.
	goodEng := startXEngine(t, "good", "ENGINE-GOOD", webContainer(webA, "web"))
	goodID, goodToken := e.addHost("good")
	e.startAgent("good", goodToken, goodEng, "", "")
	e.waitOnline(goodID)
	stillServing := func(t *testing.T) {
		t.Helper()
		if code := e.admin.json("GET", "/api/hosts/"+goodID+"/containers", nil, nil); code != 200 {
			t.Fatalf("the honest host stopped working: %d", code)
		}
		if code := e.admin.json("GET", "/api/hosts/local/containers", nil, nil); code != 200 {
			t.Fatalf("the local host stopped working: %d", code)
		}
	}

	evilEng := startXEngine(t, "evil", "ENGINE-EVIL", webContainer(webB, "web"))
	evilID, evilToken := e.addHost("evil")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	ra, err := dialRaw(t, e, key, evilToken, evilEng.Sock)
	if err != nil {
		t.Fatal(err)
	}
	if ra.welcome.HostID != evilID {
		t.Fatalf("welcome %+v", ra.welcome)
	}
	e.waitOnline(evilID)
	H := "/api/hosts/" + evilID
	if code := e.admin.json("GET", H+"/containers", nil, nil); code != 200 {
		t.Fatalf("honest phase: %d", code)
	}

	t.Run("garbage instead of an HTTP response", func(t *testing.T) {
		ra.setDocker(ra.onContainerList(func(st net.Conn) {
			junk := make([]byte, 4096)
			_, _ = rand.Read(junk)
			_, _ = st.Write(append([]byte("\x00\xffNOT HTTP\r\n\r\n"), junk...))
		}))
		defer ra.docker.Store(nil)
		code, body := e.admin.body("GET", H+"/containers", nil)
		if code != http.StatusBadGateway {
			t.Fatalf("garbage: %d %s, want 502", code, body)
		}
		stillServing(t)
	})

	t.Run("a response larger than the cap is cut off with 502", func(t *testing.T) {
		if testing.Short() {
			t.Skip("sends 70 MiB through the tunnel")
		}
		var sent atomic.Int64
		ra.setDocker(ra.onContainerList(func(st net.Conn) {
			// A valid JSON prefix all the way (a list of containers with
			// big labels), so only the size can stop the decoder.
			item := `{"Id":"` + webB + `","Names":["/web"],"Labels":{"pad":"` + strings.Repeat("x", 4000) + `"}},`
			chunk := []byte(strings.Repeat(item, 16))
			const size = 70 << 20
			_, _ = fmt.Fprintf(st, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n[", size)
			var n int64
			for n+int64(len(chunk)) < size {
				w, err := st.Write(chunk)
				n += int64(w)
				if err != nil {
					break
				}
			}
			sent.Store(n)
		}))
		defer ra.docker.Store(nil)
		// The honest host answers while the huge response is in flight.
		var wg sync.WaitGroup
		wg.Go(func() {
			for range 5 {
				if code := e.admin.json("GET", "/api/hosts/"+goodID+"/containers", nil, nil); code != 200 {
					t.Errorf("honest host during the huge response: %d", code)
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
		code, body := e.admin.body("GET", H+"/containers", nil)
		wg.Wait()
		if code != http.StatusBadGateway || !strings.Contains(string(body), "engine response too large") {
			t.Fatalf("huge response: %d %.200s", code, body)
		}
		if n := sent.Load(); n >= 70<<20-1 {
			t.Fatalf("the server read the whole %d bytes instead of stopping at the cap", n)
		}
		stillServing(t)
	})

	t.Run("a stalled response is released when the browser gives up", func(t *testing.T) {
		released := make(chan struct{})
		ra.setDocker(ra.onContainerList(func(st net.Conn) {
			_, _ = io.Copy(io.Discard, st) // never answers; returns when the server closes the stream
			close(released)
		}))
		defer ra.docker.Store(nil)
		rctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
		req, _ := http.NewRequestWithContext(rctx, "GET", e.srv.URL+H+"/containers", nil)
		for _, c := range e.admin.hc.Jar.Cookies(e.url) {
			req.AddCookie(c)
		}
		if res, err := e.admin.hc.Do(req); err == nil {
			res.Body.Close()
			t.Fatalf("a stalled engine answered %d", res.StatusCode)
		}
		select {
		case <-released:
		case <-time.After(10 * time.Second):
			t.Fatal("the tunnel stream stayed open after the browser left")
		}
		stillServing(t)
	})

	t.Run("dropping the session mid-response", func(t *testing.T) {
		ra.setDocker(ra.onContainerList(func(st net.Conn) {
			_, _ = io.WriteString(st, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n[{\"Id\":")
			time.Sleep(50 * time.Millisecond)
			ra.close()
		}))
		start := time.Now()
		code, body := e.admin.body("GET", H+"/containers", nil)
		if code/100 != 5 || time.Since(start) > 10*time.Second {
			t.Fatalf("session dropped mid-response: %d %s after %s", code, body, time.Since(start))
		}
		e.waitHost(evilID, "offline", func(h hosts.Host, ok bool) bool { return ok && h.Status == hosts.Offline })
		stillServing(t)
	})

	// The agent comes back with its pinned key (no token) for the rest.
	redial := func(t *testing.T) *rawAgent {
		t.Helper()
		r, err := dialRaw(t, e, key, "", evilEng.Sock)
		if err != nil {
			t.Fatalf("reconnect with the pinned key: %v", err)
		}
		e.waitOnline(evilID)
		return r
	}

	t.Run("streams opened by the agent reach nothing and get it disconnected", func(t *testing.T) {
		r := redial(t)
		st, err := r.mux.OpenStream()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(st, "GET /api/hosts HTTP/1.1\r\nHost: x\r\n\r\n")
		_ = st.SetReadDeadline(time.Now().Add(5 * time.Second))
		if b, err := io.ReadAll(st); len(b) != 0 || (err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, yamux.ErrStreamClosed)) {
			t.Fatalf("a stream opened by the agent answered %q (err %v)", b, err)
		}
		for range 20 {
			s, err := r.mux.OpenStream()
			if err != nil {
				break
			}
			s.Close()
		}
		if !r.closed(10 * time.Second) {
			t.Fatal("the server kept the session of an agent that opens streams")
		}
		e.waitHost(evilID, "offline", func(h hosts.Host, ok bool) bool { return ok && h.Status == hosts.Offline })
		stillServing(t)
	})

	t.Run("an oversized WebSocket message ends the session", func(t *testing.T) {
		r := redial(t)
		_ = r.ws.Write(ctx, websocket.MessageBinary, make([]byte, 3<<20))
		// The server reads the zeros as empty yamux frames, about 175 000 of them, until
		// the 2 MiB message limit ends the session. With the race detector on a busy
		// runner that alone took 10.5 s once, so the wait is generous: what matters is
		// that the session ends, not how fast.
		if !r.closed(60 * time.Second) {
			t.Fatal("the server accepted a 3 MiB WebSocket message")
		}
		e.waitHost(evilID, "offline", func(h hosts.Host, ok bool) bool { return ok && h.Status == hosts.Offline })
		stillServing(t)
	})

	t.Run("the agent's key does not open another host", func(t *testing.T) {
		// A host ID never comes from the agent: the same key authenticates
		// the same host, and a join token of another host with this
		// (already pinned) key is refused.
		otherID, otherToken := e.addHost("other")
		if _, err := dialRaw(t, e, key, otherToken, evilEng.Sock); err == nil {
			t.Fatal("a key pinned to one host enrolled a second host")
		}
		r := redial(t)
		if r.welcome.HostID != evilID {
			t.Fatalf("the key opened host %s, want %s", r.welcome.HostID, evilID)
		}
		if h, _ := findHost(e.admin.listHosts(), otherID); h.Status != hosts.Pending {
			t.Fatalf("the other host is %s, want pending", h.Status)
		}
	})
}
