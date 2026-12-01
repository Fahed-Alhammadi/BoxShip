package server

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

const (
	defaultLogTail = 500
	maxLogTail     = 10000
)

var unixTimestamp = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,9})?$`)

// parseTail returns the tail line count: absent -> 500, above the cap -> the cap.
func parseTail(v string, present bool) (int, bool) {
	if !present {
		return defaultLogTail, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, false
	}
	return min(n, maxLogTail), true
}

func validSince(v string) bool {
	if _, err := time.Parse(time.RFC3339, v); err == nil {
		return true
	}
	return unixTimestamp.MatchString(v)
}

func (s *server) handleLogs(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	tail, ok := parseTail(q.Get("tail"), q.Has("tail"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid tail")
		return
	}
	since := q.Get("since")
	if since != "" && !validSince(since) {
		writeError(w, http.StatusBadRequest, "invalid since")
		return
	}
	follow := truthy(q.Get("follow"))
	var g *streamGuard
	if !follow {
		// A download is a plain HTTP stream: end it like the WebSocket
		// stream when the session or the host access ends.
		r, g = s.guardStream(r)
		defer g.stop()
	}
	stream, _, err := api.ContainerLogs(r.Context(), id, docker.LogOptions{
		Follow: follow, Timestamps: truthy(q.Get("timestamps")),
		Stdout: true, Stderr: true, Tail: tail, Since: since,
	})
	if err != nil {
		writeDockerError(w, err, "container")
		return
	}
	defer stream.Close()

	if !follow {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if _, err := io.Copy(w, stream); err != nil && g.ended() != "" {
			// Reset the connection: a cut-off download must not look complete.
			panic(http.ErrAbortHandler)
		}
		return
	}
	s.streamLogs(w, r, stream)
}

// streamLogs relays the log stream over a WebSocket as text frames. The
// handshake is a GET, so CSRF does not protect it; websocket.Accept's default
// same-origin check does.
func (s *server) streamLogs(w http.ResponseWriter, r *http.Request, stream io.ReadCloser) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept already wrote the error response
	}
	defer conn.CloseNow()

	// CloseRead discards client messages (and handles pongs) and cancels ctx
	// when the client goes away.
	ctx, cancel := context.WithCancel(conn.CloseRead(r.Context()))
	defer cancel()
	go func() {
		<-ctx.Done()
		stream.Close()
	}()
	go keepalive(ctx, cancel, conn)
	// Sign-out, session revocation or lost host access also ends an open
	// log stream (text frames are log data, so the reason goes in the
	// close frame).
	go s.watchSessionAndAccess(ctx, sessionToken(r), chi.URLParam(r, "hostID"), func(reason string) {
		conn.Close(websocket.StatusPolicyViolation, reason)
		cancel()
	})

	buf := make([]byte, 32*1024)
	var carry []byte // incomplete trailing UTF-8 sequence from the previous read
	for {
		n, rerr := stream.Read(buf)
		if n > 0 {
			data := append(carry, buf[:n]...)
			cut := len(data) - incompleteTail(data)
			carry = append([]byte(nil), data[cut:]...)
			if cut > 0 {
				if werr := writeText(ctx, conn, data[:cut]); werr != nil {
					return
				}
			}
		}
		if rerr != nil {
			if len(carry) > 0 {
				_ = writeText(ctx, conn, carry)
			}
			conn.Close(websocket.StatusNormalClosure, "")
			return
		}
	}
}

// Keepalive pings stop reverse proxies from closing a quiet log stream as idle.
// A package variable so tests can shorten it; the mutex keeps a test's change
// from racing with a stream still running from an earlier test.
var logPing = struct {
	sync.Mutex
	interval, timeout time.Duration
	hook              func(err error) // called after each ping; tests only
}{interval: 25 * time.Second, timeout: 10 * time.Second}

// keepalive pings the client until ctx ends. A failed ping ends the stream.
func keepalive(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn) {
	logPing.Lock()
	interval, timeout, hook := logPing.interval, logPing.timeout, logPing.hook
	logPing.Unlock()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		pctx, pcancel := context.WithTimeout(ctx, timeout)
		err := conn.Ping(pctx)
		pcancel()
		if hook != nil {
			hook(err)
		}
		if err != nil {
			conn.CloseNow()
			cancel()
			return
		}
	}
}

func writeText(ctx context.Context, conn *websocket.Conn, b []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, []byte(strings.ToValidUTF8(string(b), "�")))
}

// incompleteTail returns how many trailing bytes of b are the start of a
// multi-byte rune that has not fully arrived.
func incompleteTail(b []byte) int {
	for i := 1; i <= utf8.UTFMax-1 && i <= len(b); i++ {
		c := b[len(b)-i]
		if utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-i:]) {
				return i
			}
			return 0
		}
	}
	return 0
}
