package server

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// changingRegistry is a Registry whose hosts a test can change.
type changingRegistry struct {
	mu   sync.Mutex
	list []hosts.Host
	apis map[string]docker.API
}

func (r *changingRegistry) List(context.Context) []hosts.Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.list)
}

func (r *changingRegistry) Get(_ context.Context, id string) (hosts.Host, docker.API, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, h := range r.list {
		if h.ID == id {
			return h, r.apis[id], nil
		}
	}
	return hosts.Host{}, nil, hosts.ErrUnknownHost
}

func (r *changingRegistry) change(fn func(r *changingRegistry)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(r)
}

type watchEnv struct {
	*accessEnv
	srv           *httptest.Server
	reg           *changingRegistry
	local, remote *dockertest.FakeAPI
	stop          func() // ends watchEngines and waits for it
}

var testEngineTiming = engineTiming{
	linger: 100 * time.Millisecond, poll: 50 * time.Millisecond, gap: 10 * time.Millisecond,
	quiet: 20 * time.Millisecond, longest: 80 * time.Millisecond,
	open: 5 * time.Second, retryMin: 20 * time.Millisecond, retryMax: 100 * time.Millisecond, stable: time.Minute,
}

func newWatchEnv(t *testing.T, timing engineTiming) *watchEnv {
	t.Helper()
	w := &watchEnv{}
	fake := func() *dockertest.FakeAPI {
		return &dockertest.FakeAPI{EventState: dockertest.EventState{EventsCh: make(chan docker.Event), EventsEnd: make(chan error)}}
	}
	w.local, w.remote = fake(), fake()
	w.reg = &changingRegistry{
		list: []hosts.Host{
			{ID: "local", Name: "local", Kind: hosts.KindLocal, Status: hosts.Online},
			{ID: remoteID, Name: "nas", Kind: hosts.KindAgent, Status: hosts.Offline, Error: "the agent is not connected"},
		},
		apis: map[string]docker.API{"local": w.local, remoteID: w.remote},
	}
	w.accessEnv, w.srv = liveEnv(t, func(d *Deps) { d.Hosts = w.reg })
	w.s.engines.timing = timing
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.s.watchEngines(ctx)
	}()
	w.stop = func() {
		cancel()
		<-done
		w.s.engines.wg.Wait()
	}
	t.Cleanup(w.stop)
	return w
}

// untilLive returns the first event that ok accepts.
func untilLive(t *testing.T, ch <-chan liveEvent, what string, ok func(liveEvent) bool) liveEvent {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev, open := <-ch:
			if !open {
				t.Fatalf("the stream ended before %s", what)
			}
			if ok(ev) {
				return ev
			}
		case <-deadline:
			t.Fatalf("no event: %s", what)
		}
	}
}

func isHost(id string, status hosts.Status, watching bool) func(liveEvent) bool {
	return func(ev liveEvent) bool {
		return ev.Type == "host" && ev.HostID == id && ev.Status == string(status) && ev.Watching != nil && *ev.Watching == watching
	}
}

var allKinds = []string{"container", "image", "network", "volume"}

func isEngineAll(id string) func(liveEvent) bool {
	return func(ev liveEvent) bool {
		return ev.Type == "engine" && ev.HostID == id && slices.Equal(ev.Kinds, allKinds) && ev.IDs == nil
	}
}

var cid = strings.Repeat("ab", 32)

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timeout: " + what)
		}
	}
}

func TestEngineEventsReachPages(t *testing.T) {
	w := newWatchEnv(t, testEngineTiming)
	w.exec(t, `INSERT INTO host_users VALUES (?, ?)`, remoteID, w.bobID)
	if n := w.local.Calls("Events"); n != 0 {
		t.Fatalf("%d event streams without a page", n)
	}
	admin, bob := liveStream(t, w.srv, w.admin), liveStream(t, w.srv, w.bob)
	untilLive(t, admin, "local is watched", isHost("local", hosts.Online, true))
	untilLive(t, admin, "everything of local", isEngineAll("local"))
	untilLive(t, bob, "nas is offline", isHost(remoteID, hosts.Offline, false))

	f := w.local.LastEventFilter()
	if !slices.Contains(f.Actions, "health_status") || !slices.Contains(f.Actions, "destroy") || slices.Contains(f.Actions, "exec_start") ||
		!slices.Equal(f.Types, allKinds) {
		t.Fatalf("filter %+v", f)
	}

	w.local.EventsCh <- docker.Event{Type: "container", Action: "die", ActorID: cid}
	w.local.EventsCh <- docker.Event{Type: "network", Action: "disconnect", ActorID: "n", Attributes: map[string]string{"container": cid, "type": "bridge"}}
	ev := untilLive(t, admin, "die", func(ev liveEvent) bool { return ev.Type == "engine" })
	if !reflect.DeepEqual(ev, liveEvent{Type: "engine", HostID: "local", Kinds: []string{"container", "network"}, IDs: []string{cid}}) {
		t.Fatalf("got %+v", ev)
	}

	// The agent connects: its status, its events, and only its users.
	w.reg.change(func(r *changingRegistry) { r.list[1].Status, r.list[1].Error = hosts.Online, "" })
	w.s.engines.poke()
	untilLive(t, bob, "nas is watched", isHost(remoteID, hosts.Online, true))
	untilLive(t, bob, "everything of nas", isEngineAll(remoteID))
	w.remote.EventsCh <- docker.Event{Type: "volume", Action: "create", ActorID: "data"}
	ev = untilLive(t, bob, "volume", func(ev liveEvent) bool { return ev.Type == "engine" })
	if ev.HostID != remoteID || !slices.Equal(ev.Kinds, []string{"volume"}) || ev.IDs != nil {
		t.Fatalf("got %+v", ev)
	}
	w.local.EventsCh <- docker.Event{Type: "container", Action: "start", ActorID: cid}
	noLive(t, bob)

	// A page that opens later is told the state at once.
	late := liveStream(t, w.srv, w.bob)
	if ev := nextLive(t, late); !isHost(remoteID, hosts.Online, true)(ev) {
		t.Fatalf("snapshot %+v", ev)
	}

	// The agent drops: its event stream is cancelled.
	w.reg.change(func(r *changingRegistry) { r.list[1].Status = hosts.Offline })
	w.s.engines.poke()
	untilLive(t, bob, "nas is gone", isHost(remoteID, hosts.Offline, false))
	waitFor(t, "nas stream cancelled", func() bool {
		cs := w.remote.EventContexts()
		return len(cs) > 0 && cs[len(cs)-1].Err() != nil
	})
}

func TestEngineStreamIsReopened(t *testing.T) {
	w := newWatchEnv(t, testEngineTiming)
	admin := liveStream(t, w.srv, w.admin)
	untilLive(t, admin, "all", isEngineAll("local"))
	for range 3 {
		w.local.EventsEnd <- errors.New("EOF")
		untilLive(t, admin, "not watched", isHost("local", hosts.Online, false))
		untilLive(t, admin, "watched again", isHost("local", hosts.Online, true))
		untilLive(t, admin, "all again", isEngineAll("local")) // what was missed in between
	}
}

// An engine that never accepts the subscription is given up and asked again.
func TestEngineStreamOpenLimit(t *testing.T) {
	timing := testEngineTiming
	timing.open = 30 * time.Millisecond
	w := newWatchEnv(t, timing)
	silent := &silentEvents{FakeAPI: w.local}
	w.reg.change(func(r *changingRegistry) { r.apis["local"] = silent })
	liveStream(t, w.srv, w.admin)
	waitFor(t, "a second try", func() bool { silent.mu.Lock(); defer silent.mu.Unlock(); return silent.n >= 2 })
}

type silentEvents struct {
	*dockertest.FakeAPI
	mu sync.Mutex
	n  int
}

func (s *silentEvents) Events(context.Context, docker.EventFilter) (<-chan docker.Event, <-chan error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	return make(chan docker.Event), make(chan error, 1)
}

// Nothing is read from any engine once the last page closed, and it starts
// again with the next one.
func TestEngineWatchStopsWithoutPages(t *testing.T) {
	w := newWatchEnv(t, testEngineTiming)
	admin := liveStream(t, w.srv, w.admin)
	untilLive(t, admin, "all", isEngineAll("local"))
	w.srv.CloseClientConnections()
	waitFor(t, "streams closed", func() bool { return w.s.live.count() == 0 })
	waitFor(t, "engine stream cancelled", func() bool { return w.local.EventContexts()[0].Err() != nil })
	w.s.engines.wg.Wait() // no goroutine is left
	waitFor(t, "hosts forgotten", func() bool { return len(w.s.engines.snapshot()) == 0 })
	n := w.local.Calls("Events")
	time.Sleep(150 * time.Millisecond)
	if got := w.local.Calls("Events"); got != n {
		t.Fatal("an engine was asked without a page")
	}
	again := liveStream(t, w.srv, w.admin)
	untilLive(t, again, "all again", isEngineAll("local"))
}

// A removed host's stream ends and it is forgotten.
func TestEngineWatchForgetsRemovedHost(t *testing.T) {
	w := newWatchEnv(t, testEngineTiming)
	admin := liveStream(t, w.srv, w.admin)
	untilLive(t, admin, "all", isEngineAll("local"))
	w.reg.change(func(r *changingRegistry) { r.list = r.list[1:] })
	waitFor(t, "cancelled", func() bool { return w.local.EventContexts()[0].Err() != nil })
	if s := w.s.engines.snapshot(); len(s) != 1 || s[0].HostID != remoteID {
		t.Fatalf("snapshot %+v", s)
	}
}

// A flood from a hostile agent becomes a few small messages.
func TestEngineFlood(t *testing.T) {
	timing := testEngineTiming
	timing.quiet, timing.longest = 250*time.Millisecond, time.Second
	w := newWatchEnv(t, timing)
	admin := liveStream(t, w.srv, w.admin)
	untilLive(t, admin, "all", isEngineAll("local"))
	started := time.Now()
	for i := range 5000 { // more than engineMaxPerSec
		w.local.EventsCh <- docker.Event{Type: "container", Action: "create", ActorID: fmt.Sprintf("%064x", i),
			Attributes: map[string]string{"name": "<script>"}}
	}
	took := time.Since(started)
	if took < time.Second {
		t.Errorf("5000 events were read in %v: no limit", took)
	}
	time.Sleep(1500 * time.Millisecond)
	n := 0
	for {
		select {
		case ev := <-admin:
			if ev.Type != "engine" {
				continue
			}
			if n++; len(ev.IDs) > engineMaxIDs || ev.IDs != nil && n > 1 {
				t.Fatalf("event %+v", ev)
			}
			continue
		default:
		}
		break
	}
	if limit := int((took+1500*time.Millisecond)/time.Second) + 1; n == 0 || n > limit {
		t.Fatalf("%d messages in %v, want 1 to %d", n, took, limit)
	}
}

func TestEngineChangeOf(t *testing.T) {
	ctr := func(action string, attrs map[string]string) docker.Event {
		return docker.Event{Type: "container", Action: action, ActorID: cid, Attributes: attrs}
	}
	for _, c := range []struct {
		name string
		ev   docker.Event
		want engineChange
		ok   bool
	}{
		{"start", ctr("start", nil), engineChange{kinds: kindContainer, id: cid}, true},
		{"destroy", ctr("destroy", nil), engineChange{kinds: kindContainer, id: cid, disk: true}, true},
		{"unhealthy", ctr("health_status: unhealthy", nil), engineChange{kinds: kindContainer, id: cid}, true},
		{"commit", ctr("commit", nil), engineChange{kinds: kindContainer | kindImage, id: cid, disk: true}, true},
		{"probe", ctr("health_status: running", nil), engineChange{}, false},
		{"exec", ctr("exec_start: sh -c true", nil), engineChange{}, false},
		{"exec die", ctr("exec_die", nil), engineChange{}, false},
		{"top", ctr("top", nil), engineChange{}, false},
		{"attach", ctr("attach", nil), engineChange{}, false},
		{"resize", ctr("resize", nil), engineChange{}, false},
		{"helper", ctr("create", map[string]string{docker.HelperLabel: "volume-browse"}), engineChange{}, false},
		{"updater", ctr("die", map[string]string{docker.HelperLabel: "self-update"}), engineChange{}, false},
		{"bad id", docker.Event{Type: "container", Action: "die", ActorID: "../../x"}, engineChange{kinds: kindContainer}, true},
		{"pull", docker.Event{Type: "image", Action: "pull", ActorID: "nginx"}, engineChange{kinds: kindImage, disk: true}, true},
		{"save", docker.Event{Type: "image", Action: "save"}, engineChange{}, false},
		{"mount", docker.Event{Type: "volume", Action: "mount"}, engineChange{}, false},
		{"prune", docker.Event{Type: "volume", Action: "prune"}, engineChange{kinds: kindVolume, disk: true}, true},
		{"connect", docker.Event{Type: "network", Action: "connect", Attributes: map[string]string{"container": cid, "type": "bridge"}},
			engineChange{kinds: kindNetwork | kindContainer, id: cid}, true},
		{"none network", docker.Event{Type: "network", Action: "connect", Attributes: map[string]string{"container": cid, "type": "null"}}, engineChange{}, false},
		{"network", docker.Event{Type: "network", Action: "create"}, engineChange{kinds: kindNetwork}, true},
		{"daemon", docker.Event{Type: "daemon", Action: "reload"}, engineChange{}, false},
		{"nonsense", docker.Event{Type: "x", Action: "create"}, engineChange{}, false},
	} {
		if got, ok := engineChangeOf(c.ev); got != c.want || ok != c.ok {
			t.Errorf("%s: got %+v %v, want %+v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// 250 ms of quiet, at the latest 1 s after the first change, never twice
// within a second.
func TestEngineChangesTiming(t *testing.T) {
	c := &engineChanges{quiet: 250 * time.Millisecond, longest: time.Second}
	t0 := time.Unix(1000, 0)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	due := func(want int) {
		t.Helper()
		if got, ok := c.due(); !ok || !got.Equal(at(want)) {
			t.Fatalf("due %v %v, want %v", got.Sub(t0), ok, at(want).Sub(t0))
		}
	}
	if _, ok := c.due(); ok {
		t.Fatal("due without a change")
	}
	id := func(i int) string { return fmt.Sprintf("%064x", i) }
	c.add(at(0), engineChange{kinds: kindContainer, id: id(1)})
	due(250)
	for ms := 100; ms <= 900; ms += 100 {
		c.add(at(ms), engineChange{kinds: kindContainer, id: id(ms % 300)})
	}
	due(1000)
	ev, disk := c.take(at(1000))
	if len(ev.IDs) != 4 || !slices.Equal(ev.Kinds, []string{"container"}) || disk {
		t.Fatalf("%+v %v", ev, disk)
	}
	c.add(at(1100), engineChange{kinds: kindImage, disk: true})
	due(2000)
	if ev, disk := c.take(at(2000)); ev.IDs != nil || !slices.Equal(ev.Kinds, []string{"image"}) || !disk {
		t.Fatalf("%+v %v", ev, disk)
	}
	for i := range engineMaxIDs {
		c.add(at(5000), engineChange{kinds: kindContainer, id: id(i)})
	}
	due(5250)
	if len(c.ids) != engineMaxIDs {
		t.Fatalf("%d ids", len(c.ids))
	}
	c.add(at(5000), engineChange{kinds: kindContainer, id: id(100)})
	c.add(at(5000), engineChange{kinds: kindContainer, id: id(1)})
	if ev, _ := c.take(at(5250)); ev.IDs != nil {
		t.Fatalf("too many IDs must mean any, got %d", len(ev.IDs))
	}
}
