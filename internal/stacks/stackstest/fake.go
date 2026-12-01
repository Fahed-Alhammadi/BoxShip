// Package stackstest provides FakeRunner, an in-memory stacks.Runner for
// server tests: it records every call (with the DeployRequest it received,
// registry logins included) and replays scripted output lines.
package stackstest

import (
	"context"
	"maps"
	"sync"

	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

// Call is one recorded runner call.
type Call struct {
	Op     string // "info", "deploy", "act", "remove-files"
	Name   string // stack name ("" for info)
	Deploy stacks.DeployRequest
	Act    stacks.ActRequest
}

// FakeRunner implements stacks.Runner. Set the exported fields before use
// (or under no concurrent calls); Calls is safe at any time.
type FakeRunner struct {
	// InfoResult is returned by Info; zero means
	// {Enabled: true, Dir: stacks.DefaultDir, ComposeVersion: "2.40.0"}.
	InfoResult *stacks.Info
	// Lines are written to out by every Deploy and Act, in order, before
	// the result.
	Lines []stacks.Line
	// Errs makes an operation fail: keys "info", "deploy", "act",
	// "remove-files", and "act:<action>" (e.g. "act:down").
	Errs map[string]error
	// Kept is what RemoveFiles reports.
	Kept []string
	// Gate, when not nil, makes Deploy and Act wait (after their lines)
	// until it is closed or their context ends; the context's error is
	// then returned. Tests use it to hold an operation open.
	Gate chan struct{}
	// Started, when not nil, receives each Deploy or Act call as it starts
	// (non-blocking send; give it a buffer).
	Started chan Call
	// OnDeploy, when not nil, runs in every Deploy after its lines (and
	// Gate) and before Errs["deploy"]: what the deploy does to the engine
	// (Compose.Deploy recreates the changed services). Its error is the
	// deploy's error.
	OnDeploy func(ctx context.Context, name string, r stacks.DeployRequest) error

	mu    sync.Mutex
	calls []Call
}

var _ stacks.Runner = (*FakeRunner)(nil)

// Calls returns the calls made so far, in order.
func (f *FakeRunner) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

// CallsOf returns the calls of one operation ("deploy", "act", …).
func (f *FakeRunner) CallsOf(op string) []Call {
	var out []Call
	for _, c := range f.Calls() {
		if c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

func (f *FakeRunner) record(c Call) {
	// Copy the logins so a caller's later change cannot alter the record.
	if c.Deploy.Auths != nil {
		c.Deploy.Auths = maps.Clone(c.Deploy.Auths)
	}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	if f.Started != nil && c.Op != "info" && c.Op != "remove-files" {
		select {
		case f.Started <- c:
		default:
		}
	}
}

// Info implements stacks.Runner.
func (f *FakeRunner) Info(context.Context) (stacks.Info, error) {
	f.record(Call{Op: "info"})
	if err := f.Errs["info"]; err != nil {
		return stacks.Info{}, err
	}
	if f.InfoResult != nil {
		return *f.InfoResult, nil
	}
	return stacks.Info{Enabled: true, Dir: stacks.DefaultDir, ComposeVersion: "2.40.0"}, nil
}

// Deploy implements stacks.Runner.
func (f *FakeRunner) Deploy(ctx context.Context, name string, r stacks.DeployRequest, out stacks.LineWriter) error {
	f.record(Call{Op: "deploy", Name: name, Deploy: r})
	var action func() error
	if f.OnDeploy != nil {
		action = func() error { return f.OnDeploy(ctx, name, r) }
	}
	return f.runWith(ctx, out, action, "deploy")
}

// Act implements stacks.Runner.
func (f *FakeRunner) Act(ctx context.Context, name string, r stacks.ActRequest, out stacks.LineWriter) error {
	f.record(Call{Op: "act", Name: name, Act: r})
	return f.run(ctx, out, "act", "act:"+string(r.Action))
}

// RemoveFiles implements stacks.Runner.
func (f *FakeRunner) RemoveFiles(_ context.Context, name string) ([]string, error) {
	f.record(Call{Op: "remove-files", Name: name})
	if err := f.Errs["remove-files"]; err != nil {
		return nil, err
	}
	return append([]string(nil), f.Kept...), nil
}

func (f *FakeRunner) run(ctx context.Context, out stacks.LineWriter, keys ...string) error {
	return f.runWith(ctx, out, nil, keys...)
}

// runWith is run with an action between the gate and the scripted errors.
func (f *FakeRunner) runWith(ctx context.Context, out stacks.LineWriter, action func() error, keys ...string) error {
	// Like a real runner, a failing writer does not stop the operation
	// (only ctx does): later lines are dropped.
	for _, l := range f.Lines {
		if out.WriteLine(l) != nil {
			break
		}
	}
	if f.Gate != nil {
		select {
		case <-f.Gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if action != nil {
		if err := action(); err != nil {
			return err
		}
	}
	for _, k := range keys {
		if err := f.Errs[k]; err != nil {
			return err
		}
	}
	return nil
}
