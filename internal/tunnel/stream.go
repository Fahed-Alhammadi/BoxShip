package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"
)

// Limits and timings (plan "Tunnel protocol" and the threat model).
const (
	maxKindLine      = 16
	kindReadDeadline = 5 * time.Second
	maxStreams       = 256       // open streams per session, both sides
	streamWindow     = 512 << 10 // yamux MaxStreamWindowSize
	sessionReadLimit = 2 << 20   // WebSocket message limit once yamux runs
	handshakeLimit   = 8 << 10   // WebSocket message limit during the handshake
	maxInboundOnSrv  = 16        // streams an agent may (wrongly) open before the server drops it

	defaultKeepAlive        = 30 * time.Second
	defaultWriteTimeout     = 30 * time.Second
	defaultHandshakeTimeout = 10 * time.Second
	defaultStreamOpen       = 30 * time.Second
	// streamCloseTimeout bounds a stream that was closed on one side while
	// the other side still writes: after it, yamux resets the stream.
	streamCloseTimeout = 30 * time.Second
)

// Tuning overrides the session timings; zero values mean the defaults
// (keepalive 30 s, write timeout 30 s, handshake 10 s). Tests shorten them.
type Tuning struct {
	KeepAlive        time.Duration
	WriteTimeout     time.Duration
	HandshakeTimeout time.Duration
}

func (t Tuning) keepAlive() time.Duration    { return orDefault(t.KeepAlive, defaultKeepAlive) }
func (t Tuning) writeTimeout() time.Duration { return orDefault(t.WriteTimeout, defaultWriteTimeout) }
func (t Tuning) handshake() time.Duration {
	return orDefault(t.HandshakeTimeout, defaultHandshakeTimeout)
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

func yamuxConfig(t Tuning, logger *slog.Logger) *yamux.Config {
	return &yamux.Config{
		AcceptBacklog:          maxStreams,
		EnableKeepAlive:        true,
		KeepAliveInterval:      t.keepAlive(),
		ConnectionWriteTimeout: t.writeTimeout(),
		MaxStreamWindowSize:    streamWindow,
		StreamOpenTimeout:      defaultStreamOpen,
		StreamCloseTimeout:     streamCloseTimeout,
		Logger:                 slogPrinter{logger},
	}
}

// slogPrinter sends yamux's log lines to slog at debug level.
type slogPrinter struct{ l *slog.Logger }

func (p slogPrinter) Print(v ...any) { p.l.Debug("yamux: " + fmt.Sprint(v...)) }
func (p slogPrinter) Printf(format string, v ...any) {
	p.l.Debug("yamux: " + fmt.Sprintf(format, v...))
}
func (p slogPrinter) Println(v ...any) { p.l.Debug("yamux: " + fmt.Sprint(v...)) }

func loggerOr(l *slog.Logger) *slog.Logger {
	if l == nil {
		return slog.Default()
	}
	return l
}

// writeKind sends a stream's first line.
func writeKind(c net.Conn, k Kind) error {
	_, err := c.Write([]byte(string(k) + "\n"))
	return err
}

// readKind reads a stream's first line byte by byte (nothing after the
// newline is consumed), at most 16 bytes, within 5 seconds.
func readKind(c net.Conn) (Kind, error) {
	_ = c.SetReadDeadline(time.Now().Add(kindReadDeadline))
	defer c.SetReadDeadline(time.Time{})
	var line []byte
	b := make([]byte, 1)
	for len(line) < maxKindLine {
		if _, err := io.ReadFull(c, b); err != nil {
			return "", err
		}
		if b[0] == '\n' {
			return Kind(line), nil
		}
		line = append(line, b[0])
	}
	return "", errors.New("stream kind line too long")
}

// recordConn remembers the first read error of the WebSocket net.Conn, so
// the close code the peer sent can be reported after yamux has ended.
type recordConn struct {
	net.Conn
	once sync.Once
	err  atomic.Pointer[error]
}

func (c *recordConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		c.once.Do(func() { c.err.Store(&err) })
	}
	return n, err
}

func (c *recordConn) readErr() error {
	if p := c.err.Load(); p != nil {
		return *p
	}
	return nil
}

// closeWriter is a connection that can end its write side only: a TCP or
// unix socket, or a yamux stream (whose Close is a write half-close).
type closeWriter interface{ CloseWrite() error }

func closeWrite(c net.Conn) {
	switch v := c.(type) {
	case closeWriter:
		_ = v.CloseWrite()
	case *yamux.Stream:
		_ = v.Close() // FIN: the peer reads EOF, we can still read
	default:
		_ = c.Close()
	}
}

// Pipe copies a→b and b→a until both directions end. When one direction
// reaches EOF its destination's write side is closed (half-close), so
// request/response protocols and hijacked exec sessions behave as on a
// direct socket. On an error in either direction, or when both are done,
// both connections are closed. It returns the first error other than EOF.
func Pipe(a, b net.Conn) error {
	errc := make(chan error, 2)
	cp := func(dst, src net.Conn) {
		_, err := io.Copy(dst, src)
		if err == nil {
			closeWrite(dst)
		} else {
			// One side failed: tear both down so the other copy returns.
			a.Close()
			b.Close()
		}
		errc <- err
	}
	go cp(b, a)
	go cp(a, b)
	err1, err2 := <-errc, <-errc
	a.Close()
	b.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

// halfCloseStream is a yamux stream as the server hands it out: CloseWrite
// is the half-close the Docker SDK uses after stdin ends, and Close also
// stops pending reads at once (yamux then resets the stream if the agent
// keeps writing past streamCloseTimeout).
type halfCloseStream struct {
	*yamux.Stream
	release func()
	once    sync.Once
}

func (s *halfCloseStream) CloseWrite() error { return s.Stream.Close() }

func (s *halfCloseStream) Close() error {
	err := s.Stream.Close()
	_ = s.Stream.SetReadDeadline(time.Now())
	s.once.Do(func() {
		if s.release != nil {
			s.release()
		}
	})
	return err
}

// StreamListener is a net.Listener fed with tunnel streams, so an
// http.Server can serve the agent API (Kind "agent") over the tunnel.
type StreamListener struct {
	ch     chan net.Conn
	done   chan struct{}
	closed sync.Once
}

// NewStreamListener returns an open listener.
func NewStreamListener() *StreamListener {
	return &StreamListener{ch: make(chan net.Conn), done: make(chan struct{})}
}

// Handle hands c to the listener's Accept; it closes c when the listener
// is closed. Use it as the handler of a Kind.
func (l *StreamListener) Handle(c net.Conn) {
	select {
	case l.ch <- c:
	case <-l.done:
		c.Close()
	}
}

// Accept implements net.Listener.
func (l *StreamListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close implements net.Listener.
func (l *StreamListener) Close() error {
	l.closed.Do(func() { close(l.done) })
	return nil
}

// Addr implements net.Listener.
func (l *StreamListener) Addr() net.Addr { return tunnelAddr{} }

type tunnelAddr struct{}

func (tunnelAddr) Network() string { return "tunnel" }
func (tunnelAddr) String() string  { return "tunnel" }

// ServeHTTP runs h on a StreamListener and returns the stream handler to
// register for KindAgent, and a function that shuts the server down.
func ServeHTTP(h http.Handler) (handle func(net.Conn), shutdown func(context.Context) error) {
	l := NewStreamListener()
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	return l.Handle, func(ctx context.Context) error {
		err := srv.Shutdown(ctx)
		l.Close()
		return err
	}
}
