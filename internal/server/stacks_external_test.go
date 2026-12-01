package server

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

// b2sLegacy adds the external project "legacy" (web started before db,
// both running), BoxShip's own project "pilot", and networks and
// volumes with and without the legacy label.
func b2sLegacy(f *dockertest.FakeAPI) {
	labels := func(svc string) map[string]string {
		return map[string]string{
			stacks.LabelProject: "legacy", stacks.LabelService: svc,
			stacks.LabelWorkingDir:  "/srv/legacy",
			stacks.LabelConfigFiles: "/srv/legacy/compose.yaml",
		}
	}
	f.AddImage(dockertest.Image{ID: selfImageID, RepoTags: []string{"ghcr.io/x/boxship:latest"}})
	f.AddContainer(dockertest.Container{ID: testSelfID, Name: "boxship", ImageID: selfImageID,
		Image: "ghcr.io/x/boxship:latest", Labels: map[string]string{stacks.LabelProject: "pilot", stacks.LabelService: "server"}})
	f.AddContainer(dockertest.Container{Name: "legacy-web-1", Image: "nginx:1.27", Labels: labels("web"),
		Created: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
	f.AddContainer(dockertest.Container{Name: "legacy-db-1", Image: "postgres:17", Labels: labels("db"),
		Created: time.Date(2026, 1, 1, 0, 0, 5, 0, time.UTC)})
	f.AddNetwork(dockertest.Network{Name: "legacy_default", Labels: map[string]string{stacks.LabelProject: "legacy"}})
	f.AddNetwork(dockertest.Network{Name: "shared"})
	f.AddVolume(dockertest.Volume{Name: "legacy_db", Labels: map[string]string{stacks.LabelProject: "legacy"}})
	f.AddVolume(dockertest.Volume{Name: "other"})
}

func TestExternalStacksListAndDetail(t *testing.T) {
	e := b2sNewEnv(t, b2sLegacy, testSelfID, nil)
	list := b2sDecode[stacksListJSON](t, e.req("GET", "/api/hosts/local/stacks"), 200)
	if len(list.External) != 2 {
		t.Fatalf("external %+v", list.External)
	}
	legacy, pilot := list.External[0], list.External[1]
	if legacy.Project != "legacy" || legacy.Protected || legacy.Status != StackRunning || legacy.ContainerCount != 2 ||
		!slices.Equal(legacy.Services, []string{"db", "web"}) || legacy.WorkingDir != "/srv/legacy" {
		t.Fatalf("legacy %+v", legacy)
	}
	if pilot.Project != "pilot" || !pilot.Protected {
		t.Fatalf("pilot %+v", pilot)
	}
	d := b2sDecode[ExternalStackDetailJSON](t, e.req("GET", "/api/hosts/local/external-stacks/legacy"), 200)
	if !slices.Equal(d.ConfigFiles, []string{"/srv/legacy/compose.yaml"}) || len(d.Containers) != 2 || d.Containers[0].Name != "legacy-web-1" {
		t.Fatalf("detail %+v", d)
	}
	wantError(t, e.req("GET", "/api/hosts/local/external-stacks/nothing"), 404, "external stack not found")
	wantError(t, e.req("GET", "/api/hosts/local/external-stacks/Bad.Name"), 404, "external stack not found")
	// A managed stack is not external.
	e.create(t, "web", b2sCompose, "")
	e.fake.AddContainer(dockertest.Container{Name: "web-web-1", Labels: map[string]string{stacks.LabelProject: "web"}})
	if rec := e.req("GET", "/api/hosts/local/external-stacks/web"); rec.Code != 404 {
		t.Fatalf("managed as external: %d", rec.Code)
	}
}

func b2sActions(e *b2sEnv) []string {
	var out []string
	for _, c := range e.fake.Recorded() {
		if strings.HasPrefix(c, "action ") || strings.HasPrefix(c, "remove ") || strings.HasPrefix(c, "network-remove") || strings.HasPrefix(c, "volume-remove") {
			out = append(out, c)
		}
	}
	return out
}

func TestExternalStackStartStopOrder(t *testing.T) {
	e := b2sNewEnv(t, b2sLegacy, testSelfID, nil)
	web, _ := e.fake.Container("legacy-web-1")
	db, _ := e.fake.Container("legacy-db-1")
	before := len(b2sActions(e))
	if rec := e.req("POST", "/api/hosts/local/external-stacks/legacy/stop"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"failed":[]`) {
		t.Fatalf("stop %d %s", rec.Code, rec.Body)
	}
	got := b2sActions(e)[before:]
	if !slices.Equal(got, []string{"action " + db.ID + " stop", "action " + web.ID + " stop"}) {
		t.Fatalf("stop order %v", got)
	}
	before = len(b2sActions(e))
	if rec := e.req("POST", "/api/hosts/local/external-stacks/legacy/start"); rec.Code != 200 {
		t.Fatalf("start %d %s", rec.Code, rec.Body)
	}
	got = b2sActions(e)[before:]
	if !slices.Equal(got, []string{"action " + web.ID + " start", "action " + db.ID + " start"}) {
		t.Fatalf("start order %v", got)
	}
	// Protected project.
	for _, p := range []string{"stop", "start", "adopt-preview"} {
		wantError(t, e.req("POST", "/api/hosts/local/external-stacks/pilot/"+p), 409, stackOwnProjectMessage)
	}
	wantError(t, e.req("DELETE", "/api/hosts/local/external-stacks/pilot"), 409, stackOwnProjectMessage)
	if c, _ := e.fake.Container(testSelfID); c.State != "running" {
		t.Fatal("BoxShip was stopped")
	}
}

func TestExternalStackRemoveByLabel(t *testing.T) {
	e := b2sNewEnv(t, b2sLegacy, testSelfID, nil)
	if rec := e.req("DELETE", "/api/hosts/local/external-stacks/legacy"); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if _, ok := e.fake.Container("legacy-web-1"); ok {
		t.Fatal("container left")
	}
	if _, ok := e.fake.Network("legacy_default"); ok {
		t.Fatal("project network left")
	}
	if _, ok := e.fake.Network("shared"); !ok {
		t.Fatal("unrelated network removed")
	}
	if !e.fake.HasVolume("legacy_db") || !e.fake.HasVolume("other") {
		t.Fatal("volumes removed without volumes=1")
	}
	if _, ok := e.fake.Container(testSelfID); !ok {
		t.Fatal("BoxShip removed")
	}

	e2 := b2sNewEnv(t, b2sLegacy, testSelfID, nil)
	if rec := e2.req("DELETE", "/api/hosts/local/external-stacks/legacy?volumes=1"); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if e2.fake.HasVolume("legacy_db") || !e2.fake.HasVolume("other") {
		t.Fatal("volumes: only the project's must go")
	}
}
