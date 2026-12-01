package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// The console (exec over a WebSocket) is the most dangerous endpoint: a
// shell in any container. Its rules (M2 plan, "Security rules"):
//
//   - the handshake is a GET, so besides the session cookie and the
//     same-origin check of websocket.Accept, the first client frame must be
//     {"type":"auth","csrf":"<token>"} within execAuthWait, compared in
//     constant time with the session's token; otherwise the socket is closed
//     with a policy violation and no exec is created;
//   - the command is an argv array (repeated `cmd` query values, default
//     /bin/sh), never passed to a shell; the user is validated; the exec is
//     never privileged and its only env is TERM;
//   - at most maxConsoles consoles run per server (503 beyond);
//   - the console closes after the idle timeout from Settings → Server;
//   - whichever side ends first, the other is closed and the slot released.
//
// Wire protocol: client→server binary frames are stdin; text frames are JSON
// control messages (auth, resize). Server→client binary frames are TTY
// output; text frames are {"type":"exit","code":N} (then a normal close) or
// {"type":"error","message":"…"} (then close).

const (
	maxConsoles        = 16
	maxConsolesPerUser = 4    // so one user cannot take every console slot
	maxConsoleDim      = 1000 // cols and rows of a resize, 1..1000
)

// Timings tests shorten. Atomics: a console from an earlier test may still
// be reading them.
var (
	execAuthWait  atomic.Int64 // nanoseconds
	consoleMinute atomic.Int64 // the length of one "minute" of the idle setting
)

func init() {
	execAuthWait.Store(int64(5 * time.Second))
	consoleMinute.Store(int64(time.Minute))
}

// consoleIdle is the idle timeout from the settings; 0 = never.
func (s *server) consoleIdle() time.Duration {
	return time.Duration(s.settings().ConsoleIdleMinutes) * time.Duration(consoleMinute.Load())
}

// parseExecQuery validates the console's query: cmd (repeated, argv),
// user, and the optional initial cols/rows.
func parseExecQuery(q url.Values) (docker.ExecOptions, error) {
	o := docker.ExecOptions{Cmd: q["cmd"]}
	if !q.Has("cmd") {
		o.Cmd = []string{"/bin/sh"}
	}
	if err := validate.ExecCmd(o.Cmd); err != nil {
		return o, fmt.Errorf("invalid command: %w", err)
	}
	if u := q.Get("user"); u != "" {
		if !validate.ExecUser(u) {
			return o, errors.New("invalid user: use name, uid or name:group (letters, digits, '_', '.', '-')")
		}
		o.User = u
	}
	dim := func(name string) (uint, error) {
		v := q.Get(name)
		if v == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxConsoleDim {
			return 0, fmt.Errorf("invalid %s: must be 1-%d", name, maxConsoleDim)
		}
		return uint(n), nil
	}
	var err error
	if o.Cols, err = dim("cols"); err != nil {
		return o, err
	}
	if o.Rows, err = dim("rows"); err != nil {
		return o, err
	}
	return o, nil
}

func (s *server) handleExec(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	if h.Status != hosts.Online {
		writeError(w, http.StatusServiceUnavailable, h.Error)
		return
	}
	// A console in a BoxShip container (the server's, an agent's) is
	// a way into BoxShip itself: admins only, for as long as it is
	// open (pumpExec re-checks the role).
	protected := isProtectedContainer(r, api, protectedIDs(h), id)
	if u, _ := currentUser(r.Context()); !u.IsAdmin && protected {
		writeError(w, http.StatusForbidden, "only administrators can open a console in BoxShip's own containers")
		return
	}
	opts, err := parseExecQuery(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sess, ok := currentSession(r.Context())
	if !ok || sess.CSRFToken == "" {
		writeError(w, http.StatusUnauthorized, "not signed in")
		return
	}
	// Take a slot before the upgrade, so a full server can still answer
	// with a plain status: first the user's own (at most maxConsolesPerUser),
	// then one of the server's.
	u, _ := currentUser(r.Context())
	if !s.takeUserConsole(u.ID) {
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("you have too many open consoles (at most %d); close one first", maxConsolesPerUser))
		return
	}
	defer s.releaseUserConsole(u.ID)
	sem := s.consoleSem
	select {
	case sem <- struct{}{}:
	default:
		writeError(w, http.StatusServiceUnavailable, fmt.Sprintf("too many open consoles (at most %d)", maxConsoles))
		return
	}
	defer func() { <-sem }()

	conn, err := acceptWS(w, r, wsReadLimitExec) // checks the Origin
	if err != nil {
		return
	}
	defer conn.CloseNow()

	if !execAuth(r.Context(), conn, sess.CSRFToken) {
		return
	}
	es, err := api.Exec(r.Context(), id, opts)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, docker.ErrNotFound) {
			msg = "container not found"
		}
		_ = writeWSJSON(r.Context(), conn, map[string]string{"type": "error", "message": msg})
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	s.pumpExec(r.Context(), conn, es, sessionToken(r), h.ID, protected)
}

// execAuth reads the first frame and checks the CSRF token. On failure or
// timeout it closes the socket with a policy violation and returns false.
func execAuth(ctx context.Context, conn *websocket.Conn, token string) bool {
	timer := time.AfterFunc(time.Duration(execAuthWait.Load()), func() {
		conn.Close(websocket.StatusPolicyViolation, "authentication timeout")
	})
	typ, data, err := conn.Read(ctx)
	if !timer.Stop() || err != nil {
		return false // timed out (being closed) or the client left
	}
	var f struct {
		Type string `json:"type"`
		CSRF string `json:"csrf"`
	}
	if typ != websocket.MessageText || json.Unmarshal(data, &f) != nil || f.Type != "auth" ||
		subtle.ConstantTimeCompare([]byte(f.CSRF), []byte(token)) != 1 {
		conn.Close(websocket.StatusPolicyViolation, "authentication failed")
		return false
	}
	return true
}

type execControl struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// execStdinQueue is how many input frames (keystrokes, pastes, resizes) may
// wait for the engine. The WebSocket reader never blocks on the engine, so
// pongs, close frames and teardown keep working when the process does not
// read its stdin; a client that overruns the queue is disconnected.
const execStdinQueue = 64

// execInput is one queued stdin write or resize (data == nil).
type execInput struct {
	data       []byte
	cols, rows uint
}

// pumpExec relays the session both ways until either side ends, the idle
// timeout fires, a keepalive ping fails or the sign-in session ends. When
// ctx ends the exec session is hung up (if its process still runs) and
// closed, which unblocks every pending Read and Write on it; pumpExec waits
// for that, so the handler always returns (within about 3 s) and frees its
// slot.
//
// Closing the engine connection does not end the process: the engine has
// no "kill exec", and the containerd shim keeps the PTY open, so the shell
// never sees a hang-up. So when the console ends for any reason other than
// the process exiting, the session's Hangup sends Ctrl-C then Ctrl-D (what
// a hang-up would make a shell do) and checks that the exec ended; a
// process that ignores both (an editor) is logged as still running.
func (s *server) pumpExec(parent context.Context, conn *websocket.Conn, es docker.ExecSession, sessionToken, hostID string, adminOnly bool) {
	ctx, cancel := context.WithCancel(parent)
	// exited: the output ended on its own (the process is gone): no hang-up.
	var exited atomic.Bool
	// stdinMu orders user input and the hang-up keys. The hang-up waits
	// briefly for a write in progress; a write blocked on a process that
	// does not read its stdin is not waited for (the keys would block too).
	var stdinMu sync.Mutex
	tornDown := make(chan struct{})
	context.AfterFunc(ctx, func() {
		defer close(tornDown)
		if !exited.Load() {
			locked := stdinMu.TryLock()
			for wait := time.Now().Add(500 * time.Millisecond); !locked && time.Now().Before(wait); {
				time.Sleep(10 * time.Millisecond)
				locked = stdinMu.TryLock()
			}
			if locked {
				defer stdinMu.Unlock()
			}
			// Detached: ctx is over, and the request context may be too.
			hctx, hcancel := context.WithTimeout(context.Background(), 3*time.Second)
			still, err := es.Hangup(hctx)
			hcancel()
			cid, eid := es.IDs()
			switch {
			case still:
				s.Logger.Warn("console process still running after close",
					"host", hostID, "container", cid, "exec", eid, "err", err)
			case err != nil:
				s.Logger.Debug("console hang-up", "host", hostID, "container", cid, "exec", eid, "err", err)
			}
		}
		_ = es.Close()
	})
	defer func() {
		cancel()
		<-tornDown
	}()
	go keepalive(ctx, cancel, conn)
	go s.watchSocket(ctx, sessionToken, hostID, adminOnly, func(reason string) {
		_ = writeWSJSON(ctx, conn, map[string]string{"type": "error", "message": reason})
		conn.Close(websocket.StatusPolicyViolation, reason)
		cancel()
	})

	activity := make(chan struct{}, 1)
	touch := func() {
		select {
		case activity <- struct{}{}:
		default:
		}
	}
	if idle := s.consoleIdle(); idle > 0 {
		minutes := s.settings().ConsoleIdleMinutes
		go func() {
			t := time.NewTimer(idle)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-activity:
					t.Reset(idle)
				case <-t.C:
					_ = writeWSJSON(ctx, conn, map[string]string{
						"type": "error", "message": fmt.Sprintf("console closed after %d minutes without activity", minutes),
					})
					conn.Close(websocket.StatusNormalClosure, "idle timeout")
					cancel()
					return
				}
			}
		}()
	}

	// Queue → engine. Only this goroutine may block on the engine.
	input := make(chan execInput, execStdinQueue)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case in := <-input:
				if in.data == nil {
					if ctx.Err() == nil {
						_ = es.Resize(ctx, in.cols, in.rows)
					}
					continue
				}
				// select picks at random when ctx ended too: never write
				// queued input once the console is closing, so nothing
				// lands between the hang-up's Ctrl-C and Ctrl-D. The check
				// and the write happen under stdinMu, which the hang-up
				// holds.
				stdinMu.Lock()
				if ctx.Err() != nil {
					stdinMu.Unlock()
					return
				}
				// After the process ended, input is dropped; the exit frame
				// follows.
				_, _ = es.Write(in.data)
				stdinMu.Unlock()
			}
		}
	}()

	// Client → queue. A read error means the client left (or the socket was
	// closed): cancel, which closes the session and ends the output loop.
	go func() {
		defer cancel()
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			touch()
			var in execInput
			switch typ {
			case websocket.MessageBinary:
				if len(data) == 0 {
					continue
				}
				in = execInput{data: data}
			case websocket.MessageText:
				var m execControl
				if json.Unmarshal(data, &m) != nil || m.Type != "resize" ||
					m.Cols < 1 || m.Cols > maxConsoleDim || m.Rows < 1 || m.Rows > maxConsoleDim {
					continue
				}
				in = execInput{cols: uint(m.Cols), rows: uint(m.Rows)}
			default:
				continue
			}
			select {
			case input <- in:
			default:
				_ = writeWSJSON(ctx, conn, map[string]string{
					"type": "error", "message": "the console process is not reading its input; console closed",
				})
				conn.Close(websocket.StatusPolicyViolation, "input queue full")
				return
			}
		}
	}()

	// Engine → client. Once ctx has ended, output is drained (and dropped)
	// until the teardown closes the session, so the engine never stalls on
	// a full stream while the hang-up keys are on their way.
	buf := make([]byte, 32<<10)
	for {
		n, err := es.Read(buf)
		if n > 0 && ctx.Err() == nil {
			touch()
			wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
			werr := conn.Write(wctx, websocket.MessageBinary, buf[:n])
			wcancel()
			if werr != nil {
				cancel()
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				exited.Store(true)
			}
			break
		}
	}
	if ctx.Err() != nil {
		return // the client left, the idle timeout fired, a ping failed or the session ended
	}
	// The exit code tells the UI e.g. 126/127 (command not runnable / not
	// found), which the engine reports inside the stream, not as an error.
	ectx, ecancel := context.WithTimeout(ctx, 5*time.Second)
	code, err := es.ExitCode(ectx)
	ecancel()
	if err != nil {
		code = -1
	}
	_ = writeWSJSON(ctx, conn, map[string]any{"type": "exit", "code": code})
	conn.Close(websocket.StatusNormalClosure, "")
}

// takeUserConsole counts an open console for user id; false when the user
// already has maxConsolesPerUser open.
func (s *server) takeUserConsole(id int64) bool {
	s.consoleMu.Lock()
	defer s.consoleMu.Unlock()
	if s.consolesByUser == nil {
		s.consolesByUser = map[int64]int{}
	}
	if s.consolesByUser[id] >= maxConsolesPerUser {
		return false
	}
	s.consolesByUser[id]++
	return true
}

func (s *server) releaseUserConsole(id int64) {
	s.consoleMu.Lock()
	defer s.consoleMu.Unlock()
	if s.consolesByUser[id]--; s.consolesByUser[id] <= 0 {
		delete(s.consolesByUser, id)
	}
}
