package agent

import (
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

// idleEngine accepts connections that read their input and then stay
// idle (like an attach to a process that ignores its hang-up): they never
// write and never close until the test ends. inEOF counts connections
// whose input ended.
type idleEngine struct {
	sock  string
	conns atomic.Int64
	inEOF atomic.Int64
}

func startIdleEngine(t *testing.T) *idleEngine {
	t.Helper()
	ie := &idleEngine{sock: filepath.Join(enginetest.ShortTempDir(t), "i.sock")}
	l, err := net.Listen("unix", ie.sock)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop); l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			ie.conns.Add(1)
			go func() {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c) // until the peer half- or fully closes
				ie.inEOF.Add(1)
				// Idle: never write, never close first; wait for the test end.
				<-stop
			}()
		}
	}()
	return ie
}

// Security review (LOW): the server closes a docker stream while the
// engine stays idle; the agent's handler must still end (after the
// tunnel's stream close timeout resets the stream) and drop the engine
// connection.
func TestDockerPipeEndsWhenServerClosesIdleStream(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the tunnel's 30 s stream close timeout")
	}
	ie := startIdleEngine(t)
	engines := newConnSet()
	handlerDone := make(chan struct{})
	pipe := dockerPipe("unix", ie.sock, slog.New(slog.DiscardHandler), engines)
	p := tunnel.NewPair(t, tunnel.PairOptions{Handlers: map[tunnel.Kind]func(net.Conn){
		tunnel.KindDocker: func(c net.Conn) { pipe(c); close(handlerDone) },
	}})
	c, err := p.Server.Open(context.Background(), tunnel.KindDocker)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write([]byte("POST /exec/x/start HTTP/1.1\r\n\r\n"))
	deadline := time.Now().Add(5 * time.Second)
	for engines.open() != 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	c.Close() // what closing the hijacked exec connection does
	select {
	case <-handlerDone:
	case <-time.After(40 * time.Second):
		t.Fatalf("agent handler still running; engine conns %d", engines.open())
	}
	if n := engines.open(); n != 0 {
		t.Fatalf("engine conns %d", n)
	}
}

// When a session ends, its engine connections are closed at once, even
// those the server never closed.
func TestAgentClosesEngineConnsWhenSessionEnds(t *testing.T) {
	ie := startIdleEngine(t)
	ts := startServer(t, nil)
	ta := newTestAgent(t, ts, testToken, ie.sock, func(a *Agent) {
		a.Docker = docker.Unavailable(io.ErrClosedPipe) // identity lookups must not hit the idle engine
	})
	sess := ts.nextSession(t)
	ta.waitConnected(t)
	var streams []net.Conn
	for range 3 {
		c, err := sess.Open(context.Background(), tunnel.KindDocker)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte("GET /events HTTP/1.1\r\n\r\n"))
		streams = append(streams, c)
	}
	waitUntil(t, "engine connections", func() bool { return ie.conns.Load() == 3 })
	engines := ta.engines.Load()
	waitUntil(t, "pipes registered", func() bool { return engines.open() == 3 })
	_ = sess.Close(tunnel.CloseGoingAway, "restart")
	// Every pipe of the old session ends although the engine stays idle
	// (the session end only half-closes the engine side by itself).
	waitUntil(t, "pipes of the ended session closed", func() bool { return engines.open() == 0 })
	// The engine notices the closes asynchronously; wait for all three.
	waitUntil(t, "engine saw 3 closes", func() bool { return ie.inEOF.Load() == 3 })
	for _, c := range streams {
		c.Close()
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestConnSetClosedRefusesNew(t *testing.T) {
	s := newConnSet()
	a, b := net.Pipe()
	defer b.Close()
	if !s.add(a) || s.open() != 1 {
		t.Fatal("add")
	}
	s.closeAll()
	if _, err := a.Write([]byte("x")); err == nil {
		t.Fatal("conn not closed")
	}
	c, d := net.Pipe()
	defer d.Close()
	if s.add(c) {
		t.Fatal("added after close")
	}
	c.Close()
}
