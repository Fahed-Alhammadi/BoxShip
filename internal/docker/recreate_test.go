package docker_test

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

var oldID = strings.Repeat("ab", 32)

// newRecreateFake holds one container "web" (nginx:1.26, on network
// "front" plus "back", hostname = short ID) in the given state.
func newRecreateFake(t *testing.T, state string, mutate func(*docker.CreateRequest, *dockertest.Container)) *dockertest.FakeAPI {
	t.Helper()
	f := &dockertest.FakeAPI{}
	f.AddImage(dockertest.Image{RepoTags: []string{"nginx:1.26", "nginx:1.27"}})
	req := docker.CreateRequest{
		Name: "web",
		Config: &container.Config{
			Image: "nginx:1.26", Hostname: oldID[:12], Env: []string{"A=1"},
			Healthcheck: &container.HealthConfig{Test: []string{"CMD", "true"}},
		},
		Host: &container.HostConfig{
			NetworkMode:   "front",
			RestartPolicy: container.RestartPolicy{Name: "unless-stopped"},
			LogConfig:     container.LogConfig{Type: "local", Config: map[string]string{"max-size": "5m"}},
			ExtraHosts:    []string{"db:10.0.0.9"},
			Sysctls:       map[string]string{"net.core.somaxconn": "1024"},
			Resources:     container.Resources{Ulimits: []*container.Ulimit{{Name: "nofile", Soft: 1, Hard: 2}}},
		},
		Networking: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
			"front": {Aliases: []string{oldID[:12], "www"}, NetworkID: "n1", EndpointID: "e1", IPAddress: netip.MustParseAddr("172.18.0.2")},
			"back": {
				Aliases: []string{oldID[:12], "web-back"},
				IPAMConfig: &network.EndpointIPAMConfig{
					IPv4Address: netip.MustParseAddr("172.20.0.9"), IPv6Address: netip.MustParseAddr("fd00::9"),
					LinkLocalIPs: []netip.Addr{netip.MustParseAddr("169.254.1.9")},
				},
				Links: []string{"db:db"}, DriverOpts: map[string]string{"o": "v"}, GwPriority: 10,
				MacAddress: network.HardwareAddr{0x02, 0x42, 0xac, 0x14, 0x00, 0x09},
				NetworkID:  "n2", EndpointID: "e2",
			},
		}},
	}
	c := dockertest.Container{ID: oldID, Name: "web", Image: "nginx:1.26", State: state}
	if mutate != nil {
		mutate(&req, &c)
	}
	c.Req = req
	f.AddContainer(c)
	return f
}

// currentSpec is what the edit form starts from.
func currentSpec(t *testing.T, f *dockertest.FakeAPI) docker.ContainerSpec {
	t.Helper()
	req, _, err := docker.CurrentRequest(context.Background(), f, "web")
	if err != nil {
		t.Fatal(err)
	}
	return docker.SpecOf(req)
}

// lifecycle returns the recorded calls that change state.
func lifecycle(f *dockertest.FakeAPI) []string {
	var out []string
	for _, c := range f.Recorded() {
		for _, p := range []string{"action ", "rename ", "create ", "remove ", "connect", "pull "} {
			if strings.HasPrefix(c, p) {
				out = append(out, c)
			}
		}
	}
	return out
}

func only(t *testing.T, f *dockertest.FakeAPI) dockertest.Container {
	t.Helper()
	ids := f.ContainerIDs()
	if len(ids) != 1 {
		t.Fatalf("containers %v, want exactly one", ids)
	}
	c, _ := f.Container(ids[0])
	return c
}

func wantRestored(t *testing.T, f *dockertest.FakeAPI, err error, state string) {
	t.Helper()
	var re *docker.RecreateError
	if !errors.As(err, &re) || re.RestoreErr != nil || !strings.Contains(err.Error(), "the old container was restored") {
		t.Fatalf("error %v, want a restored RecreateError", err)
	}
	c := only(t, f)
	if c.ID != oldID || c.Name != "web" || c.State != state {
		t.Fatalf("old container %s %q %s, want web %s", c.ID[:12], c.Name, c.State, state)
	}
	for _, call := range f.Recorded() {
		if strings.Contains(call, "volumes=true") {
			t.Fatalf("volumes removed: %v", f.Recorded())
		}
	}
}

func TestRecreateHappyPath(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	spec := currentSpec(t, f)
	spec.Image = "nginx:1.27"
	newID, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	calls := lifecycle(f)
	if len(calls) != 6 {
		t.Fatalf("calls %v", calls)
	}
	if calls[0] != "action "+oldID+" stop" || !strings.HasPrefix(calls[1], "rename "+oldID+" web-bs-old-") ||
		calls[2] != "create web" || !strings.HasPrefix(calls[3], "connect-endpoint back "+newID) ||
		calls[4] != "action "+newID+" start" || calls[5] != "remove "+oldID+" force=true volumes=false" {
		t.Fatalf("calls %v", calls)
	}
	c := only(t, f)
	if c.ID != newID || c.Name != "web" || c.State != "running" || c.Image != "nginx:1.27" {
		t.Fatalf("new container %+v", c)
	}
	if c.Req.Config.Hostname != "" {
		t.Fatalf("hostname %q kept from the old container", c.Req.Config.Hostname)
	}
}

func TestRecreateKeepsUnmodelledSettings(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	spec := currentSpec(t, f)
	spec.Env = append(spec.Env, "B=2")
	if _, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{}); err != nil {
		t.Fatal(err)
	}
	r := only(t, f).Req
	if r.Config.Healthcheck == nil || r.Host.LogConfig.Config["max-size"] != "5m" || !slices.Equal(r.Host.ExtraHosts, []string{"db:10.0.0.9"}) ||
		r.Host.Sysctls["net.core.somaxconn"] != "1024" || len(r.Host.Ulimits) != 1 || r.Host.RestartPolicy.Name != "unless-stopped" {
		t.Fatalf("unmodelled settings lost: %+v %+v", r.Config, r.Host)
	}
	if !slices.Equal(r.Config.Env, []string{"A=1", "B=2"}) {
		t.Fatalf("env %v", r.Config.Env)
	}
}

func TestRecreateReconnectsExtraNetworks(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	spec := currentSpec(t, f)
	if !slices.Equal(spec.Aliases, []string{"www"}) {
		t.Fatalf("spec aliases %v (short ID must be dropped)", spec.Aliases)
	}
	newID, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conns := f.EndpointConnects()
	if len(conns) != 1 || conns[0].Network != "back" || conns[0].Container != newID {
		t.Fatalf("connects %+v", conns)
	}
	ep := conns[0].Endpoint
	if !slices.Equal(ep.Aliases, []string{"web-back"}) || ep.IPAMConfig.IPv4Address.String() != "172.20.0.9" ||
		ep.IPAMConfig.IPv6Address.String() != "fd00::9" || len(ep.IPAMConfig.LinkLocalIPs) != 1 ||
		ep.GwPriority != 10 || ep.DriverOpts["o"] != "v" || !slices.Equal(ep.Links, []string{"db:db"}) ||
		ep.MacAddress.String() != "02:42:ac:14:00:09" || ep.NetworkID != "" {
		t.Fatalf("endpoint settings lost: %+v %+v", ep, ep.IPAMConfig)
	}
	eps := only(t, f).Req.Networking.EndpointsConfig
	if len(eps) != 1 || eps["front"] == nil || !slices.Equal(eps["front"].Aliases, []string{"www"}) ||
		eps["front"].EndpointID != "" || eps["front"].IPAddress.IsValid() {
		t.Fatalf("create endpoints %+v", eps)
	}
}

func TestRecreateKeepsAnonymousVolume(t *testing.T) {
	anonDecl := strings.Repeat("d1", 32) // from Config.Volumes (image VOLUME or -v /data)
	anonMount := strings.Repeat("d2", 32)
	f := newRecreateFake(t, "running", func(r *docker.CreateRequest, c *dockertest.Container) {
		r.Config.Volumes = map[string]struct{}{"/data": {}, "/conf": {}}
		r.Host.Binds = []string{"/srv/conf:/conf"}
		r.Host.Mounts = []mount.Mount{{Type: mount.TypeVolume, Target: "/cache"}}
		c.Mounts = []docker.MountPoint{
			{Type: "volume", Name: anonDecl, Destination: "/data", RW: true},
			{Type: "volume", Name: anonMount, Destination: "/cache", RW: true},
			{Type: "bind", Source: "/srv/conf", Destination: "/conf", RW: true},
		}
	})
	spec := currentSpec(t, f)
	want := []docker.MountSpec{
		{Type: "bind", Source: "/srv/conf", Target: "/conf"},
		{Type: "volume", Source: anonMount, Target: "/cache"},
		{Type: "volume", Source: anonDecl, Target: "/data"},
	}
	if !slices.Equal(spec.Mounts, want) {
		t.Fatalf("spec mounts %+v", spec.Mounts)
	}
	if _, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{}); err != nil {
		t.Fatal(err)
	}
	h := only(t, f).Req.Host
	got := map[string]string{}
	for _, m := range h.Mounts {
		got[m.Target] = m.Source
	}
	if got["/data"] != anonDecl || got["/cache"] != anonMount || !slices.Equal(h.Binds, []string{"/srv/conf:/conf"}) {
		t.Fatalf("mounts %+v binds %v", h.Mounts, h.Binds)
	}
}

func TestRecreateStoppedContainerStaysStopped(t *testing.T) {
	f := newRecreateFake(t, "exited", nil)
	newID, _, err := docker.Recreate(context.Background(), f, "web", currentSpec(t, f), docker.RecreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range lifecycle(f) {
		if strings.HasPrefix(c, "action ") {
			t.Fatalf("lifecycle action on a stopped container: %v", lifecycle(f))
		}
	}
	if c := only(t, f); c.ID != newID || c.State != "created" || c.Name != "web" {
		t.Fatalf("new container %+v", c)
	}
}

func TestRecreatePullFailsBeforeTouchingOld(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	spec := currentSpec(t, f)
	spec.Image = "nginx:1.28"
	var pulled []string
	_, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{Pull: func(_ context.Context, ref string) error {
		pulled = append(pulled, ref)
		return errors.New("manifest unknown")
	}})
	if err == nil || !strings.Contains(err.Error(), "manifest unknown") || !strings.Contains(err.Error(), "not changed") {
		t.Fatalf("err %v", err)
	}
	if !slices.Equal(pulled, []string{"nginx:1.28"}) {
		t.Fatalf("pulled %v", pulled)
	}
	if calls := lifecycle(f); len(calls) != 0 {
		t.Fatalf("old container touched: %v", calls)
	}
}

func TestRecreatePullsFirst(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	spec := currentSpec(t, f)
	var order []string
	_, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{Pull: func(context.Context, string) error {
		order = append(order, "pull")
		if len(lifecycle(f)) != 0 {
			t.Error("pull after touching the old container")
		}
		return nil
	}})
	if err != nil || len(order) != 1 {
		t.Fatalf("err %v order %v", err, order)
	}
}

func TestRecreateRenameTo(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	spec := currentSpec(t, f)
	spec.Name = "web2"
	if _, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if c := only(t, f); c.Name != "web2" || c.State != "running" {
		t.Fatalf("container %+v", c)
	}
}

func TestRecreateNameConflictRollsBack(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	other := f.AddContainer(dockertest.Container{Name: "taken", Image: "nginx:1.26", State: "running"})
	spec := currentSpec(t, f)
	spec.Name = "taken"
	_, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{})
	if !errors.Is(err, docker.ErrConflict) {
		t.Fatalf("err %v, want conflict", err)
	}
	if c, _ := f.Container(oldID); c.Name != "web" || c.State != "running" {
		t.Fatalf("old %+v", c)
	}
	if c, _ := f.Container(other); c.Name != "taken" || c.State != "running" {
		t.Fatalf("other %+v", c)
	}
}

// Every failure point after the old container is touched rolls back.
func TestRecreateRollsBackAtEveryStep(t *testing.T) {
	defer docker.SetStopSettle(-10*time.Second+20*time.Millisecond, time.Minute, 5*time.Millisecond)()
	cases := []struct {
		name  string
		fail  string // FailNth key, failing the 1st call
		state string
	}{
		{"create fails", "CreateContainer", "running"},
		{"connect fails", "ConnectEndpoint", "running"},
		{"start fails", "ContainerAction:start", "running"},
		{"create fails while stopped", "CreateContainer", "exited"},
		{"connect fails while stopped", "ConnectEndpoint", "exited"},
		{"rename fails", "RenameContainer", "running"},
		{"stop fails", "ContainerAction:stop", "running"},
		{"create fails while paused", "CreateContainer", "paused"},
		{"start fails while paused", "ContainerAction:start", "paused"},
		{"stop fails while paused", "ContainerAction:stop", "paused"},
		{"unpause fails", "ContainerAction:unpause", "paused"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newRecreateFake(t, c.state, nil)
			spec := currentSpec(t, f)
			spec.Image = "nginx:1.27"
			f.FailNth = map[string]int{c.fail: 1}
			_, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{})
			if c.fail == "ContainerAction:stop" || c.fail == "ContainerAction:unpause" {
				// Nothing was changed: the stop (or unpause) itself failed.
				var re *docker.RecreateError
				if !errors.As(err, &re) || re.RestoreErr != nil {
					t.Fatalf("err %v", err)
				}
				if o := only(t, f); o.Name != "web" || o.State != c.state {
					t.Fatalf("old %s %s, want web %s", o.Name, o.State, c.state)
				}
				return
			}
			// A paused container comes back paused.
			wantRestored(t, f, err, c.state)
			if c := only(t, f); c.Image != "nginx:1.26" {
				t.Fatalf("image %s", c.Image)
			}
		})
	}
}

func TestRecreateRollbackFailureKeepsOld(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	spec := currentSpec(t, f)
	// Create fails, then renaming back fails too.
	f.FailNth = map[string]int{"CreateContainer": 1, "RenameContainer": 2}
	_, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{})
	var re *docker.RecreateError
	if !errors.As(err, &re) || re.RestoreErr == nil || !strings.HasPrefix(re.KeptAs, "web-bs-old-") ||
		!strings.Contains(err.Error(), "it is kept as web-bs-old-") {
		t.Fatalf("err %v", err)
	}
	c := only(t, f)
	if c.ID != oldID || c.Name != re.KeptAs || c.State != "running" {
		t.Fatalf("old container %+v", c)
	}
}

func TestRecreateRemoveOldFailsIsAWarning(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	f.FailNth = map[string]int{"RemoveContainer": 1}
	newID, warnings, err := docker.Recreate(context.Background(), f, "web", currentSpec(t, f), docker.RecreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "kept as web-bs-old-") {
		t.Fatalf("warnings %v", warnings)
	}
	if c, ok := f.Container(newID); !ok || c.Name != "web" || c.State != "running" {
		t.Fatalf("new %+v", c)
	}
}

// ctxAPI fails state-changing calls whose context is done, like the SDK.
type ctxAPI struct{ *dockertest.FakeAPI }

func (a ctxAPI) ContainerAction(ctx context.Context, id string, act docker.Action) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return a.FakeAPI.ContainerAction(ctx, id, act)
}

func (a ctxAPI) RenameContainer(ctx context.Context, id, name string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return a.FakeAPI.RenameContainer(ctx, id, name)
}

func (a ctxAPI) CreateContainer(ctx context.Context, req docker.CreateRequest) (string, []string, error) {
	if ctx.Err() != nil {
		return "", nil, ctx.Err()
	}
	return a.FakeAPI.CreateContainer(ctx, req)
}

func TestRecreateCancelledContextStillFinishes(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	ctx, cancel := context.WithCancel(context.Background())
	spec := currentSpec(t, f)
	// The client goes away right after the pull, the last step before the
	// old container is touched: the recreate must still complete.
	_, _, err := docker.Recreate(ctx, ctxAPI{f}, "web", spec, docker.RecreateOptions{Pull: func(context.Context, string) error { cancel(); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if c := only(t, f); c.Name != "web" || c.State != "running" {
		t.Fatalf("%+v", c)
	}
}

func TestRecreateRefusesRunningAutoRemove(t *testing.T) {
	f := newRecreateFake(t, "running", func(r *docker.CreateRequest, _ *dockertest.Container) { r.Host.AutoRemove = true })
	pulled := false
	_, _, err := docker.Recreate(context.Background(), f, "web", currentSpec(t, f), docker.RecreateOptions{Pull: func(context.Context, string) error {
		pulled = true
		return nil
	}})
	if !errors.Is(err, docker.ErrConflict) || !strings.Contains(err.Error(), "auto-remove") || pulled {
		t.Fatalf("err %v pulled %v", err, pulled)
	}
	if calls := lifecycle(f); len(calls) != 0 {
		t.Fatalf("calls %v", calls)
	}
	// A stopped auto-remove container can be recreated.
	f = newRecreateFake(t, "created", func(r *docker.CreateRequest, _ *dockertest.Container) { r.Host.AutoRemove = true })
	if _, _, err := docker.Recreate(context.Background(), f, "web", currentSpec(t, f), docker.RecreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestCurrentRequestClearsEngineHostname(t *testing.T) {
	for _, mode := range []string{"host", "container:" + strings.Repeat("9a", 32)} {
		f := newRecreateFake(t, "running", func(r *docker.CreateRequest, _ *dockertest.Container) {
			r.Host.NetworkMode = container.NetworkMode(mode)
			r.Config.Hostname = "the-host"
		})
		req, _, err := docker.CurrentRequest(context.Background(), f, "web")
		if err != nil || req.Config.Hostname != "" {
			t.Fatalf("%s: hostname %q err %v", mode, req.Config.Hostname, err)
		}
	}
	f := newRecreateFake(t, "running", func(r *docker.CreateRequest, _ *dockertest.Container) { r.Config.Hostname = "custom" })
	if req, _, _ := docker.CurrentRequest(context.Background(), f, "web"); req.Config.Hostname != "custom" {
		t.Fatalf("custom hostname dropped: %q", req.Config.Hostname)
	}
}

func TestRecreateInvalidSpec(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	spec := currentSpec(t, f)
	spec.Image = ""
	if _, _, err := docker.Recreate(context.Background(), f, "web", spec, docker.RecreateOptions{}); !errors.Is(err, docker.ErrInvalid) {
		t.Fatalf("err %v", err)
	}
	if calls := lifecycle(f); len(calls) != 0 {
		t.Fatalf("calls %v", calls)
	}
}

func TestRecreateMissingContainer(t *testing.T) {
	f := newRecreateFake(t, "running", nil)
	if _, _, err := docker.Recreate(context.Background(), f, "nope", validSpec(), docker.RecreateOptions{}); !errors.Is(err, docker.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
}
