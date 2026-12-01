package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// send makes an authenticated request with a JSON body.
func (e *env) send(method, path string, body any) *httptest.ResponseRecorder {
	var s string
	switch b := body.(type) {
	case string:
		s = b
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			panic(err)
		}
		s = string(raw)
	}
	return do(e.h, method, path, s, map[string]string{csrfHeader: e.csrf, "Content-Type": "application/json"}, e.cookie)
}

func decodeCreated(t *testing.T, rec *httptest.ResponseRecorder, code int) createResponse {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("code %d, want %d: %s", rec.Code, code, rec.Body)
	}
	var resp createResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.ID == "" || resp.Warnings == nil {
		t.Fatalf("body %s", rec.Body)
	}
	return resp
}

func withNginx(f *dockertest.FakeAPI) {
	f.AddImage(dockertest.Image{RepoTags: []string{"nginx:1.27"}})
}

const createPath = "/api/hosts/local/containers"

func TestCreateContainer201(t *testing.T) {
	e := newEnv(t, withNginx)
	resp := decodeCreated(t, e.send("POST", createPath, map[string]any{
		"spec": map[string]any{
			"image": "nginx:1.27", "name": "web",
			"env":   []string{"A=1"},
			"ports": []map[string]any{{"hostPort": 8080, "containerPort": 80}},
			"mounts": []map[string]any{
				{"type": "bind", "source": "/srv/html", "target": "/usr/share/nginx/html", "readOnly": true},
				{"type": "volume", "source": "logs", "target": "/var/log/nginx"},
			},
			"restart":   map[string]any{"name": "unless-stopped"},
			"resources": map[string]any{"memoryBytes": 268435456},
		},
	}), 201)
	c, ok := e.fake.Container(resp.ID)
	if !ok || c.Name != "web" || c.State != "running" {
		t.Fatalf("container %+v", c)
	}
	h := c.Req.Host
	if !slices.Equal(c.Req.Config.Env, []string{"A=1"}) || h.RestartPolicy.Name != "unless-stopped" || h.Memory != 256<<20 ||
		!slices.Equal(h.Binds, []string{"/srv/html:/usr/share/nginx/html:ro"}) || len(h.Mounts) != 1 || h.Mounts[0].Source != "logs" ||
		len(h.PortBindings) != 1 {
		t.Fatalf("request %+v %+v", c.Req.Config, h)
	}
	if calls := e.fake.Recorded(); !slices.Contains(calls, "create web") || !slices.Contains(calls, "action "+resp.ID+" start") {
		t.Fatalf("calls %v", calls)
	}
}

func TestCreateStartsWhenAsked(t *testing.T) {
	e := newEnv(t, withNginx)
	resp := decodeCreated(t, e.send("POST", createPath, `{"spec":{"image":"nginx:1.27"},"start":false}`), 201)
	if c, _ := e.fake.Container(resp.ID); c.State != "created" {
		t.Fatalf("state %s", c.State)
	}
	resp = decodeCreated(t, e.send("POST", createPath, `{"spec":{"image":"nginx:1.27"},"start":true}`), 201)
	if c, _ := e.fake.Container(resp.ID); c.State != "running" {
		t.Fatalf("state %s", c.State)
	}
}

func TestCreateStartFailureRemovesContainer(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		withNginx(f)
		f.Errs = map[string]error{"ContainerAction:start": docker.NewError(docker.ErrConflict, "port is already allocated")}
	})
	rec := e.send("POST", createPath, `{"spec":{"image":"nginx:1.27","name":"web"}}`)
	wantError(t, rec, 409, "the container was created but did not start: port is already allocated; it was removed again")
	if ids := e.fake.ContainerIDs(); len(ids) != 0 {
		t.Fatalf("containers left: %v", ids)
	}
	for _, c := range e.fake.Recorded() {
		if strings.Contains(c, "volumes=true") {
			t.Fatalf("volumes removed: %v", e.fake.Recorded())
		}
	}
}

func TestCreatePullsWhenMissing(t *testing.T) {
	var authRefs []string
	fake := &dockertest.FakeAPI{}
	e := newEnvDeps(t, fake, func(d *Deps) {
		d.RegistryAuth = func(_ context.Context, hostID, ref string) (string, error) {
			authRefs = append(authRefs, hostID+" "+ref)
			return "dG9rZW4=", nil
		}
	})
	resp := decodeCreated(t, e.send("POST", createPath, `{"spec":{"image":"alpine:3.20"}}`), 201)
	if !slices.Equal(authRefs, []string{"local alpine:3.20"}) {
		t.Fatalf("auth calls %v", authRefs)
	}
	if got := fake.Calls("CreateContainer"); got != 2 {
		t.Fatalf("create calls %d, want 2 (fail, pull, retry)", got)
	}
	if !slices.Contains(fake.Recorded(), "pull alpine:3.20 auth=true") {
		t.Fatalf("calls %v", fake.Recorded())
	}
	if c, _ := fake.Container(resp.ID); c.Image != "alpine:3.20" {
		t.Fatalf("container %+v", c)
	}
}

// newEnvDeps is newEnv with access to the server's Deps (e.g. RegistryAuth).
func newEnvDeps(t *testing.T, fake *dockertest.FakeAPI, mutate func(*Deps)) *env {
	t.Helper()
	h := newTestHandler(t, func(d *Deps) {
		d.Hosts = hosts.NewLocal(fake, "local", "")
		mutate(d)
	})
	rec := login(h, "admin", testPassword, nil)
	if rec.Code != 200 {
		t.Fatalf("login %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return &env{h: h, fake: fake, cookie: sessionCookie(t, rec), csrf: resp.CSRFToken}
}

func TestCreatePullFailureReported(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.PullLines = []string{`{"status":"Pulling from library/alpine"}`, `{"errorDetail":{"message":"manifest unknown"},"error":"manifest unknown"}`}
	})
	rec := e.send("POST", createPath, `{"spec":{"image":"alpine:3.99"}}`)
	wantError(t, rec, 502, "pull alpine:3.99: manifest unknown")
}

func TestCreateRegistryAuthError(t *testing.T) {
	e := newEnvDeps(t, &dockertest.FakeAPI{}, func(d *Deps) {
		d.RegistryAuth = func(context.Context, string, string) (string, error) { return "", errors.New("vault locked") }
	})
	rec := e.send("POST", createPath, `{"spec":{"image":"alpine"},"pull":"always"}`)
	wantError(t, rec, 502, "pull alpine: registry credentials: vault locked")
}

func TestCreatePullAlways(t *testing.T) {
	e := newEnv(t, withNginx)
	decodeCreated(t, e.send("POST", createPath, `{"spec":{"image":"nginx:1.27"},"pull":"always"}`), 201)
	calls := e.fake.Recorded()
	p := slices.Index(calls, "pull nginx:1.27 auth=false")
	c := slices.IndexFunc(calls, func(s string) bool { return strings.HasPrefix(s, "create ") })
	if p < 0 || c < 0 || p > c {
		t.Fatalf("calls %v", calls)
	}
	if e.fake.Calls("CreateContainer") != 1 {
		t.Fatalf("calls %v", calls)
	}
}

func TestCreatePullNever404(t *testing.T) {
	e := newEnv(t, nil)
	rec := e.send("POST", createPath, `{"spec":{"image":"alpine:3.20"},"pull":"never"}`)
	wantError(t, rec, 404, "No such image: alpine:3.20")
	for _, c := range e.fake.Recorded() {
		if strings.HasPrefix(c, "pull") {
			t.Fatalf("pulled: %v", e.fake.Recorded())
		}
	}
	// A JSON false means never too.
	wantError(t, e.send("POST", createPath, `{"spec":{"image":"alpine:3.20"},"pull":false}`), 404, "No such image: alpine:3.20")
}

func TestCreateByImageIDNeverPulls(t *testing.T) {
	e := newEnv(t, nil)
	id := "sha256:" + strings.Repeat("ab", 32)
	wantError(t, e.send("POST", createPath, `{"spec":{"image":"`+id+`"}}`), 404, "No such image: "+id)
	if e.fake.Calls("PullImage") != 0 {
		t.Fatalf("pulled: %v", e.fake.Recorded())
	}
}

func TestCreateValidation400Field(t *testing.T) {
	e := newEnv(t, withNginx)
	cases := []struct{ body, field string }{
		{`{"spec":{"image":"nginx:1.27","ports":[{"containerPort":80},{"containerPort":70000}]}}`, ""}, // uint16 overflow: decode error
		{`{"spec":{"image":"nginx:1.27","ports":[{"containerPort":80},{"containerPort":0}]}}`, "ports[1].containerPort"},
		{`{"spec":{"image":""}}`, "image"},
		{`{"spec":{"image":"nginx","mounts":[{"type":"bind","source":"rel","target":"/x"}]}}`, "mounts[0].source"},
		{`{"spec":{"image":"nginx","env":["A=1","nope"]}}`, "env[1]"},
		{`{"spec":{"image":"nginx","capAdd":["SUPERPOWER"]}}`, "capAdd[0]"},
		{`{"spec":{"image":"nginx","devices":[{"hostPath":"/etc/shadow"}]}}`, "devices[0].hostPath"},
		{`{}`, "spec"},
	}
	for _, c := range cases {
		rec := e.send("POST", createPath, c.body)
		if rec.Code != 400 {
			t.Fatalf("%s: code %d %s", c.body, rec.Code, rec.Body)
		}
		var m map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		if m["field"] != c.field {
			t.Fatalf("%s: body %s, want field %q", c.body, rec.Body, c.field)
		}
	}
	if e.fake.Calls("CreateContainer") != 0 {
		t.Fatal("engine called for an invalid spec")
	}
	wantError(t, e.send("POST", createPath, `{"spec":{"image":"nginx"},"pull":"sometimes"}`), 400,
		`invalid request body: pull must be "missing", "always" or "never"`)
}

func TestCreateNameConflict409(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		withNginx(f)
		f.AddContainer(dockertest.Container{Name: "web", Image: "nginx:1.27"})
	})
	rec := e.send("POST", createPath, `{"spec":{"image":"nginx:1.27","name":"web"}}`)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `is already in use`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestCreateBodyTooLarge(t *testing.T) {
	e := newEnv(t, withNginx)
	big := `{"spec":{"image":"nginx","env":["A=` + strings.Repeat("x", maxSpecBody) + `"]}}`
	wantError(t, e.send("POST", createPath, big), 413, "request body too large (limit 256 KiB)")
}

func TestCreateUnknownField400(t *testing.T) {
	e := newEnv(t, withNginx)
	for _, body := range []string{
		`{"spec":{"image":"nginx"},"extra":1}`,
		`{"spec":{"image":"nginx","gpus":"all"}}`,
		`{"spec":{"image":"nginx","resources":{"memorySwap":1}}}`,
	} {
		rec := e.send("POST", createPath, body)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "unknown field") {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestCreateNeedsCSRF(t *testing.T) {
	e := newEnv(t, withNginx)
	rec := do(e.h, "POST", createPath, `{"spec":{"image":"nginx:1.27"}}`, nil, e.cookie)
	if rec.Code != 403 {
		t.Fatalf("code %d", rec.Code)
	}
	if e.fake.Calls("CreateContainer") != 0 {
		t.Fatal("created without CSRF")
	}
}

func TestPullStreamError(t *testing.T) {
	ok := strings.NewReader("{\"status\":\"Downloading\"}\nnot json\n{\"status\":\"Done\"}\n")
	if err := pullStreamError(ok); err != nil {
		t.Fatal(err)
	}
	if err := pullStreamError(strings.NewReader(`{"error":"denied"}`)); err == nil || err.Error() != "denied" {
		t.Fatalf("err %v", err)
	}
}
