package docker

import (
	"context"
	"sync"
	"time"

	"github.com/moby/moby/client"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// execDetachKeys replaces the engine's default detach sequence (Ctrl-P
// Ctrl-Q), which would otherwise end the console stream mid-session (and
// make Ctrl-P wait for the next key in shells). The engine only accepts
// sequences of "ctrl-<x>" names or single characters (moby/term ToBytes);
// none can be switched off, so this is an eight-key sequence of rarely used
// control codes (0x1d 0x1e 0x00 0x1f, twice) that nobody types by accident.
// Even if typed, it only detaches the stream: the server then sees the
// output end and closes the console.
const execDetachKeys = "ctrl-],ctrl-^,ctrl-@,ctrl-_,ctrl-],ctrl-^,ctrl-@,ctrl-_"

func (s *sdkClient) Exec(ctx context.Context, id string, o ExecOptions) (ExecSession, error) {
	// The server validated these already; check again so no caller can
	// reach the engine with something else.
	if err := validate.ExecCmd(o.Cmd); err != nil {
		return nil, NewError(ErrInvalid, err.Error())
	}
	if o.User != "" && !validate.ExecUser(o.User) {
		return nil, NewError(ErrInvalid, "invalid user")
	}
	size := client.ConsoleSize{Height: o.Rows, Width: o.Cols}
	if o.Rows == 0 || o.Cols == 0 {
		size = client.ConsoleSize{}
	}
	created, err := s.c.ExecCreate(ctx, id, client.ExecCreateOptions{
		User:         o.User,
		Privileged:   false, // never
		TTY:          true,
		ConsoleSize:  size,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		Env:          []string{ExecTerm},
		DetachKeys:   execDetachKeys,
		Cmd:          o.Cmd,
	})
	if err != nil {
		return nil, mapErr(err)
	}
	att, err := s.c.ExecAttach(ctx, created.ID, client.ExecAttachOptions{TTY: true, ConsoleSize: size})
	if err != nil {
		return nil, mapErr(err)
	}
	return &sdkExec{c: s.c, container: id, id: created.ID, hr: att.HijackedResponse}, nil
}

// sdkExec is an exec attached over a hijacked engine connection. With a TTY
// the stream is raw bytes both ways (no stdcopy framing).
type sdkExec struct {
	c         *client.Client
	container string
	id        string
	hr        client.HijackedResponse
	once      sync.Once
}

func (e *sdkExec) IDs() (containerID, execID string) { return e.container, e.id }

// Hangup implements ExecSession. The writes get a deadline from ctx, so a
// process that does not read its stdin cannot hold the caller.
func (e *sdkExec) Hangup(ctx context.Context) (bool, error) {
	if d, ok := ctx.Deadline(); ok {
		_ = e.hr.Conn.SetWriteDeadline(d)
		defer e.hr.Conn.SetWriteDeadline(time.Time{})
	}
	return HangupTTY(ctx, e.hr.Conn, func(ctx context.Context) (bool, error) {
		res, err := e.c.ExecInspect(ctx, e.id, client.ExecInspectOptions{})
		if err != nil {
			return false, mapErr(err)
		}
		return res.Running, nil
	})
}

func (e *sdkExec) Read(p []byte) (int, error)  { return e.hr.Reader.Read(p) }
func (e *sdkExec) Write(p []byte) (int, error) { return e.hr.Conn.Write(p) }

func (e *sdkExec) Close() error {
	var err error
	e.once.Do(func() { err = e.hr.Conn.Close() })
	return err
}

func (e *sdkExec) Resize(ctx context.Context, cols, rows uint) error {
	_, err := e.c.ExecResize(ctx, e.id, client.ExecResizeOptions{Width: cols, Height: rows})
	return mapErr(err)
}

// ExitCode inspects the exec. The engine may still report it running for a
// moment after the output ended, so it polls briefly until ctx ends.
func (e *sdkExec) ExitCode(ctx context.Context) (int, error) {
	for {
		res, err := e.c.ExecInspect(ctx, e.id, client.ExecInspectOptions{})
		if err != nil {
			return 0, mapErr(err)
		}
		if !res.Running {
			return res.ExitCode, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
