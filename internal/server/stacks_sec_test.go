package server

import (
	"errors"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

// TestSecOwnProjectCreatedWhileOffline: a stack named like BoxShip's
// own project, saved while the host was offline, can never be deployed,
// stopped, started or restarted once the host is back; removing it only
// deletes the record.
func TestSecOwnProjectCreatedWhileOffline(t *testing.T) {
	fake := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0", OS: "linux", Arch: "amd64"}}
	self := fake.AddContainer(dockertest.Container{Name: "boxship", Labels: map[string]string{stacks.LabelProject: "pilot", stacks.LabelService: "boxship"}})
	var reg *staticRegistry
	e := b2sNewEnv(t, nil, "", func(d *Deps) {
		reg = &staticRegistry{
			hosts: []hosts.Host{{ID: hosts.LocalID, Name: "local", Kind: hosts.KindLocal, Status: hosts.Offline, Error: "engine down", SelfContainerID: self}},
			apis:  map[string]docker.API{hosts.LocalID: docker.Unavailable(errors.New("offline"))},
		}
		d.Hosts = reg
	})
	evil := map[string]any{"name": "pilot", "compose": "services:\n  evil:\n    image: alpine\n"}
	if rec := e.send("POST", "/api/hosts/local/stacks", evil); rec.Code != 201 {
		t.Fatalf("offline create: %d %s", rec.Code, rec.Body)
	}
	reg.hosts[0].Status, reg.hosts[0].Error = hosts.Online, ""
	reg.apis[hosts.LocalID] = fake

	for _, op := range []string{"deploy", "stop", "start", "restart"} {
		wantError(t, e.req("POST", "/api/hosts/local/stacks/pilot/"+op), 409, stackOwnProjectMessage)
	}
	if n := len(e.runner.CallsOf("deploy")) + len(e.runner.CallsOf("act")); n != 0 {
		t.Fatalf("the runner was called %d times for BoxShip's own project", n)
	}
	lines := b2sLines(t, e.req("DELETE", "/api/hosts/local/stacks/pilot?volumes=1"))
	if lines[len(lines)-1].Type != stacks.LineDone || !strings.Contains(lines[0].Text, "Only the record was removed") {
		t.Fatalf("%+v", lines)
	}
	if len(e.runner.CallsOf("act")) != 0 || len(e.runner.CallsOf("remove-files")) != 0 {
		t.Fatal("removal touched the host")
	}
	// Online again, creating it is refused outright.
	wantError(t, e.send("POST", "/api/hosts/local/stacks", evil), 409, stackOwnProjectMessage+": choose another name")
}

// TestSecOwnProjectOnSameEngineWhileOffline: an offline host whose engine is
// shared with an online host refuses that host's BoxShip project name.
func TestSecOwnProjectOnSameEngineWhileOffline(t *testing.T) {
	const agentID = "dddddddddddd"
	fake := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}}
	self := fake.AddContainer(dockertest.Container{Name: "boxship", Labels: map[string]string{stacks.LabelProject: "pilot"}})
	e := b2sNewEnv(t, nil, "", func(d *Deps) {
		if _, err := d.Store.CreateHost(t.Context(), agentID, "twin"); err != nil {
			t.Fatal(err)
		}
		d.Hosts = &staticRegistry{
			hosts: []hosts.Host{
				{ID: hosts.LocalID, Name: "local", Kind: hosts.KindLocal, Status: hosts.Online, SelfContainerID: self,
					ProtectedContainerIDs: []string{self}, SameEngineAs: []string{agentID}},
				{ID: agentID, Name: "twin", Kind: hosts.KindAgent, Status: hosts.Offline, Error: "not connected", SameEngineAs: []string{hosts.LocalID}},
			},
			apis: map[string]docker.API{hosts.LocalID: fake, agentID: docker.Unavailable(errors.New("offline"))},
		}
	})
	wantError(t, e.send("POST", "/api/hosts/"+agentID+"/stacks", map[string]any{"name": "pilot", "compose": b2sCompose}), 409,
		stackOwnProjectMessage+": choose another name")
	if rec := e.send("POST", "/api/hosts/"+agentID+"/stacks", map[string]any{"name": "other", "compose": b2sCompose}); rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
