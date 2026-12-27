package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/stacks/stackstest"
)

const webStackBusy = "an operation is running on the stack web: try again when it ends"

func wantStackBusy(t *testing.T, what string, rec *httptest.ResponseRecorder, msg string) {
	t.Helper()
	var got struct{ Error, Code string }
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 409 || got.Error != msg || got.Code != "stack-busy" {
		t.Fatalf("%s: %d %s, want 409 stack-busy %q", what, rec.Code, rec.Body, msg)
	}
}

// While an operation runs on a stack, its containers are not recreated,
// removed or renamed; everything else goes on.
func TestStackOperationHoldsItsContainers(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.create(t, "web", b2sCompose, "")
	label := func(project string) map[string]string {
		return map[string]string{stacks.LabelProject: project, stacks.LabelService: "web"}
	}
	id := e.addContainer("web-web-1", label("web"))
	e.addContainer("alone", nil)
	e.addContainer("other-web-1", label("other"))
	spec := func(ref string) map[string]any {
		return map[string]any{"spec": getSpec(t, e.env, ref)}
	}
	const c = "/api/hosts/local/containers/"

	e.runner.Gate = make(chan struct{})
	e.runner.Started = make(chan stackstest.Call, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.req("POST", "/api/hosts/local/stacks/web/stop")
	}()
	select {
	case <-e.runner.Started:
	case <-time.After(5 * time.Second):
		t.Fatal("the operation did not start")
	}
	for _, ref := range []string{"web-web-1", id} {
		wantStackBusy(t, "edit", e.send("POST", c+ref+"/recreate", spec(ref)), webStackBusy)
		wantStackBusy(t, "remove", e.req("DELETE", c+ref+"?force=1"), webStackBusy)
		wantStackBusy(t, "stop and remove", e.req("DELETE", c+ref+"?stop=1"), webStackBusy)
		wantStackBusy(t, "rename", e.send("POST", c+ref+"/rename", `{"name":"x"}`), webStackBusy)
	}
	if d, err := e.fake.InspectContainer(context.Background(), "web-web-1"); err != nil || d.Summary.ID != id || d.Summary.State != "running" {
		t.Fatalf("a refused change touched the container: %+v %v", d.Summary, err)
	}
	// Not of this stack, or nothing that replaces a container.
	wantCode(t, e.send("POST", c+"alone/recreate", spec("alone")), 200)
	wantCode(t, e.send("POST", c+"other-web-1/rename", `{"name":"other-web-2"}`), 204)
	wantCode(t, e.req("DELETE", c+"other-web-2?force=1"), 204)
	wantCode(t, e.req("POST", c+"web-web-1/restart"), 204)
	wantCode(t, e.req("DELETE", c+"nope"), 404)

	close(e.runner.Gate)
	<-done
	wantCode(t, e.send("POST", c+"web-web-1/recreate", spec("web-web-1")), 200)
	wantCode(t, e.send("POST", c+"web-web-1/rename", `{"name":"web-web-9"}`), 204)
	wantCode(t, e.req("DELETE", c+"web-web-9?force=1"), 204)
}

// The other way round: no operation starts on a stack while one of its
// containers is being changed, and two containers can be changed at once.
func TestContainerChangeHoldsItsStack(t *testing.T) {
	e, srv := liveEnv(t, nil)
	admin := liveStream(t, srv, e.admin)
	one, ok1 := e.s.holdStack("local", "web")
	two, ok2 := e.s.holdStack("local", "web")
	if !ok1 || !ok2 {
		t.Fatal("two changes at once were refused")
	}
	rec := e.admin.do(e.h, "POST", "/api/hosts/local/stacks", `{"name":"web","compose":"services:\n  a:\n    image: nginx\n","adopt":true}`)
	wantCode(t, rec, 201)
	nextLive(t, admin) // created
	stop := func() *httptest.ResponseRecorder {
		return e.admin.do(e.h, "POST", "/api/hosts/local/stacks/web/stop", "")
	}
	wantStackBusy(t, "stop", stop(), stackChangingMessage)
	one()
	wantStackBusy(t, "stop", stop(), stackChangingMessage)
	if _, ok := e.s.lockStack(remoteID, "web"); !ok {
		t.Fatal("the same name on another host was refused")
	}
	nextLive(t, admin)
	two()
	release, ok := e.s.lockStack("local", "web")
	if !ok {
		t.Fatal("still refused after both changes ended")
	}
	if _, ok := e.s.holdStack("local", "web"); ok {
		t.Fatal("a change started during an operation")
	}
	release()
	if len(e.s.stackState.busy) != 1 || len(e.s.stackState.changing) != 0 {
		t.Fatalf("left over: %v %v", e.s.stackState.busy, e.s.stackState.changing)
	}
}

// A removal lets go of the stack when it is through.
func TestRemoveReleasesItsStack(t *testing.T) {
	e := newAccessEnv(t, nil)
	s := e.s
	id := e.fake.AddContainer(dockertest.Container{Name: "web-web-1", Labels: map[string]string{stacks.LabelProject: "web"}})
	release, ok := s.lockStack("local", "web")
	if !ok {
		t.Fatal("not locked")
	}
	rec := e.admin.do(e.h, "DELETE", "/api/hosts/local/containers/"+id+"?force=1", "")
	wantStackBusy(t, "remove", rec, webStackBusy)
	release()
	wantCode(t, e.admin.do(e.h, "DELETE", "/api/hosts/local/containers/"+id+"?force=1", ""), 204)
	if release, ok = s.lockStack("local", "web"); !ok {
		t.Fatal("the stack is still held after the removal")
	}
	release()
}

// A page opened in the middle of an operation hears of it at once, of
// hosts it may see only, and hears the end.
func TestNewStreamHearsRunningStacks(t *testing.T) {
	e, srv := liveEnv(t, nil)
	yes, no := true, false
	ev := func(host, name string, running *bool) liveEvent {
		return liveEvent{Type: "stack", HostID: host, Name: name, Running: running}
	}
	var release []func()
	for _, k := range [][2]string{{"local", "web"}, {"local", "blog"}, {remoteID, "nas"}} {
		r, ok := e.s.lockStack(k[0], k[1])
		if !ok {
			t.Fatal("not locked")
		}
		release = append(release, r)
	}
	admin, bob := liveStream(t, srv, e.admin), liveStream(t, srv, e.bob)
	want := []liveEvent{ev("local", "blog", &yes), ev("local", "web", &yes), ev(remoteID, "nas", &yes)}
	if remoteID < "local" {
		want = []liveEvent{want[2], want[0], want[1]}
	}
	wantLive(t, "admin", admin, want...)
	noLive(t, bob)
	release[0]()
	wantLive(t, "admin", admin, ev("local", "web", &no))

	// Bob gets access while the operation runs.
	rec := e.admin.do(e.h, "GET", "/api/users", "")
	var users []adminUserJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &users)
	for _, u := range users {
		if u.ID == e.bobID {
			body, _ := json.Marshal(map[string]any{"hostIds": []string{remoteID}, "version": u.HostsVersion})
			wantCode(t, e.admin.do(e.h, "PUT", "/api/users/"+jsonInt(e.bobID)+"/hosts", string(body)), 200)
		}
	}
	wantTypes(t, "bob", bob, "me", "hosts")
	wantLive(t, "bob", bob, ev(remoteID, "nas", &yes))
	release[2]()
	wantLive(t, "bob", bob, ev(remoteID, "nas", &no))
	release[1]()

	// Nothing runs: nothing is said.
	late := liveStream(t, srv, e.admin)
	noLive(t, late)
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Whatever order operations, saves and new streams come in, the last event
// about a stack is the truth: no page believes in an operation for ever.
func TestRunningStacksNeverStick(t *testing.T) {
	e, srv := liveEnv(t, nil)
	for range 10 {
		stop := make(chan struct{})
		saved := make(chan struct{})
		go func() {
			defer close(saved)
			for {
				select {
				case <-stop:
					return
				default:
					e.s.publishStack("local", "web")
					time.Sleep(time.Millisecond)
				}
			}
		}()
		release, ok := e.s.lockStack("local", "web")
		if !ok {
			t.Fatal("not locked")
		}
		ended := make(chan struct{})
		go func() { release(); close(ended) }()
		ch := liveStream(t, srv, e.admin)
		<-ended
		close(stop)
		<-saved
		e.s.live.publish(liveEvent{Type: "app", Area: "end", adminOnly: true})
		running := false
		for {
			ev := nextLive(t, ch)
			if ev.Area == "end" {
				break
			}
			if ev.Type == "stack" {
				running = *ev.Running
			}
		}
		if running {
			t.Fatal("the page still believes the operation runs")
		}
	}
}

// The end of an operation got lost and nothing else happens: the stream
// still gets its resync.
func TestLiveHubCatchUp(t *testing.T) {
	h := newLiveHub()
	sub, err := h.subscribe(1)
	if err != nil {
		t.Fatal(err)
	}
	h.catchUp(sub)
	for range liveBuffer + 1 {
		h.publish(liveEvent{Type: "job"})
	}
	h.catchUp(sub) // still full
	for range liveBuffer {
		if ev := <-sub.ch; ev.Type != "job" {
			t.Fatalf("got %+v", ev)
		}
	}
	h.catchUp(sub)
	if ev := <-sub.ch; ev.Type != "resync" || sub.lost {
		t.Fatalf("got %+v, lost %v", ev, sub.lost)
	}
	h.catchUp(sub)
	if len(sub.ch) != 0 {
		t.Fatal("a second resync")
	}
}

// After a resync the page forgot what runs: the stream says it again.
func TestResyncNamesRunningStacks(t *testing.T) {
	e, srv := liveEnv(t, nil)
	admin := liveStream(t, srv, e.admin)
	release, ok := e.s.lockStack("local", "web")
	if !ok {
		t.Fatal("not locked")
	}
	defer release()
	yes := true
	want := liveEvent{Type: "stack", HostID: "local", Name: "web", Running: &yes}
	wantLive(t, "start", admin, want)
	e.s.live.publish(resyncEvent)
	wantLive(t, "resync", admin, liveEvent{Type: "resync"}, want)
}

// An Update all that reaches a stack whose container is being changed says
// so; the automatic updates try again later.
func TestUpdateAllRefusesHeldStack(t *testing.T) {
	e := newAccessEnv(t, nil)
	wantCode(t, e.admin.do(e.h, "POST", "/api/hosts/local/stacks", `{"name":"web","compose":"services:\n  a:\n    image: nginx\n"}`), 201)
	release, _ := e.s.holdStack("local", "web")
	defer release()
	u, err := e.st.UserByID(context.Background(), e.adminID(t))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = e.s.prepareStackUpdate("local", u)(context.Background(), "web")
	if err == nil || !strings.Contains(err.Error(), stackChangingMessage) {
		t.Fatalf("got %v", err)
	}
}
