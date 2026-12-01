package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

var webID = strings.Repeat("c4", 32)

// withWeb adds a running container "web" from nginx:1.26 with an anonymous
// volume at /data and a Compose label.
func withWeb(f *dockertest.FakeAPI) {
	f.AddImage(dockertest.Image{RepoTags: []string{"nginx:1.26", "nginx:1.27"}})
	f.AddContainer(dockertest.Container{
		ID: webID, Name: "web", Image: "nginx:1.26",
		Labels: map[string]string{"com.docker.compose.project": "shop"},
		Mounts: []docker.MountPoint{{Type: "volume", Name: strings.Repeat("d1", 32), Destination: "/data", RW: true}},
		Req: docker.CreateRequest{
			Config: &container.Config{
				Image: "nginx:1.26", Hostname: webID[:12], Env: []string{"A=1"},
				Labels:  map[string]string{"com.docker.compose.project": "shop"},
				Volumes: map[string]struct{}{"/data": {}},
			},
			Host: &container.HostConfig{
				RestartPolicy: container.RestartPolicy{Name: "always"},
				LogConfig:     container.LogConfig{Type: "local"},
				Mounts:        []mount.Mount{{Type: mount.TypeTmpfs, Target: "/tmp"}},
			},
		},
	})
}

func getSpec(t *testing.T, e *env, ref string) docker.ContainerSpec {
	t.Helper()
	rec := e.req("GET", "/api/hosts/local/containers/"+ref+"/spec")
	if rec.Code != 200 {
		t.Fatalf("spec %d %s", rec.Code, rec.Body)
	}
	var s docker.ContainerSpec
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSpecEndpoint(t *testing.T) {
	e := newEnv(t, withWeb)
	s := getSpec(t, e, "web")
	if s.Name != "web" || s.Image != "nginx:1.26" || s.Hostname != "" || s.Restart.Name != "always" ||
		s.Labels["com.docker.compose.project"] != "shop" || s.Network != "bridge" {
		t.Fatalf("spec %+v", s)
	}
	want := []docker.MountSpec{
		{Type: "tmpfs", Target: "/tmp"},
		{Type: "volume", Source: strings.Repeat("d1", 32), Target: "/data"},
	}
	if !slices.Equal(s.Mounts, want) {
		t.Fatalf("mounts %+v", s.Mounts)
	}
	// Slices come back as JSON null or arrays; never invented fields.
	raw := e.req("GET", "/api/hosts/local/containers/"+webID[:12]+"/spec").Body.String()
	if !strings.Contains(raw, `"image":"nginx:1.26"`) {
		t.Fatalf("raw %s", raw)
	}
	wantError(t, e.req("GET", "/api/hosts/local/containers/nope/spec"), 404, "container not found")
	wantError(t, e.req("GET", "/api/hosts/local/containers/-bad/spec"), 400, "invalid container id")
}

func recreatePath(ref string) string { return "/api/hosts/local/containers/" + ref + "/recreate" }

func TestRecreate200(t *testing.T) {
	e := newEnv(t, withWeb)
	s := getSpec(t, e, "web")
	s.Image = "nginx:1.27"
	s.Env = append(s.Env, "B=2")
	rec := e.send("POST", recreatePath("web"), map[string]any{"spec": s})
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var resp createResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.ID == "" || resp.ID == webID || resp.Warnings == nil {
		t.Fatalf("body %s", rec.Body)
	}
	if _, ok := e.fake.Container(webID); ok {
		t.Fatal("old container still there")
	}
	c, _ := e.fake.Container(resp.ID)
	if c.Name != "web" || c.State != "running" || c.Image != "nginx:1.27" || c.Labels["com.docker.compose.project"] != "shop" ||
		c.Req.Host.LogConfig.Type != "local" || !slices.Equal(c.Req.Config.Env, []string{"A=1", "B=2"}) {
		t.Fatalf("new container %+v %+v", c, c.Req.Host)
	}
	// The image changed but is on the host already: "missing" does not pull.
	if e.fake.Calls("PullImage") != 0 {
		t.Fatalf("pulled a local image: %v", e.fake.Recorded())
	}
	var data string
	for _, m := range c.Req.Host.Mounts {
		if m.Target == "/data" {
			data = m.Source
		}
	}
	if data != strings.Repeat("d1", 32) {
		t.Fatalf("anonymous volume not carried over: %+v", c.Req.Host.Mounts)
	}
}

func TestRecreateSameImageDoesNotPull(t *testing.T) {
	e := newEnv(t, withWeb)
	s := getSpec(t, e, "web")
	if rec := e.send("POST", recreatePath("web"), map[string]any{"spec": s}); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if e.fake.Calls("PullImage") != 0 {
		t.Fatalf("pulled: %v", e.fake.Recorded())
	}
	// pull: true always pulls.
	s = getSpec(t, e, "web")
	if rec := e.send("POST", recreatePath("web"), map[string]any{"spec": s, "pull": true}); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if e.fake.Calls("PullImage") != 1 {
		t.Fatalf("not pulled: %v", e.fake.Recorded())
	}
}

func TestRecreateSelf409(t *testing.T) {
	e := newEnvSelf(t, withWeb, webID)
	s := getSpec(t, e, "web")
	for _, ref := range []string{"web", webID, webID[:12]} {
		wantError(t, e.send("POST", recreatePath(ref), map[string]any{"spec": s}), 409, "this is BoxShip's own container")
	}
	for _, c := range e.fake.Recorded() {
		if strings.HasPrefix(c, "action") || strings.HasPrefix(c, "rename") || strings.HasPrefix(c, "create ") || strings.HasPrefix(c, "remove") {
			t.Fatalf("engine changed for self: %v", e.fake.Recorded())
		}
	}
}

func TestRecreateValidation400(t *testing.T) {
	e := newEnv(t, withWeb)
	s := getSpec(t, e, "web")
	s.Ports = []docker.PortBinding{{ContainerPort: 80, HostPort: 8080}, {ContainerPort: 81, HostPort: 8080}}
	rec := e.send("POST", recreatePath("web"), map[string]any{"spec": s})
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), `"field":"ports[1].hostPort"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	wantError(t, e.send("POST", recreatePath("web"), `{}`), 400, "spec is required")
	wantError(t, e.send("POST", recreatePath("web"), `{"spec":{"image":"x"},"start":true}`), 400, `invalid request body: json: unknown field "start"`)
	if c, _ := e.fake.Container(webID); c.State != "running" || c.Name != "web" {
		t.Fatalf("old changed: %+v", c)
	}
}

func TestRecreateFailureRestores(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		withWeb(f)
		f.FailNth = map[string]int{"ContainerAction:start": 1}
		f.Errs = map[string]error{"ContainerAction:start": docker.NewError(docker.ErrConflict, "port is already allocated")}
	})
	s := getSpec(t, e, "web")
	rec := e.send("POST", recreatePath("web"), map[string]any{"spec": s})
	wantError(t, rec, 409, "start failed: port is already allocated; the old container was restored")
	ids := e.fake.ContainerIDs()
	if len(ids) != 1 || ids[0] != webID {
		t.Fatalf("containers %v", ids)
	}
	if c, _ := e.fake.Container(webID); c.Name != "web" || c.State != "running" {
		t.Fatalf("old %+v", c)
	}
}

func TestRecreatePullsMissingImageFirst(t *testing.T) {
	e := newEnv(t, withWeb)
	s := getSpec(t, e, "web")
	s.Image = "nginx:1.28" // not on the host
	if rec := e.send("POST", recreatePath("web"), map[string]any{"spec": s}); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	calls := e.fake.Recorded()
	p := slices.Index(calls, "pull nginx:1.28 auth=false")
	stop := slices.Index(calls, "action "+webID+" stop")
	if p < 0 || stop < 0 || p > stop {
		t.Fatalf("calls %v", calls)
	}
}

func TestRecreateDependants409(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		withWeb(f)
		f.AddContainer(dockertest.Container{Name: "sidecar", Image: "nginx:1.26", Req: docker.CreateRequest{
			Config: &container.Config{Image: "nginx:1.26"}, Host: &container.HostConfig{NetworkMode: "container:web"}}})
	})
	s := getSpec(t, e, "web")
	rec := e.send("POST", recreatePath("web"), map[string]any{"spec": s})
	var m map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if rec.Code != 409 || m["field"] != "force" || !strings.Contains(m["error"], "sidecar") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if c, _ := e.fake.Container(webID); c.State != "running" {
		t.Fatalf("old changed: %+v", c)
	}
	rec = e.send("POST", recreatePath("web"), map[string]any{"spec": s, "force": true})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "sidecar") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestRecreateLocked409(t *testing.T) {
	e := newEnv(t, withWeb)
	s := getSpec(t, e, "web")
	unlock, ok := lockRecreate("local/" + webID)
	if !ok {
		t.Fatal("lock taken")
	}
	wantError(t, e.send("POST", recreatePath("web"), map[string]any{"spec": s}), 409, "an edit of this container is already running")
	unlock()
	if rec := e.send("POST", recreatePath("web"), map[string]any{"spec": s}); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestRecreateNotFound(t *testing.T) {
	e := newEnv(t, withWeb)
	wantError(t, e.send("POST", recreatePath("nope"), `{"spec":{"image":"nginx:1.27"}}`), 404, "container not found")
}
