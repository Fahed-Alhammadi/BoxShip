package dockertest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// ExecState is the fake's state for the console (M2 plan Task 6). It is
// embedded in FakeAPI, so its exported fields are set as f.Field.
type ExecState struct {
	// ExecExitCode is the exit code every fake exec reports.
	ExecExitCode int
	// ExecBlockStdin makes every session's Write block until Close, like a
	// process that never reads its stdin once the TTY buffer is full.
	ExecBlockStdin bool
	// ExecIgnoreHangup makes every session ignore Ctrl-D, like a full-screen
	// program; by default Ctrl-D ends the process like a shell at its prompt.
	ExecIgnoreHangup bool

	execs []*FakeExec
}

// ExecSessions returns every exec session started so far.
func (f *FakeAPI) ExecSessions() []*FakeExec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.execs)
}

// Exec implements docker.API (Errs["Exec"]). A stateful container must be
// running, like on the engine. The session echoes stdin to stdout and exits
// with ExecExitCode when stdin receives "exit\n".
func (f *FakeAPI) Exec(_ context.Context, id string, o docker.ExecOptions) (docker.ExecSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("exec %s cmd=%s user=%s size=%dx%d", id, strings.Join(o.Cmd, ","), o.User, o.Cols, o.Rows)
	if err := f.fail("Exec"); err != nil {
		return nil, err
	}
	if f.strict() {
		c := f.lookup(id)
		if c == nil {
			return nil, noSuchContainer(id)
		}
		if c.State != "running" {
			return nil, docker.NewError(docker.ErrConflict, "container "+c.ID+" is not running")
		}
	}
	e := &FakeExec{Opts: o, container: id, id: fmt.Sprintf("fakeexec%d", len(f.execs)+1),
		code: f.ExecExitCode, blockStdin: f.ExecBlockStdin, ignoreHangup: f.ExecIgnoreHangup}
	e.cond = sync.NewCond(&e.mu)
	f.execs = append(f.execs, e)
	return e, nil
}

// FakeExec is an in-memory exec session: an echoing TTY. "exit\n" ends
// the process, and so does Ctrl-D unless ExecIgnoreHangup is set.
type FakeExec struct {
	// Opts are the options the session was started with.
	Opts docker.ExecOptions

	container, id string

	mu      sync.Mutex
	cond    *sync.Cond
	out     []byte
	line    []byte
	stdin   []byte // everything written, in order
	exited  bool   // the process ended: EOF once out is drained
	closed  bool   // Close was called
	code    int
	resizes [][2]uint
	hangups int

	blockStdin   bool
	ignoreHangup bool
	writers      int // Writes blocked in blockStdin mode
}

// IDs implements docker.ExecSession.
func (e *FakeExec) IDs() (containerID, execID string) { return e.container, e.id }

// Hangup implements docker.ExecSession with docker.HangupTTY. A session
// whose stdin is blocked (ExecBlockStdin) cannot receive the keys: it
// reports a survivor at once instead of blocking.
func (e *FakeExec) Hangup(ctx context.Context) (bool, error) {
	e.mu.Lock()
	e.hangups++
	blocked := e.blockStdin
	e.mu.Unlock()
	running := func(context.Context) (bool, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return !e.exited, nil
	}
	if blocked {
		r, _ := running(ctx)
		return r, nil
	}
	return docker.HangupTTY(ctx, e, running)
}

// Hangups is how many times Hangup was called.
func (e *FakeExec) Hangups() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hangups
}

// Stdin returns every byte written to the session so far.
func (e *FakeExec) Stdin() []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.stdin)
}

// Exited reports whether the process ended.
func (e *FakeExec) Exited() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.exited
}

// Read implements io.Reader.
func (e *FakeExec) Read(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for len(e.out) == 0 && !e.exited && !e.closed {
		e.cond.Wait()
	}
	if e.closed {
		return 0, io.EOF
	}
	if len(e.out) > 0 {
		n := copy(p, e.out)
		e.out = e.out[n:]
		return n, nil
	}
	return 0, io.EOF
}

// Write implements io.Writer: the bytes are echoed.
func (e *FakeExec) Write(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.blockStdin {
		e.writers++
		e.cond.Broadcast()
		for !e.closed {
			e.cond.Wait()
		}
		e.writers--
	}
	if e.closed || e.exited {
		return 0, io.ErrClosedPipe
	}
	e.stdin = append(e.stdin, p...)
	e.out = append(e.out, p...)
	e.line = append(e.line, p...)
	if bytes.Contains(e.line, []byte("exit\n")) ||
		(!e.ignoreHangup && bytes.IndexByte(p, docker.KeyCtrlD) >= 0) {
		e.exited = true
	}
	if i := bytes.LastIndexByte(e.line, '\n'); i >= 0 {
		e.line = slices.Clone(e.line[i+1:])
	}
	e.cond.Broadcast()
	return len(p), nil
}

// Close implements io.Closer.
func (e *FakeExec) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.cond.Broadcast()
	return nil
}

// Resize implements docker.ExecSession.
func (e *FakeExec) Resize(_ context.Context, cols, rows uint) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.resizes = append(e.resizes, [2]uint{cols, rows})
	return nil
}

// ExitCode implements docker.ExecSession.
func (e *FakeExec) ExitCode(context.Context) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.code, nil
}

// Closed reports whether Close was called.
func (e *FakeExec) Closed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closed
}

// Resizes returns the [cols, rows] pairs received so far.
func (e *FakeExec) Resizes() [][2]uint {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.resizes)
}

// BlockedWriters is how many Writes are blocked (ExecBlockStdin).
func (e *FakeExec) BlockedWriters() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.writers
}
