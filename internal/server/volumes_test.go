package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

const anonVolume = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func volumeEnv(t *testing.T) *env {
	t.Helper()
	return newEnv(t, func(f *dockertest.FakeAPI) {
		f.AddVolume(dockertest.Volume{Name: "data", Labels: map[string]string{"team": "a"}})
		f.AddVolume(dockertest.Volume{Name: "spare"})
		f.AddVolume(dockertest.Volume{Name: anonVolume})
		f.AddVolume(dockertest.Volume{Name: "labelled-anon", Labels: map[string]string{docker.AnonymousVolumeLabel: ""}})
		f.AddContainer(dockertest.Container{Name: "web", Mounts: []docker.MountPoint{
			{Type: "volume", Name: "data", Destination: "/data", RW: true},
			{Type: "bind", Source: "/srv", Destination: "/srv"},
		}})
		f.AddContainer(dockertest.Container{Name: "backup", State: "exited", Mounts: []docker.MountPoint{
			{Type: "volume", Name: "data", Destination: "/in"},
		}})
	})
}

func TestListVolumesUsedBy(t *testing.T) {
	e := volumeEnv(t)
	rec := e.req("GET", "/api/hosts/local/volumes")
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	var list []docker.VolumeSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	got := map[string]docker.VolumeSummary{}
	for _, v := range list {
		got[v.Name] = v
	}
	if u := got["data"].UsedBy; len(u) != 2 || u[0] != "backup" || u[1] != "web" {
		t.Fatalf("data used by %v", u)
	}
	if got["spare"].UsedBy == nil || len(got["spare"].UsedBy) != 0 {
		t.Fatalf("spare used by %v", got["spare"].UsedBy)
	}
	if !got[anonVolume].Anonymous || !got["labelled-anon"].Anonymous || got["data"].Anonymous {
		t.Fatalf("anonymous flags %+v", list)
	}
	if !strings.Contains(rec.Body.String(), `"usedBy":[]`) {
		t.Fatalf("json %s", rec.Body)
	}
}

func TestInspectVolume(t *testing.T) {
	e := volumeEnv(t)
	rec := e.req("GET", "/api/hosts/local/volumes/data")
	var d struct {
		Name   string         `json:"name"`
		UsedBy []string       `json:"usedBy"`
		Raw    map[string]any `json:"raw"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	if d.Name != "data" || len(d.UsedBy) != 2 || d.Raw["Name"] != "data" {
		t.Fatalf("detail %+v", d)
	}
	wantError(t, e.req("GET", "/api/hosts/local/volumes/nope"), 404, "volume not found")
}

func TestCreateVolume(t *testing.T) {
	e := volumeEnv(t)
	rec := netvolReq(e, "POST", "/api/hosts/local/volumes", `{"name":"new","driverOpts":{"type":"tmpfs","device":"tmpfs"},"labels":{"x":"y"}}`)
	if rec.Code != 201 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	var v docker.VolumeSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || v.Name != "new" || v.Driver != "local" {
		t.Fatalf("body %s", rec.Body)
	}
	if c := e.fake.LastVolumeCreate; c.Driver != "local" || c.DriverOpts["type"] != "tmpfs" || c.Labels["x"] != "y" {
		t.Fatalf("create %+v", c)
	}
	// name optional: the engine picks one
	rec = netvolReq(e, "POST", "/api/hosts/local/volumes", `{}`)
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != 201 || !v.Anonymous {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
}

func TestCreateVolumeValidation(t *testing.T) {
	for body, field := range map[string]string{
		`{"name":"-bad"}`: "name",
		`{"name":"a/b"}`:  "name",
		`{"name":"` + strings.Repeat("a", 256) + `"}`: "name",
		`{"name":"ok","driver":"bad driver"}`:         "driver",
		`{"name":"ok","driverOpts":{"":"x"}}`:         "driverOpts.",
		`{"name":"ok","labels":{"k":"a\u0000"}}`:      "labels.k",
	} {
		e := volumeEnv(t)
		wantField(t, netvolReq(e, "POST", "/api/hosts/local/volumes", body), field)
		if hasCall(e.fake, "volume-create") {
			t.Fatalf("%s: engine called", body)
		}
	}
}

func TestVolumeNameValidation(t *testing.T) {
	e := volumeEnv(t)
	for _, p := range []string{"-x", "a%2Fb", "%2E%2E", strings.Repeat("a", 256)} {
		for _, m := range []string{"GET", "DELETE"} {
			wantError(t, e.req(m, "/api/hosts/local/volumes/"+p), 400, "invalid volume name")
		}
		wantError(t, e.req("GET", "/api/hosts/local/volumes/"+p+"/files"), 400, "invalid volume name")
	}
}

func TestRemoveVolume(t *testing.T) {
	e := volumeEnv(t)
	if rec := e.req("DELETE", "/api/hosts/local/volumes/spare"); rec.Code != 204 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	if e.fake.HasVolume("spare") {
		t.Fatal("not removed")
	}
	wantError(t, e.req("DELETE", "/api/hosts/local/volumes/spare"), 404, "volume not found")
	if rec := e.req("DELETE", "/api/hosts/local/volumes/spare?force=1"); rec.Code != 204 {
		t.Fatalf("force missing: code %d", rec.Code)
	}
	if !hasCall(e.fake, "volume-remove spare force=true") {
		t.Fatalf("calls %v", e.fake.Recorded())
	}
}

func TestRemoveVolumeInUse409(t *testing.T) {
	e := volumeEnv(t)
	wantError(t, e.req("DELETE", "/api/hosts/local/volumes/data?force=1"), 409, "remove data: volume is in use")
	if !e.fake.HasVolume("data") {
		t.Fatal("volume removed")
	}
}

func TestPruneVolumesAllFlag(t *testing.T) {
	e := volumeEnv(t)
	rec := netvolReq(e, "POST", "/api/hosts/local/volumes/prune", `{"all":false}`)
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	var rep docker.PruneReport
	_ = json.Unmarshal(rec.Body.Bytes(), &rep)
	if len(rep.Deleted) != 2 || !e.fake.HasVolume("spare") || !hasCall(e.fake, "volume-prune all=false") {
		t.Fatalf("report %+v calls %v", rep, e.fake.Recorded())
	}
	rec = netvolReq(e, "POST", "/api/hosts/local/volumes/prune", `{"all":true}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &rep)
	if rec.Code != 200 || len(rep.Deleted) != 1 || rep.Deleted[0] != "spare" || !hasCall(e.fake, "volume-prune all=true") {
		t.Fatalf("report %+v", rep)
	}
	if !e.fake.HasVolume("data") {
		t.Fatal("volume in use pruned")
	}
	// no body = anonymous only
	if rec := netvolReq(e, "POST", "/api/hosts/local/volumes/prune", ""); rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	wantError(t, netvolReq(e, "POST", "/api/hosts/local/volumes/prune", `{"all":"yes"}`), 400,
		"invalid request body: json: cannot unmarshal string into Go struct field .all of type bool")
}
