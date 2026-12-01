package docker

import (
	"context"
	"io"
	"time"
)

// Exec is the console: exec sessions over a TTY.
type Exec interface {
	// Exec starts o.Cmd in the running container id with a TTY and stdin
	// attached. The process is never privileged and its environment is
	// only TERM=xterm-256color (on top of the container's own).
	Exec(ctx context.Context, containerID string, o ExecOptions) (ExecSession, error)
}

// ExecOptions selects what a console runs. Cmd is an argv array, never
// passed to a shell by BoxShip.
type ExecOptions struct {
	Cmd        []string
	User       string // "" = the container's default user
	Cols, Rows uint   // initial TTY size; 0 = engine default
}

// ExecTerm is the only environment variable a console sets.
const ExecTerm = "TERM=xterm-256color"

// ExecSession is a running console process.
type ExecSession interface {
	// Read returns TTY output; Write sends stdin. Close ends the session:
	// it closes the engine connection. That does NOT hang the process up
	// (the engine's shim keeps the PTY open), so call Hangup first when the
	// process may still run.
	io.ReadWriteCloser
	Resize(ctx context.Context, cols, rows uint) error
	// ExitCode is the process's exit code once its output has ended.
	ExitCode(ctx context.Context) (int, error)
	// Hangup does what a terminal hang-up makes a shell do, for a console
	// that closes while its process still runs: it writes Ctrl-C (interrupt
	// the foreground job, clear the line), waits HangupGap, writes Ctrl-D
	// (end of input at an empty prompt: the shell exits) and polls the exec
	// for up to HangupWait or until ctx ends. stillRunning reports a process
	// that ignored both keys (an editor, for example). It is a no-op
	// (false, nil) once the process has ended. The Engine API cannot signal
	// an exec process, so this is the best a non-root client can do.
	Hangup(ctx context.Context) (stillRunning bool, err error)
	// IDs are the container and exec IDs, for log lines.
	IDs() (containerID, execID string)
}

// Hang-up timings (see ExecSession.Hangup).
const (
	HangupGap  = 150 * time.Millisecond
	HangupWait = 2 * time.Second
)

// Keys a TTY turns into SIGINT and end of input.
const (
	KeyCtrlC = 0x03
	KeyCtrlD = 0x04
)

// HangupTTY implements ExecSession.Hangup for a session whose stdin is w and
// whose process state running reports. The fakes use it too, so the key
// sequence is the same everywhere.
func HangupTTY(ctx context.Context, w io.Writer, running func(context.Context) (bool, error)) (stillRunning bool, err error) {
	if r, err := running(ctx); err != nil || !r {
		return false, err
	}
	// A write fails when the process ended meanwhile (or the stream broke).
	failed := func(werr error) (bool, error) {
		if r, err := running(ctx); err == nil && !r {
			return false, nil
		}
		return true, werr
	}
	if _, err := w.Write([]byte{KeyCtrlC}); err != nil {
		return failed(err)
	}
	select {
	case <-ctx.Done():
		return true, ctx.Err()
	case <-time.After(HangupGap):
	}
	if _, err := w.Write([]byte{KeyCtrlD}); err != nil {
		return failed(err)
	}
	deadline := time.Now().Add(HangupWait)
	for {
		if r, err := running(ctx); err == nil && !r {
			return false, nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return true, nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (u unavailable) Exec(context.Context, string, ExecOptions) (ExecSession, error) {
	return nil, u.err
}
