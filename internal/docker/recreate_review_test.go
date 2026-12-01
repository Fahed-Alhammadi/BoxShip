package docker_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// Regression tests for the review of the recreate work.

func TestRecreateKeepsPrimaryMacAddress(t *testing.T) {
	mac := network.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x42}
	f := newRecreateFake(t, "running", func(r *docker.CreateRequest, _ *dockertest.Container) {
		r.Networking.EndpointsConfig["front"].MacAddress = mac
	})
	if _, _, err := docker.Recreate(context.Background(), f, "web", currentSpec(t, f), docker.RecreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := only(t, f).Req.Networking.EndpointsConfig["front"].MacAddress.String(); got != mac.String() {
		t.Fatalf("mac %q", got)
	}
}

func TestCurrentRequestPrimaryNetworkByID(t *testing.T) {
	f := newRecreateFake(t, "running", func(r *docker.CreateRequest, _ *dockertest.Container) {
		r.Networking.EndpointsConfig["front"].NetworkID = strings.Repeat("f0", 32)
		r.Host.NetworkMode = container.NetworkMode(strings.Repeat("f0", 6)) // a short network ID
	})
	spec := currentSpec(t, f)
	if spec.Network != "front" || !slices.Equal(spec.Aliases, []string{"www"}) {
		t.Fatalf("network %q aliases %v", spec.Network, spec.Aliases)
	}
	if _, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{}); err != nil {
		t.Fatal(err)
	}
	c := only(t, f)
	conns := f.EndpointConnects()
	if c.Req.Host.NetworkMode != "front" || len(conns) != 1 || conns[0].Network != "back" {
		t.Fatalf("mode %q connects %+v", c.Req.Host.NetworkMode, conns)
	}
}

func TestRecreatePausedComesBackPaused(t *testing.T) {
	f := newRecreateFake(t, "paused", nil)
	newID, _, err := docker.Recreate(context.Background(), f, "web", currentSpec(t, f), docker.RecreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	calls := lifecycle(f)
	if calls[0] != "action "+oldID+" unpause" || calls[1] != "action "+oldID+" stop" || !slices.Contains(calls, "action "+newID+" pause") {
		t.Fatalf("calls %v", calls)
	}
	if c := only(t, f); c.State != "paused" {
		t.Fatalf("state %s", c.State)
	}
}

// withImageDefaults adds image app:1 with its own config and a container
// "app" whose Config is that merged with the user's own values, the way
// the engine reports it.
func withImageDefaults(f *dockertest.FakeAPI) {
	p80 := network.MustParsePort("80/tcp")
	img := f.AddImage(dockertest.Image{RepoTags: []string{"app:1"}})
	f.AddImage(dockertest.Image{RepoTags: []string{"app:2"}})
	hc := &container.HealthConfig{Test: []string{"CMD", "true"}}
	f.ImageConfigs = map[string]*container.Config{img: {
		Env: []string{"PATH=/usr/bin", "APP_VERSION=1"}, Cmd: []string{"serve"}, Entrypoint: []string{"/entry"},
		WorkingDir: "/app", User: "app", Labels: map[string]string{"org.opencontainers.image.version": "1"},
		ExposedPorts: network.PortSet{p80: {}}, Volumes: map[string]struct{}{"/data": {}}, Healthcheck: hc,
	}}
	f.AddContainer(dockertest.Container{
		ID: oldID, Name: "app", Image: "app:1", ImageID: img, State: "running",
		Mounts: []docker.MountPoint{{Type: "volume", Name: strings.Repeat("d3", 32), Destination: "/data", RW: true}},
		Req: docker.CreateRequest{
			Config: &container.Config{
				Image: "app:1", Env: []string{"PATH=/usr/bin", "APP_VERSION=1", "MINE=x"}, Cmd: []string{"serve"},
				Entrypoint: []string{"/entry"}, WorkingDir: "/app", User: "app",
				Labels:       map[string]string{"org.opencontainers.image.version": "1", "mine": "y"},
				ExposedPorts: network.PortSet{p80: {}}, Volumes: map[string]struct{}{"/data": {}}, Healthcheck: hc,
			},
			Host: &container.HostConfig{},
		},
	})
}

func TestImageDefaultsAreNotFrozen(t *testing.T) {
	f := &dockertest.FakeAPI{}
	withImageDefaults(f)
	req, _, err := docker.CurrentRequest(context.Background(), f, "app")
	if err != nil {
		t.Fatal(err)
	}
	spec := docker.SpecOf(req)
	if !slices.Equal(spec.Env, []string{"MINE=x"}) || spec.Cmd != nil || spec.Entrypoint != nil || spec.WorkingDir != "" ||
		spec.User != "" || len(spec.Labels) != 1 || spec.Labels["mine"] != "y" {
		t.Fatalf("form shows image defaults: %+v", spec)
	}
	if req.Config.Healthcheck != nil || req.Config.ExposedPorts != nil || req.Config.Volumes != nil {
		t.Fatalf("carried over: %+v", req.Config)
	}
	// The anonymous volume from the image's VOLUME is still pinned.
	if len(spec.Mounts) != 1 || spec.Mounts[0].Source != strings.Repeat("d3", 32) {
		t.Fatalf("mounts %+v", spec.Mounts)
	}
	spec.Image = "app:2"
	if _, _, err := docker.Recreate(context.Background(), f, "app", spec, docker.RecreateOptions{}); err != nil {
		t.Fatal(err)
	}
	c := only(t, f).Req.Config
	if !slices.Equal(c.Env, []string{"MINE=x"}) || c.Cmd != nil || c.Entrypoint != nil || c.Labels["org.opencontainers.image.version"] != "" {
		t.Fatalf("new container froze the old image's defaults: %+v", c)
	}
}

func TestImageDefaultsCustomEntrypointKeepsCmd(t *testing.T) {
	f := &dockertest.FakeAPI{}
	img := f.AddImage(dockertest.Image{RepoTags: []string{"app:1"}})
	f.ImageConfigs = map[string]*container.Config{img: {Cmd: []string{"serve"}, Entrypoint: []string{"/entry"}}}
	f.AddContainer(dockertest.Container{ID: oldID, Name: "app", Image: "app:1", ImageID: img, Req: docker.CreateRequest{
		Config: &container.Config{Image: "app:1", Cmd: []string{"serve"}, Entrypoint: []string{"/other"}}, Host: &container.HostConfig{},
	}})
	req, _, err := docker.CurrentRequest(context.Background(), f, "app")
	if err != nil {
		t.Fatal(err)
	}
	// With a custom entrypoint the engine ignores the image's CMD, so an
	// equal CMD was set on purpose and must stay.
	if !slices.Equal(req.Config.Cmd, []string{"serve"}) || !slices.Equal(req.Config.Entrypoint, []string{"/other"}) {
		t.Fatalf("cmd %v entrypoint %v", req.Config.Cmd, req.Config.Entrypoint)
	}
}

func TestImageDefaultsImageGone(t *testing.T) {
	f := &dockertest.FakeAPI{}
	withImageDefaults(f)
	f.Errs = map[string]error{"ImageConfig": docker.NewError(docker.ErrNotFound, "No such image")}
	req, _, err := docker.CurrentRequest(context.Background(), f, "app")
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Config.Env) != 3 || req.Config.Cmd == nil {
		t.Fatalf("fallback should keep everything: %+v", req.Config)
	}
}

func TestRecreateDependants(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	add := func(name string, h container.HostConfig) {
		f.AddContainer(dockertest.Container{Name: name, Image: "nginx:1.26", Req: docker.CreateRequest{
			Config: &container.Config{Image: "nginx:1.26"}, Host: &h}})
	}
	add("sidecar", container.HostConfig{NetworkMode: "container:web"})
	add("backup", container.HostConfig{VolumesFrom: []string{oldID[:12] + ":ro"}})
	add("legacy", container.HostConfig{Links: []string{"/web:/legacy/web"}})
	add("unrelated", container.HostConfig{NetworkMode: "container:other"})
	spec := currentSpec(t, f)
	_, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{})
	var dep *docker.DependantsError
	if !errors.As(err, &dep) || !errors.Is(err, docker.ErrConflict) || !slices.Equal(dep.Names, []string{"backup", "legacy", "sidecar"}) {
		t.Fatalf("err %v", err)
	}
	if calls := lifecycle(f); len(calls) != 0 {
		t.Fatalf("calls %v", calls)
	}
	_, warnings, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{Force: true})
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "backup, legacy, sidecar") {
		t.Fatalf("err %v warnings %v", err, warnings)
	}
}
