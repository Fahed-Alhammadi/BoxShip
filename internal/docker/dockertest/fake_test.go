package dockertest

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

func TestFakeContainerLifecycle(t *testing.T) {
	ctx := context.Background()
	f := &FakeAPI{}
	f.AddImage(Image{RepoTags: []string{"busybox:latest"}})
	id, _, err := f.CreateContainer(ctx, docker.CreateRequest{Name: "web", Config: &container.Config{Image: "busybox"}})
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := f.Container("web"); !ok || c.ID != id || c.State != "created" {
		t.Fatalf("created %+v %v", c, ok)
	}
	if _, _, err := f.CreateContainer(ctx, docker.CreateRequest{Name: "web", Config: &container.Config{Image: "busybox"}}); !errors.Is(err, docker.ErrConflict) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, _, err := f.CreateContainer(ctx, docker.CreateRequest{Config: &container.Config{Image: "nginx"}}); !errors.Is(err, docker.ErrNotFound) {
		t.Fatalf("missing image: %v", err)
	}
	if err := f.ContainerAction(ctx, id[:12], docker.Start); err != nil {
		t.Fatal(err)
	}
	if err := f.RemoveContainer(ctx, "web", false, false); !errors.Is(err, docker.ErrConflict) {
		t.Fatalf("remove running without force: %v", err)
	}
	if err := f.RenameContainer(ctx, id, "web2"); err != nil {
		t.Fatal(err)
	}
	d, err := f.InspectContainer(ctx, "web2")
	if err != nil || d.Summary.ID != id || len(d.Raw) == 0 {
		t.Fatalf("inspect %+v %v", d, err)
	}
	if err := f.RemoveContainer(ctx, "web2", true, false); err != nil {
		t.Fatal(err)
	}
	if err := f.ContainerAction(ctx, id, docker.Stop); errors.Is(err, docker.ErrNotFound) {
		// strict only while stateful containers exist; none left now
		t.Fatalf("lenient mode expected, got %v", err)
	}
}

func TestFakeErrorInjection(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	f := &FakeAPI{Errs: map[string]error{"ContainerAction:start": boom}, FailNth: map[string]int{"Info": 2}}
	if err := f.ContainerAction(ctx, "x", docker.Stop); err != nil {
		t.Fatal(err)
	}
	if err := f.ContainerAction(ctx, "x", docker.Start); err != boom {
		t.Fatalf("start: %v", err)
	}
	if _, err := f.Info(ctx); err != nil {
		t.Fatal("first Info failed")
	}
	if _, err := f.Info(ctx); err == nil {
		t.Fatal("second Info did not fail")
	}
	if _, err := f.Info(ctx); err != nil {
		t.Fatal("third Info failed")
	}
	if f.Calls("Info") != 3 {
		t.Fatalf("calls %d", f.Calls("Info"))
	}
}

func TestFakePullAddsImage(t *testing.T) {
	ctx := context.Background()
	f := &FakeAPI{}
	f.PullLines = []string{`{"status":"Pulling"}`, `{"status":"Done"}`}
	rc, err := f.PullImage(ctx, "alpine", docker.PullOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	if string(b) != "{\"status\":\"Pulling\"}\n{\"status\":\"Done\"}\n" {
		t.Fatalf("stream %q", b)
	}
	if _, _, err := f.CreateContainer(ctx, docker.CreateRequest{Config: &container.Config{Image: "alpine:latest"}}); err != nil {
		t.Fatalf("create after pull: %v", err)
	}
	if !slices.Contains(f.Recorded(), "pull alpine auth=false") {
		t.Fatalf("calls %v", f.Recorded())
	}
}

func TestFakeConnectNetwork(t *testing.T) {
	ctx := context.Background()
	f := &FakeAPI{}
	id := f.AddContainer(Container{Name: "web"})
	if err := f.ConnectNetwork(ctx, "backend", docker.NetworkConnect{Container: "web", Aliases: []string{"api"}, IPv4: "10.0.0.5"}); err != nil {
		t.Fatal(err)
	}
	if err := f.ConnectNetwork(ctx, "backend", docker.NetworkConnect{Container: "nope"}); !errors.Is(err, docker.ErrNotFound) {
		t.Fatalf("unknown container: %v", err)
	}
	got := f.Connects()
	if len(got) != 1 || got[0].Network != "backend" || got[0].Container != "web" || got[0].IPv4 != "10.0.0.5" {
		t.Fatalf("connects %+v", got)
	}
	if err := f.DisconnectNetwork(ctx, "backend", id, true); err != nil {
		t.Fatal(err)
	}
}
