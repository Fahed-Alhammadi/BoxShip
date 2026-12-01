package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sync"
	"sync/atomic"

	"github.com/moby/moby/client"
)

// tunnelPlaceholderHost is only there for the SDK: every connection,
// including exec/attach hijacks, goes through the dialer.
const tunnelPlaceholderHost = "unix:///boxship-agent.sock"

// ErrResponseTooLarge cuts a non-streaming engine response bigger than
// maxEngineResponse (a hostile or broken remote engine must not exhaust the
// server's memory).
var ErrResponseTooLarge = errors.New("engine response too large")

// maxEngineResponse is the cap for non-streaming responses through a
// dialer client. An atomic so tests can lower it.
var maxEngineResponse atomic.Int64

func init() { maxEngineResponse.Store(64 << 20) }

// NewDialerClient is NewClient for an engine reached through dial (a tunnel
// stream per connection). Responses of non-streaming endpoints are capped at
// 64 MiB; streams (logs, stats, events, attach, exec, image pull, build,
// load, save, archives) pass through unchanged.
//
// The cap sits on the connection, not on an http.RoundTripper: the SDK
// clones the transport it is given and keeps using that transport's
// DialContext for hijacked requests, so a wrapping RoundTripper would
// either be dropped or break exec. Each connection watches the request
// line the transport writes and counts the response bytes that follow.
func NewDialerClient(dial func(ctx context.Context, network, addr string) (net.Conn, error)) (API, error) {
	capped := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &cappedConn{Conn: c, newRequest: true}, nil
	}
	// A unix placeholder host keeps the SDK's own transport free of proxy
	// settings and TLS (a transport with a TLS config would make the SDK
	// ignore our dialer for hijacks); WithHost sets a unix dialer, which
	// WithDialContext then replaces.
	c, err := client.New(
		client.WithHost(tunnelPlaceholderHost),
		client.WithDialContext(capped),
	)
	if err != nil {
		return nil, fmt.Errorf("docker client: %w", err)
	}
	return &sdkClient{c: c}, nil
}

// streamingPath matches engine endpoints whose responses are streams or
// large downloads (after the /vX.Y prefix).
var streamingPath = regexp.MustCompile(`^(?:/v[0-9.]+)?(?:` +
	`/containers/[^/]+/(?:logs|stats|attach|archive|export)` +
	`|/events` +
	`|/exec/[^/]+/start` +
	`|/images/get` +
	`|/images/.+/get` +
	`|/images/.+/push` +
	`|/images/create` +
	`|/images/load` +
	`|/build` +
	`|/session` +
	`|/grpc` +
	`)$`)

// IsStreamingPath reports whether an Engine API path is passed through
// without the response cap.
func IsStreamingPath(p string) bool { return streamingPath.MatchString(p) }

// requestLine matches the start of a request line the transport writes.
var requestLine = regexp.MustCompile(`^(?:GET|HEAD|POST|PUT|DELETE) (/\S*) HTTP/1\.[01]\r?\n`)

// cappedConn limits the response to each non-streaming request on one
// engine connection. HTTP/1.1 without pipelining: the transport writes a
// request, then reads its response, so after response bytes were read the
// next request line starts a new request. An upgraded (hijacked)
// connection is a stream for good.
//
// Only a write that starts with a request line reclassifies the
// connection. The transport keeps writing a request body while its
// readLoop already reads, so an engine that answers before the body
// arrives must not turn the rest of the body (any other write) into an
// unclassified, uncapped request.
type cappedConn struct {
	net.Conn
	mu         sync.Mutex
	newRequest bool // response bytes were read: a request line may follow
	hijacked   bool
	streaming  bool
	read       int64
}

func (c *cappedConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.newRequest && !c.hijacked {
		if m := requestLine.FindSubmatch(p); m != nil {
			c.newRequest = false
			c.read = 0
			path := m[1]
			if i := bytes.IndexByte(path, '?'); i >= 0 {
				path = path[:i]
			}
			c.streaming = IsStreamingPath(string(path))
			if bytes.Contains(bytes.ToLower(p), []byte("\r\nupgrade:")) {
				c.hijacked, c.streaming = true, true
			}
		}
	}
	c.mu.Unlock()
	return c.Conn.Write(p)
}

func (c *cappedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.mu.Lock()
		c.newRequest = true
		c.read += int64(n)
		over := !c.streaming && c.read > maxEngineResponse.Load()
		c.mu.Unlock()
		if over {
			c.Conn.Close() // the rest is never read
			return 0, ErrResponseTooLarge
		}
	}
	return n, err
}

// CloseWrite half-closes when the underlying connection can (the SDK uses
// it to end an exec's stdin).
func (c *cappedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return errors.New("half-close not supported")
}
