package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

// TestRedeployStackForUpdates calls redeployStack the way image updates
// (Milestone 6, B2) do: outside a request, without pull, under a lock
// taken with tryLockStack. The HTTP deploy path is covered, unchanged, by
// TestStackDeploy and the other stack tests, which now run through it.
func TestRedeployStackForUpdates(t *testing.T) {
	var deps Deps
	e := b2sNewEnv(t, nil, "", func(d *Deps) { deps = *d })
	e.runner.Lines = []stacks.Line{stacks.Output("Container web-web-1 Recreated")}
	e.create(t, "web", b2sCompose, "GREETING=hi\n")
	svc, _ := settings.New(context.Background(), nil, nil)
	deps.Settings = svc
	deps.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	s := &server{Deps: deps}

	ctx := context.Background()
	h, api, err := s.Hosts.Get(ctx, hosts.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	row := b2sMustRow(t, e.st, "web")
	admin, err := e.st.UserByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	runner, info := s.runnerInfo(ctx, h)
	if !info.Enabled {
		t.Fatalf("runner %+v", info)
	}
	release, ok := s.tryLockStack(h.ID, row.Name)
	if !ok {
		t.Fatal("lock")
	}
	if _, again := s.tryLockStack(h.ID, row.Name); again {
		t.Fatal("lock taken twice")
	}
	var got []stacks.Line
	out := stacks.LineWriterFunc(func(l stacks.Line) error { got = append(got, l); return nil })
	op := stackOp{h: h, api: api, row: row, runner: runner, info: info, release: release}
	if err := s.redeployStack(ctx, op, admin, false, out); err != nil {
		t.Fatal(err)
	}
	release()
	calls := e.runner.CallsOf("deploy")
	if len(calls) != 1 || calls[0].Deploy.Pull || calls[0].Deploy.Env != "GREETING=hi\n" {
		t.Fatalf("deploy calls %+v", calls)
	}
	if len(got) != 1 || got[0].Text != "Container web-web-1 Recreated" {
		t.Fatalf("lines %+v (redeployStack writes no done line: its caller does)", got)
	}
	if row := b2sMustRow(t, e.st, "web"); row.DeployedHash == nil || row.LastError != "" {
		t.Fatalf("deploy not recorded: %+v", row)
	}

	// A failed deploy is returned and recorded with the end of the output.
	e.runner.Errs = map[string]error{"deploy": errors.New("exit status 1")}
	err = s.redeployStack(ctx, op, admin, false, stacks.Discard)
	var pe *stackPrepareError
	if err == nil || errors.As(err, &pe) {
		t.Fatalf("deploy error %v", err)
	}
	if row := b2sMustRow(t, e.st, "web"); row.LastError != "exit status 1\nContainer web-web-1 Recreated" {
		t.Fatalf("last error %q", row.LastError)
	}

	// A compose file that no longer validates is a prepare error (400), and
	// nothing runs.
	op.row.Compose = "services: [nope"
	err = s.redeployStack(ctx, op, admin, false, stacks.Discard)
	var se *StackError
	if !errors.As(err, &pe) || !errors.As(err, &se) || se.Status != http.StatusBadRequest {
		t.Fatalf("invalid compose: %v", err)
	}
	// The refusal alone says what is wrong (the Deploy button and update
	// jobs show only this text).
	op.row.Compose = "services:\n  web:\n    image: nginx\n    volumes: ['~/a:/a']\n"
	if err = s.redeployStack(ctx, op, admin, false, stacks.Discard); err == nil || !strings.Contains(err.Error(), "line 4") || !strings.Contains(err.Error(), "HOME=/home/you") {
		t.Fatalf("home folder: %v", err)
	}
	if n := len(e.runner.CallsOf("deploy")); n != 2 {
		t.Fatalf("%d deploys", n)
	}
}
