package stackstest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

func TestFakeRunner(t *testing.T) {
	ctx := context.Background()
	f := &FakeRunner{
		Lines:   []stacks.Line{stacks.Output("a"), stacks.Output("b")},
		Errs:    map[string]error{"act:down": errors.New("down failed")},
		Kept:    []string{"data"},
		Started: make(chan Call, 4),
	}
	var got []string
	out := stacks.LineWriterFunc(func(l stacks.Line) error { got = append(got, l.Text); return nil })
	auths := stacks.Auths{"ghcr.io": {Username: "u", Password: "p"}}
	if err := f.Deploy(ctx, "web", stacks.DeployRequest{Compose: "x", Auths: auths, Pull: true}, out); err != nil {
		t.Fatal(err)
	}
	auths["ghcr.io"] = stacks.Auth{Username: "changed"}
	if err := f.Act(ctx, "web", stacks.ActRequest{Action: stacks.ActDown, Volumes: true}, stacks.Discard); err == nil || err.Error() != "down failed" {
		t.Fatalf("act: %v", err)
	}
	if kept, err := f.RemoveFiles(ctx, "web"); err != nil || len(kept) != 1 {
		t.Fatalf("remove %v %v", kept, err)
	}
	if info, _ := f.Info(ctx); !info.Enabled || info.Dir != stacks.DefaultDir {
		t.Fatalf("info %+v", info)
	}
	d := f.CallsOf("deploy")
	if len(d) != 1 || d[0].Name != "web" || !d[0].Deploy.Pull || d[0].Deploy.Auths["ghcr.io"].Username != "u" {
		t.Fatalf("deploy calls %+v", d)
	}
	if len(got) != 2 || len(f.Calls()) != 4 || len(f.Started) != 2 {
		t.Fatalf("lines %v calls %d started %d", got, len(f.Calls()), len(f.Started))
	}

	// Gate holds an operation until it opens or the context ends; a
	// failing writer does not stop it.
	f = &FakeRunner{Gate: make(chan struct{}), Lines: []stacks.Line{stacks.Output("x")}}
	broken := stacks.LineWriterFunc(func(stacks.Line) error { return errors.New("gone") })
	done := make(chan error, 1)
	go func() { done <- f.Deploy(ctx, "web", stacks.DeployRequest{}, broken) }()
	select {
	case <-done:
		t.Fatal("deploy did not wait for the gate")
	case <-time.After(20 * time.Millisecond):
	}
	close(f.Gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithCancel(ctx)
	f.Gate = make(chan struct{})
	cancel()
	if err := f.Act(cctx, "web", stacks.ActRequest{Action: stacks.ActStop}, stacks.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled act: %v", err)
	}
}
