package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

func wantContainerBusy(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	var got struct{ Error, Code string }
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 409 || got.Code != "container-busy" || got.Error != "this container is being changed: try again when that ends" {
		t.Fatalf("%s: %d %s, want 409 container-busy", what, rec.Code, rec.Body)
	}
}

// pause stops the next update or pull at its registry login lookup: started
// is closed when it is there, resume lets it go on.
func (e *b2uEnv) pause(t *testing.T) (started chan struct{}, resume func()) {
	t.Helper()
	started, gate := make(chan struct{}), make(chan struct{})
	first := true
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onAuth = func() {
		e.mu.Lock()
		mine := first
		first = false
		e.mu.Unlock()
		if mine {
			close(started)
			<-gate
		}
	}
	return started, func() { close(gate) }
}

func waitStarted(t *testing.T, started chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the change did not start")
	}
}

const containersURL = "/api/hosts/local/containers/"

func (e *b2uEnv) update(t *testing.T, name string) string {
	t.Helper()
	return b2uJobID(t, e.send("POST", containersURL+name+"/update", `{"digest":"`+b2uD2+`"}`))
}

// noClaims checks that nothing is held any more.
func noClaims(t *testing.T) {
	t.Helper()
	containerClaims.Lock()
	defer containerClaims.Unlock()
	if len(containerClaims.m) != 0 {
		t.Fatalf("still claimed: %v", containerClaims.m)
	}
}

// While a container is updated nothing else replaces, removes or renames
// it: not the old one, not the new one that has its name by then.
func TestUpdateHoldsItsContainer(t *testing.T) {
	e := b2uNewEnv(t, "")
	id := e.addContainer("web", nil)
	e.addContainer("other", nil)
	spec := map[string]any{"spec": getSpec(t, e.env, "web")}
	started, resume := e.pause(t)
	job := e.update(t, "web")
	waitStarted(t, started)

	refused := func(ref string) {
		t.Helper()
		wantContainerBusy(t, "remove "+ref, e.req("DELETE", containersURL+ref+"?force=1"))
		wantContainerBusy(t, "stop and remove "+ref, e.req("DELETE", containersURL+ref+"?stop=1"))
		wantContainerBusy(t, "rename "+ref, e.send("POST", containersURL+ref+"/rename", `{"name":"x"}`))
		wantContainerBusy(t, "edit "+ref, e.send("POST", containersURL+ref+"/recreate", spec))
		wantContainerBusy(t, "update "+ref, e.send("POST", containersURL+ref+"/update", `{"digest":"`+b2uD2+`"}`))
	}
	refused("web")
	refused(id)
	// As it is in the middle: the old one has a temporary name, a new one
	// has the name; for a moment nobody has it.
	ctx := context.Background()
	if err := e.fake.RenameContainer(ctx, id, "web-bs-old-12345678"); err != nil {
		t.Fatal(err)
	}
	refused(id)
	wantContainerBusy(t, "take the name", e.send("POST", containersURL+"other/rename", `{"name":"web"}`))
	wantContainerBusy(t, "create with the name", e.send("POST", "/api/hosts/local/containers", `{"spec":{"image":"nginx:1.27","name":"web"},"pull":"never"}`))
	fresh := e.addContainer("web", nil)
	refused(fresh)
	if err := e.fake.RemoveContainer(ctx, fresh, true, false); err != nil {
		t.Fatal(err)
	}
	if err := e.fake.RenameContainer(ctx, id, "web"); err != nil {
		t.Fatal(err)
	}
	// Another container is free, and so is what replaces nothing.
	wantCode(t, e.send("POST", containersURL+"other/rename", `{"name":"other2"}`), 204)
	wantCode(t, e.req("POST", containersURL+"web/restart"), 204)

	resume()
	if j := b2uWait(t, e.h, e.session(), job); j.Status != updates.JobDone {
		t.Fatalf("job %+v", j)
	}
	noClaims(t)
	wantCode(t, e.send("POST", containersURL+"web/rename", `{"name":"web2"}`), 204)
	wantCode(t, e.req("DELETE", containersURL+"web2?force=1"), 204)
	noClaims(t)
}

// The same during an edit, also for the name the container gets.
func TestEditHoldsItsContainer(t *testing.T) {
	e := b2uNewEnv(t, "")
	id := e.addContainer("web", nil)
	e.addContainer("other", nil)
	spec := getSpec(t, e.env, "web")
	spec.Name = "site"
	started, resume := e.pause(t)
	done := make(chan *httptest.ResponseRecorder)
	go func() {
		done <- e.send("POST", containersURL+"web/recreate", map[string]any{"spec": spec, "pull": "always"})
	}()
	waitStarted(t, started)
	wantContainerBusy(t, "remove", e.req("DELETE", containersURL+id+"?force=1"))
	wantContainerBusy(t, "rename", e.send("POST", containersURL+"web/rename", `{"name":"x"}`))
	wantContainerBusy(t, "update", e.send("POST", containersURL+"web/update", `{"digest":"`+b2uD2+`"}`))
	wantContainerBusy(t, "take the new name", e.send("POST", containersURL+"other/rename", `{"name":"site"}`))
	resume()
	wantCode(t, <-done, 200)
	noClaims(t)
}

// Every way a change can end lets go of the container.
func TestClaimsAreReleased(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.addContainer("web", map[string]string{stacks.LabelProject: "ext"})
	free := func(what string) {
		t.Helper()
		noClaims(t)
		if rec := e.send("POST", containersURL+"web/rename", `{"name":"web"}`); rec.Code == 409 && strings.Contains(rec.Body.String(), "-busy") {
			t.Fatalf("after %s: %s", what, rec.Body)
		}
	}
	// The job cannot start.
	j, err := e.jobs.Start(context.Background(), updates.JobContainer, "local", "x", 0)
	if err != nil {
		t.Fatal(err)
	}
	b2uWant(t, e.send("POST", containersURL+"web/update", `{"digest":"`+b2uD2+`"}`), 409, updates.ErrHostBusy.Error())
	j.Finish(updates.JobDone, nil)
	free("a refused update")

	// The update panics.
	e.mu.Lock()
	e.onAuth = func() { panic("boom") }
	e.mu.Unlock()
	if j := b2uWait(t, e.h, e.session(), e.update(t, "web")); j.Status != updates.JobFailed {
		t.Fatalf("job %+v", j)
	}
	free("a panic")

	// The browser leaves during the download of an edit.
	started, resume := e.pause(t)
	ctx, cancel := context.WithCancel(context.Background())
	body, _ := json.Marshal(map[string]any{"spec": getSpec(t, e.env, "web"), "pull": "always"})
	req := httptest.NewRequest("POST", containersURL+"web/recreate", strings.NewReader(string(body))).WithContext(ctx)
	req.Header.Set(csrfHeader, e.csrf)
	req.AddCookie(e.cookie)
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.h.ServeHTTP(httptest.NewRecorder(), req)
	}()
	waitStarted(t, started)
	cancel()
	resume()
	<-done
	e.mu.Lock()
	e.onAuth = nil
	e.mu.Unlock()
	free("a cancelled edit")

	// The host goes away: whatever is asked of it fails.
	lost := errors.New("connection lost")
	e.fake.Errs = map[string]error{"CreateContainer": lost, "ContainerAction:start": lost, "RemoveContainer": lost, "RenameContainer": lost}
	if j := b2uWait(t, e.h, e.session(), e.update(t, "web")); j.Status == updates.JobDone {
		t.Fatalf("job %+v", j)
	}
	noClaims(t)
	wantCode(t, e.req("DELETE", containersURL+"web?force=1"), 502)
	wantCode(t, e.send("POST", containersURL+"web/rename", `{"name":"y"}`), 502)
	noClaims(t)
}

// An external project is adopted while one of its containers is updated:
// the deploy waits. The other way round nothing starts either.
func TestUpdateHoldsAdoptedProject(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.addContainer("blog-web-1", map[string]string{stacks.LabelProject: "blog", stacks.LabelService: "web"})
	const stack = "/api/hosts/local/stacks/blog"
	const external = "/api/hosts/local/external-stacks/blog"
	started, resume := e.pause(t)
	job := e.update(t, "blog-web-1")
	waitStarted(t, started)

	wantStackBusy(t, "remove the project", e.req("DELETE", external), stackChangingMessage)
	wantCode(t, e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": "blog", "compose": b2sCompose, "env": "GREETING=hi\n", "adopt": true}), 201)
	for _, op := range []string{"/deploy", "/stop", "/restart"} {
		wantStackBusy(t, op, e.req("POST", stack+op), stackChangingMessage)
	}
	wantStackBusy(t, "remove the stack", e.req("DELETE", stack), stackChangingMessage)
	if n := len(e.runner.CallsOf("deploy")); n != 0 {
		t.Fatalf("%d deploys during the update", n)
	}
	resume()
	b2uWait(t, e.h, e.session(), job)
	noClaims(t)
	b2sLines(t, e.req("POST", stack+"/deploy"))
}

// Removing an external project and changing one of its containers exclude
// each other, and Update all takes the same claim.
func TestExternalRemoveAndUpdateAllClaims(t *testing.T) {
	e := newAccessEnv(t, nil)
	id := e.fake.AddContainer(dockertest.Container{Name: "ext-web-1", Labels: map[string]string{stacks.LabelProject: "ext"}})
	item := updates.AllItem{Kind: updates.JobContainer, Target: "ext-web-1", Container: id, Project: "ext"}
	release, err := e.s.claimItem("local", item)
	if err != nil {
		t.Fatal(err)
	}
	const url = "/api/hosts/local/external-stacks/ext"
	wantStackBusy(t, "remove", e.admin.do(e.h, "DELETE", url, ""), stackChangingMessage)
	if _, err := e.s.claimItem("local", item); !errors.Is(err, updates.ErrContainerBusy) {
		t.Fatalf("claimed twice: %v", err)
	}
	release()

	unlock, ok := e.s.lockStack("local", "ext")
	if !ok {
		t.Fatal("still held")
	}
	if _, err := e.s.claimItem("local", item); !errors.As(err, new(stackHeldError)) {
		t.Fatalf("claimed during an operation: %v", err)
	}
	noClaims(t) // a refused claim keeps nothing
	unlock()
	wantCode(t, e.admin.do(e.h, "DELETE", url, ""), 200)
	if _, err := e.fake.InspectContainer(context.Background(), id); !errors.Is(err, docker.ErrNotFound) {
		t.Fatalf("not removed: %v", err)
	}
	if len(e.s.stackState.busy)+len(e.s.stackState.changing) != 0 {
		t.Fatal("something is still held")
	}
}
