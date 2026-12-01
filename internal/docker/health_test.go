package docker_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

var healthCmd = []string{"boxship", "healthcheck"}

func TestWaitHealthy(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct {
		name     string
		behavior *dockertest.Behavior
		health   string // static health without a behaviour
		state    string
		exec     []int // scripted ExecRun codes (Exec mode)
		opts     docker.WaitOptions
		wantErr  string // "" = healthy
	}{
		{name: "healthy after starting", behavior: &dockertest.Behavior{Health: []string{"starting", "starting", "healthy"}},
			opts: docker.WaitOptions{Timeout: 2 * time.Second, Poll: ms}},
		{name: "unhealthy", behavior: &dockertest.Behavior{Health: []string{"starting", "unhealthy"}},
			opts: docker.WaitOptions{Timeout: 2 * time.Second, Poll: ms}, wantErr: "unhealthy"},
		{name: "exits", behavior: &dockertest.Behavior{ExitAfter: 2, ExitCode: 3},
			opts: docker.WaitOptions{Timeout: 2 * time.Second, Stable: time.Second, Poll: ms}, wantErr: "stopped (exit code 3)"},
		{name: "restart count grows", behavior: &dockertest.Behavior{RestartAfter: 2},
			opts: docker.WaitOptions{Timeout: 2 * time.Second, Stable: time.Second, Poll: ms}, wantErr: "restarting"},
		{name: "already restarting", state: "restarting",
			opts: docker.WaitOptions{Timeout: 2 * time.Second, Poll: ms}, wantErr: "restarting"},
		{name: "no health check and stable", opts: docker.WaitOptions{Timeout: 2 * time.Second, Stable: 20 * ms, Poll: ms}},
		{name: "no health check, stable 0", opts: docker.WaitOptions{Timeout: 2 * time.Second, Poll: time.Hour}},
		{name: "starting forever times out", health: "starting",
			opts: docker.WaitOptions{Timeout: 30 * ms, Poll: ms}, wantErr: "not healthy within"},
		{name: "never started times out", state: "created",
			opts: docker.WaitOptions{Timeout: 30 * ms, Poll: ms}, wantErr: "did not start"},
		{name: "exec three in a row", exec: []int{0, 1, 0, 0, 0},
			opts: docker.WaitOptions{Timeout: 2 * time.Second, Poll: ms, Exec: healthCmd, ExecOK: 3}},
		{name: "exec never succeeds", exec: []int{1},
			opts: docker.WaitOptions{Timeout: 40 * ms, Poll: ms, Exec: healthCmd, ExecOK: 3}, wantErr: "exited with code 1"},
		{name: "exec but engine unhealthy", health: "unhealthy", exec: []int{0},
			opts: docker.WaitOptions{Timeout: 2 * time.Second, Poll: ms, Exec: healthCmd, ExecOK: 3}, wantErr: "unhealthy"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &dockertest.FakeAPI{}
			img := f.AddImage(dockertest.Image{RepoTags: []string{"app:1"}})
			state := c.state
			if state == "" {
				state = "created"
			}
			id := f.AddContainer(dockertest.Container{Name: "app", Image: "app:1", ImageID: img, State: state, Health: c.health})
			if c.behavior != nil {
				f.Behaviors = map[string]dockertest.Behavior{img: *c.behavior}
			}
			if c.exec != nil {
				f.ExecResults = map[string][]int{"app boxship healthcheck": c.exec}
			}
			if c.state == "" {
				if err := f.ContainerAction(context.Background(), id, docker.Start); err != nil {
					t.Fatal(err)
				}
			}
			err := docker.WaitHealthy(context.Background(), f, id, c.opts)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("got %v", err)
				}
				return
			}
			var ue *docker.UnhealthyError
			if !errors.As(err, &ue) || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("got %v, want UnhealthyError with %q", err, c.wantErr)
			}
		})
	}
}

func TestWaitHealthyExecCount(t *testing.T) {
	f := &dockertest.FakeAPI{}
	id := f.AddContainer(dockertest.Container{Name: "app", Image: "app:1"})
	f.ExecResults = map[string][]int{"app boxship healthcheck": {0, 1, 0, 0, 0}}
	if err := docker.WaitHealthy(context.Background(), f, id, docker.WaitOptions{
		Timeout: time.Second, Poll: time.Millisecond, Exec: healthCmd, ExecOK: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.ExecRuns()); n != 5 {
		t.Fatalf("%d exec runs, want 5 (a failure resets the count)", n)
	}
}

func TestWaitHealthyContextAndGone(t *testing.T) {
	f := &dockertest.FakeAPI{}
	id := f.AddContainer(dockertest.Container{Name: "app", Image: "app:1", Health: "starting"})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := docker.WaitHealthy(ctx, f, id, docker.WaitOptions{Timeout: time.Minute, Poll: time.Millisecond}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ctx end: %v", err)
	}
	var ue *docker.UnhealthyError
	if err := docker.WaitHealthy(context.Background(), f, strings.Repeat("0", 64), docker.WaitOptions{Timeout: time.Second}); !errors.As(err, &ue) {
		t.Fatalf("gone: %v", err)
	}
}
