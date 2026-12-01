package agent

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

// dockerDialTimeout bounds the dial of the local engine for one stream.
const dockerDialTimeout = 5 * time.Second

// streamWatchEvery is how often a half-closed stream is checked for a
// reset (the server closed it fully).
var streamWatchEvery = time.Second

// dockerPipe returns the handler of docker streams: each stream gets its
// own connection to the engine (BOXSHIP_DOCKER_HOST), piped byte for byte with
// half-close both ways. A failed dial writes nothing and closes the stream;
// the server's SDK client then reports the engine as unreachable.
//
// Engine connections are registered in engines, which the agent closes
// when the session ends. And once the server has finished sending
// (stream→engine EOF), the stream is watched: a server that closed the
// stream completely resets it (after the tunnel's stream close timeout),
// and the engine connection is then closed. Without that, an idle engine
// connection (a hijacked exec whose process survived the console's
// hang-up) would hold a stream slot and an engine attach forever.
func dockerPipe(network, addr string, logger *slog.Logger, engines *connSet) func(net.Conn) {
	return func(c net.Conn) {
		d := net.Dialer{Timeout: dockerDialTimeout}
		e, err := d.Dial(network, addr)
		if err != nil {
			logger.Debug("docker engine dial failed", "err", err)
			c.Close()
			return
		}
		if !engines.add(e) {
			e.Close()
			c.Close()
			return
		}
		defer engines.remove(e)
		ws := &watchedStream{Conn: c, eof: make(chan struct{})}
		done := make(chan struct{})
		defer close(done)
		go watchReset(ws, e, done)
		_ = tunnel.Pipe(ws, e)
	}
}

// watchReset waits until the stream's read side ended, then polls it: a
// read on a half-closed stream returns io.EOF at once, a reset stream
// returns an error. On the error (or once the stream is fully closed by
// Pipe, which also ends done) the engine connection is closed.
func watchReset(ws *watchedStream, engine net.Conn, done <-chan struct{}) {
	select {
	case <-done:
		return
	case <-ws.eof:
	}
	t := time.NewTicker(streamWatchEvery)
	defer t.Stop()
	var b [1]byte
	for {
		select {
		case <-done:
			return
		case <-t.C:
		}
		// Nobody else reads the stream after its EOF.
		if _, err := ws.Conn.Read(b[:]); err != nil && !errors.Is(err, io.EOF) {
			engine.Close()
			ws.Conn.Close()
			return
		}
	}
}

// watchedStream reports when its read side reached EOF (the server
// finished sending: half-close or full close).
type watchedStream struct {
	net.Conn
	eof  chan struct{}
	once sync.Once
}

func (w *watchedStream) Read(p []byte) (int, error) {
	n, err := w.Conn.Read(p)
	if errors.Is(err, io.EOF) {
		w.once.Do(func() { close(w.eof) })
	}
	return n, err
}

// CloseWrite passes the half-close on to the tunnel stream.
func (w *watchedStream) CloseWrite() error {
	if cw, ok := w.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return w.Conn.Close()
}

// connSet is the engine connections of one session.
type connSet struct {
	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
}

func newConnSet() *connSet { return &connSet{conns: map[net.Conn]struct{}{}} }

// add registers c; false once the set is closed (the session ended).
func (s *connSet) add(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[c] = struct{}{}
	return true
}

func (s *connSet) remove(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

// closeAll closes every registered connection and refuses new ones. The
// connections stay registered until their handlers return.
func (s *connSet) closeAll() {
	s.mu.Lock()
	s.closed = true
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		c.Close()
	}
}

// open is the number of connections whose handlers still run.
func (s *connSet) open() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}
