package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

var testSelfID = strings.Repeat("5e", 32)

func TestSelfContainerActionsRefused(t *testing.T) {
	e := newEnvSelf(t, func(f *dockertest.FakeAPI) {
		f.AddContainer(dockertest.Container{ID: testSelfID, Name: "boxship"})
		f.AddContainer(dockertest.Container{Name: "web"})
	}, testSelfID)
	for _, ref := range []string{testSelfID, testSelfID[:12], "boxship"} {
		for _, a := range []string{"stop", "kill", "pause"} {
			wantError(t, e.req("POST", "/api/hosts/local/containers/"+ref+"/"+a), 409, "this is BoxShip's own container")
		}
		wantError(t, e.req("DELETE", "/api/hosts/local/containers/"+ref+"?force=1"), 409, "this is BoxShip's own container")
	}
	for _, c := range e.fake.Recorded() {
		if strings.HasPrefix(c, "action") || strings.HasPrefix(c, "remove") {
			t.Fatalf("engine action called on self: %v", e.fake.Recorded())
		}
	}
	if rec := e.req("POST", "/api/hosts/local/containers/boxship/restart"); rec.Code != 204 {
		t.Fatalf("restart self: %d %s", rec.Code, rec.Body)
	}
	// Other containers are unaffected.
	if rec := e.req("POST", "/api/hosts/local/containers/web/stop"); rec.Code != 204 {
		t.Fatalf("stop web: %d %s", rec.Code, rec.Body)
	}
	if !slices.Contains(e.fake.Recorded(), "action web stop") {
		t.Fatalf("calls %v", e.fake.Recorded())
	}
	// The host list exposes the ID so the UI can mark the row.
	if body := e.req("GET", "/api/hosts").Body.String(); !strings.Contains(body, `"selfContainerId":"`+testSelfID+`"`) {
		t.Fatalf("hosts %s", body)
	}
}
