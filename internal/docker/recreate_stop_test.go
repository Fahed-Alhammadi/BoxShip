package docker_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// lateStop is an engine whose stop call fails (a lost connection) and whose
// stop takes effect after a few more inspects, or never answers again.
type lateStop struct {
	*dockertest.FakeAPI
	after   int32 // inspects of the running container before it is stopped; -1 = never
	dead    bool  // the connection does not come back
	stopped atomic.Bool
	seen    atomic.Int32
}

func (l *lateStop) ContainerAction(ctx context.Context, id string, a docker.Action) error {
	if a == docker.Stop {
		l.stopped.Store(true)
		return errors.New("the tunnel closed")
	}
	if l.dead && l.stopped.Load() {
		return errors.New("host is not connected")
	}
	return l.FakeAPI.ContainerAction(ctx, id, a)
}

func (l *lateStop) InspectContainer(ctx context.Context, id string) (docker.ContainerDetails, error) {
	if l.stopped.Load() {
		if l.dead {
			return docker.ContainerDetails{}, errors.New("host is not connected")
		}
		if l.seen.Add(1) == l.after {
			if err := l.FakeAPI.ContainerAction(ctx, id, docker.Stop); err != nil {
				return docker.ContainerDetails{}, err
			}
		}
	}
	return l.FakeAPI.InspectContainer(ctx, id)
}

func recreateLateStop(t *testing.T, l *lateStop, state string) error {
	t.Helper()
	l.FakeAPI = newRecreateFake(t, state, nil)
	spec := currentSpec(t, l.FakeAPI)
	_, _, err := docker.Recreate(context.Background(), l, "web", spec, docker.RecreateOptions{})
	if err == nil {
		t.Fatal("no error")
	}
	return err
}

// The stop call failed, but the engine stops the container a moment later:
// it must run again before the job says it was restored.
func TestRecreateStopTakesEffectLater(t *testing.T) {
	defer docker.SetStopSettle(-9*time.Second, time.Minute, 5*time.Millisecond)()
	for _, state := range []string{"running", "paused"} {
		t.Run(state, func(t *testing.T) {
			l := &lateStop{after: 4}
			err := recreateLateStop(t, l, state)
			if l.seen.Load() < 4 {
				t.Fatalf("gave up after %d looks: %v", l.seen.Load(), err)
			}
			wantRestored(t, l.FakeAPI, err, state)
		})
	}
}

// The stop call failed and the engine cannot be asked: nobody knows whether
// the container runs, so the error must not say it was restored.
func TestRecreateStopStateUnknown(t *testing.T) {
	defer docker.SetStopSettle(-10*time.Second+50*time.Millisecond, time.Minute, 5*time.Millisecond)()
	err := recreateLateStop(t, &lateStop{dead: true}, "running")
	var re *docker.RecreateError
	if !errors.As(err, &re) || re.RestoreErr == nil || re.KeptAs != "web" {
		t.Fatalf("err %#v", err)
	}
	if s := err.Error(); strings.Contains(s, "restored") || !strings.Contains(s, "not known whether the old container still runs") || !strings.Contains(s, "check web") {
		t.Fatalf("text %q", s)
	}
}

// A container that may take longer to stop than anybody waits: still
// running at the end proves nothing.
func TestRecreateStopMayStillRun(t *testing.T) {
	defer docker.SetStopSettle(5*time.Second, 50*time.Millisecond, 5*time.Millisecond)()
	err := recreateLateStop(t, &lateStop{after: -1}, "running")
	var re *docker.RecreateError
	if !errors.As(err, &re) || re.RestoreErr == nil || !strings.Contains(err.Error(), "may still be stopping") {
		t.Fatalf("err %v", err)
	}
}
