package server

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

func (e *env) livePost(path, body string) *httptest.ResponseRecorder {
	return do(e.h, "POST", path, body, map[string]string{csrfHeader: e.csrf, "Content-Type": "application/json"}, e.cookie)
}

func TestInspectReturnsRawJSON(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		id = f.AddContainer(dockertest.Container{Name: "web", Image: "nginx:1", Labels: map[string]string{"a": "b"}})
	})
	rec := e.req("GET", "/api/hosts/local/containers/web")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got struct {
		ID     string `json:"Id"`
		Name   string
		Config struct{ Image string }
		State  struct{ Status string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != id || got.Name != "/web" || got.Config.Image != "nginx:1" || got.State.Status != "running" {
		t.Fatalf("inspect %+v", got)
	}
}

func TestInspectMissing404(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.AddContainer(dockertest.Container{Name: "web"}) })
	wantError(t, e.req("GET", "/api/hosts/local/containers/nope"), 404, "container not found")
	wantError(t, e.req("GET", "/api/hosts/local/containers/bad%20id"), 400, "invalid container id")
}

func TestTop(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.AddContainer(dockertest.Container{Name: "web"})
		f.TopResult = docker.Top{Titles: []string{"PID", "CMD"}, Processes: [][]string{{"1", "nginx"}}}
	})
	rec := e.req("GET", "/api/hosts/local/containers/web/top?ps_args=aux")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var top docker.Top
	if err := json.Unmarshal(rec.Body.Bytes(), &top); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(top.Titles, []string{"PID", "CMD"}) || len(top.Processes) != 1 || top.Processes[0][1] != "nginx" {
		t.Fatalf("top %+v", top)
	}
	if !slices.Contains(e.fake.Recorded(), "top web") {
		t.Fatalf("calls %v", e.fake.Recorded())
	}
	wantError(t, e.req("GET", "/api/hosts/local/containers/nope/top"), 404, "container not found")
}

func TestTopEmptyIsArrays(t *testing.T) {
	e := newEnv(t, nil)
	rec := e.req("GET", "/api/hosts/local/containers/abc/top")
	if rec.Code != 200 || rec.Body.String() != "{\"titles\":[],\"processes\":[]}\n" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestRename(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) { id = f.AddContainer(dockertest.Container{Name: "web"}) })
	rec := e.livePost("/api/hosts/local/containers/web/rename", `{"name":"/frontend"}`)
	if rec.Code != 204 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	c, ok := e.fake.Container(id)
	if !ok || c.Name != "frontend" {
		t.Fatalf("container %+v", c)
	}
}

func TestRenameInvalidName400(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.AddContainer(dockertest.Container{Name: "web"}) })
	for _, body := range []string{`{"name":""}`, `{"name":"-x"}`, `{"name":"a b"}`, `{"name":"a/b"}`} {
		rec := e.livePost("/api/hosts/local/containers/web/rename", body)
		var m map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		if rec.Code != 400 || m["field"] != "name" {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	rec := e.livePost("/api/hosts/local/containers/web/rename", `{"name":"ok","extra":1}`)
	if rec.Code != 400 {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	if slices.ContainsFunc(e.fake.Recorded(), func(c string) bool { return c[:min(6, len(c))] == "rename" }) {
		t.Fatalf("engine called: %v", e.fake.Recorded())
	}
}

func TestRenameConflict409(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.AddContainer(dockertest.Container{Name: "web"})
		f.AddContainer(dockertest.Container{Name: "db"})
	})
	rec := e.livePost("/api/hosts/local/containers/web/rename", `{"name":"db"}`)
	if rec.Code != 409 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestRenameNeedsCSRF(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.AddContainer(dockertest.Container{Name: "web"}) })
	rec := do(e.h, "POST", "/api/hosts/local/containers/web/rename", `{"name":"x"}`, nil, e.cookie)
	wantError(t, rec, 403, "invalid csrf token")
}

// Only a restart is allowed on BoxShip's own container (auth-access-6).
func TestRenameOwnContainerRefused(t *testing.T) {
	e := newAccessEnv(t, nil)
	for _, ref := range []string{remoteSelfID, "boxship-agent"} {
		wantError(t, e.admin.do(e.h, "POST", "/api/hosts/"+remoteID+"/containers/"+ref+"/rename", `{"name":"other"}`), 409, selfContainerMessage)
	}
	if rec := e.admin.do(e.h, "POST", "/api/hosts/local/containers/web/rename", `{"name":"other"}`); rec.Code != 204 {
		t.Fatalf("another container: %d %s", rec.Code, rec.Body)
	}
}
