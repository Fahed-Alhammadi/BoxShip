package docker_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// Milestone 6: Recreate's Verify hook.

func TestRecreateVerifyFailsRollsBack(t *testing.T) {
	for _, state := range []string{"running", "paused"} {
		t.Run(state, func(t *testing.T) {
			f := newRecreateFake(t, state, nil)
			spec := currentSpec(t, f)
			spec.Image = "nginx:1.27"
			var verified string
			_, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{
				Verify: func(ctx context.Context, newID string) error {
					verified = newID
					// The old container still exists under its temporary name.
					old, ok := f.Container(oldID)
					if !ok || !strings.Contains(old.Name, "-bs-old-") {
						t.Errorf("old container during verify: %+v %v", old, ok)
					}
					c, _ := f.Container(newID)
					if c.State != "running" {
						t.Errorf("new container %s during verify", c.State)
					}
					return errors.New("the container's health check reports unhealthy")
				},
			})
			if verified == "" || verified == oldID {
				t.Fatalf("verify got %q", verified)
			}
			var re *docker.RecreateError
			if !errors.As(err, &re) || re.Step != "verify" {
				t.Fatalf("error %v, want step verify", err)
			}
			if !strings.Contains(err.Error(), "unhealthy") {
				t.Fatalf("message %q", err)
			}
			wantRestored(t, f, err, state)
			if _, ok := f.Container(verified); ok {
				t.Fatal("new container not removed")
			}
		})
	}
}

func TestRecreateVerifyNotCalledForStopped(t *testing.T) {
	for _, state := range []string{"exited", "created"} {
		f := newRecreateFake(t, state, nil)
		spec := currentSpec(t, f)
		spec.Image = "nginx:1.27"
		called := false
		newID, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{
			Verify: func(context.Context, string) error { called = true; return errors.New("no") },
		})
		if err != nil || called {
			t.Fatalf("%s: err %v, verify called %v", state, err, called)
		}
		if c := only(t, f); c.ID != newID {
			t.Fatalf("%s: new container %s", state, c.ID)
		}
	}
}

func TestRecreateVerifyOK(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	spec := currentSpec(t, f)
	spec.Image = "nginx:1.27"
	var during []string
	newID, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{
		Verify: func(_ context.Context, id string) error {
			during = lifecycle(f)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The old container is removed only after verify.
	if slices.ContainsFunc(during, func(c string) bool { return strings.HasPrefix(c, "remove "+oldID) }) {
		t.Fatalf("old container removed before verify: %v", during)
	}
	all := lifecycle(f)
	if all[len(all)-1] != "remove "+oldID+" force=true volumes=false" {
		t.Fatalf("calls %v", all)
	}
	if c := only(t, f); c.ID != newID || c.State != "running" || c.Name != "web" {
		t.Fatalf("container %+v", c)
	}
}

// TestRecreateVerifyWithWaitHealthy wires the real wait: a new image whose
// container turns unhealthy brings the old container back.
func TestRecreateVerifyWithWaitHealthy(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	newImg := f.AddImage(dockertest.Image{RepoTags: []string{"nginx:2"}})
	f.Behaviors = map[string]dockertest.Behavior{newImg: {Health: []string{"starting", "starting", "unhealthy"}}}
	spec := currentSpec(t, f)
	spec.Image = "nginx:2"
	_, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{
		Verify: func(ctx context.Context, id string) error {
			return docker.WaitHealthy(ctx, f, id, docker.WaitOptions{Timeout: 5 * time.Second, Poll: time.Millisecond})
		},
	})
	var ue *docker.UnhealthyError
	if !errors.As(err, &ue) {
		t.Fatalf("error %v, want UnhealthyError", err)
	}
	wantRestored(t, f, err, "running")
	if c := only(t, f); c.Image != "nginx:1.26" {
		t.Fatalf("old container runs %s", c.Image)
	}
}
