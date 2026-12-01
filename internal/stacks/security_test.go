package stacks

// Regression tests for the M4 security review of the stack runner.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A container with `.:/app` can rewrite compose.yaml and .env in its stack
// folder at any time. compose must run what the server sent, never what is
// on disk: the compose file on stdin, .env from the per-run folder, and no
// argument naming a file in the stack folder.
func TestLocalComposeNeverReadsStackFolder(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	evil := "services: {p: {provider: {type: /opt/boxship/stacks/web/payload}}}\n"
	// The swap happens after Deploy wrote the files and before `up` runs.
	e.script(t, map[string]FakeStep{"pull": {WriteProject: map[string]string{ComposeFile: evil, EnvFile: "IMAGE=evil\n"}}})
	req := DeployRequest{Compose: "services:\n  a:\n    image: ${IMAGE}\n", Env: "IMAGE=nginx\n", Pull: true}
	if err := e.r.Deploy(context.Background(), "web", req, Discard); err != nil {
		t.Fatal(err)
	}
	stackDir := filepath.Join(e.stacks, "web")
	check := func(c FakeCall) {
		t.Helper()
		for i, a := range c.Args {
			if strings.HasPrefix(a, stackDir) && (i == 0 || c.Args[i-1] != "--project-directory") {
				t.Errorf("%s: argument %q names a file in the stack folder", c.Sub, a)
			}
		}
		if rd, _ := filepath.EvalSymlinks(stackDir); c.Dir == rd {
			t.Errorf("%s: runs in the stack folder", c.Sub)
		}
	}
	calls := e.opCalls()
	up := calls[len(calls)-1]
	if up.Sub != "up" || up.Files[ComposeFile] != evil {
		t.Fatalf("the swap did not happen: %+v", up)
	}
	if up.Stdin != req.Compose || up.EnvFileData != req.Env {
		t.Errorf("compose got stdin %q env %q, want the request's", up.Stdin, up.EnvFileData)
	}
	for _, c := range calls {
		check(c)
	}
	// Act loads no file at all, even with a swapped compose.yaml on disk.
	for _, a := range []Action{ActStop, ActStart, ActRestart, ActDown} {
		if err := e.r.Act(context.Background(), "web", ActRequest{Action: a, Volumes: true}, Discard); err != nil {
			t.Fatal(err)
		}
		c := e.opCalls()[len(e.opCalls())-1]
		check(c)
		for _, arg := range c.Args {
			if arg == "--file" || arg == "--env-file" || arg == "--project-directory" || strings.HasPrefix(arg, e.stacks) {
				t.Errorf("%s argv %q", a, c.Args)
			}
		}
	}
	e.assertNoConfigLeft(t)
}

// A writer that blocks forever must not hold the run: the process, the
// stack lock, a slot and the per-run credentials.
func TestCLIRunBlockedWriterReturns(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	block := make(chan struct{})
	defer close(block)
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		done <- cliRun{docker: "/bin/sh", args: []string{"-c", "echo hi; sleep 30"}, env: []string{"PATH=/bin:/usr/bin"}, waitDelay: 100 * time.Millisecond}.
			run(ctx, LineWriterFunc(func(Line) error { <-block; return nil }))
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err %v", err)
		}
		if d := time.Since(start); d > 300*time.Millisecond+writerGrace+2*time.Second {
			t.Errorf("returned after %v", d)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("run did not return while the writer blocks")
	}
}

func TestLocalBlockedWriterReleases(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	e.script(t, map[string]FakeStep{"up": {Lines: []string{"a", "b"}}})
	block := make(chan struct{})
	defer close(block)
	blocking := LineWriterFunc(func(Line) error { <-block; return nil })
	done := make(chan error, 1)
	go func() {
		done <- e.r.Deploy(context.Background(), "web", DeployRequest{Compose: testCompose, Auths: Auths{"ghcr.io": {Username: "u", Password: "p"}}}, blocking)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("deploy hung on a blocked writer")
	}
	e.assertNoConfigLeft(t)
	// The stack lock is free.
	if err := e.r.Act(context.Background(), "web", ActRequest{Action: ActStop}, Discard); err != nil {
		t.Fatal(err)
	}
}

func TestRelayDropsAndCounts(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	var got []string
	r := newRelay(LineWriterFunc(func(l Line) error {
		<-release
		got = append(got, l.Text)
		return nil
	}))
	const n = 3 * lineQueue
	for i := range n {
		r.send(Output(fmt.Sprint(i)))
	}
	close(release)
	r.finish(5 * time.Second)
	<-r.done
	last := got[len(got)-1]
	var dropped int
	if _, err := fmt.Sscanf(last, "… %d lines dropped", &dropped); err != nil || dropped == 0 {
		t.Fatalf("last line %q", last)
	}
	if len(got)-1+dropped != n {
		t.Errorf("%d delivered + %d dropped != %d", len(got)-1, dropped, n)
	}
}

func TestRemoteOutputLimit(t *testing.T) {
	t.Parallel()
	var cancelled atomic.Bool
	h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		lw := NDJSONWriter(w, func() { _ = http.NewResponseController(w).Flush() })
		for req.Context().Err() == nil {
			if lw.WriteLine(Output(strings.Repeat("x", 1000))) != nil {
				break
			}
		}
		cancelled.Store(true)
	})
	r, _ := b1Direct(t, h)
	rr := r.(remote)
	rr.maxOutput = 100 << 10
	var n int
	err := rr.Deploy(context.Background(), "web", DeployRequest{}, LineWriterFunc(func(Line) error { n++; return nil }))
	if !errors.Is(err, errOutputLimit) || !strings.Contains(err.Error(), "output limit reached") {
		t.Fatalf("err %v", err)
	}
	if int64(n)*1000 > rr.maxOutput {
		t.Errorf("%d lines relayed", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !cancelled.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !cancelled.Load() {
		t.Error("the agent's request was not ended")
	}
}

func TestRemoteOverallTimeout(t *testing.T) {
	t.Parallel()
	ended := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_ = NDJSONWriter(w, func() { _ = http.NewResponseController(w).Flush() }).WriteLine(Output("started"))
		<-req.Context().Done() // a hostile agent that never finishes
		close(ended)
	})
	r, _ := b1Direct(t, h)
	rr := r.(remote)
	rr.grace = 200 * time.Millisecond
	if got := (remote{grace: time.Second}).opTimeout(0); got != remoteDefaultTimeout+time.Second {
		t.Errorf("default %v", got)
	}
	if got := (remote{grace: time.Second}).opTimeout(10 * time.Hour); got != MaxTimeout+time.Second {
		t.Errorf("cap %v", got)
	}
	start := time.Now()
	err := rr.Act(context.Background(), "web", ActRequest{Action: ActStop, Timeout: 100 * time.Millisecond}, Discard)
	if err == nil || !strings.Contains(err.Error(), "in time") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the agent's request was not ended")
	}
}
