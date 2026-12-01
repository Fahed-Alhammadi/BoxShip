package hosts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// fakeRemote is a Remote with fixed hosts.
type fakeRemote struct {
	hosts []Host
	apis  map[string]docker.API
}

func (f *fakeRemote) List(context.Context) []Host { return append([]Host(nil), f.hosts...) }

func (f *fakeRemote) Get(_ context.Context, id string) (Host, docker.API, error) {
	for _, h := range f.hosts {
		if h.ID == id {
			return h, f.apis[id], nil
		}
	}
	return Host{}, nil, ErrUnknownHost
}

var (
	selfLocal = strings.Repeat("1", 64)
	selfA     = strings.Repeat("a", 64)
	selfB     = strings.Repeat("b", 64)
)

func newLocal(engineID string) (*Local, *dockertest.FakeAPI) {
	f := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}, InfoResult: docker.HostInfo{ID: engineID}}
	return NewLocal(f, "server", selfLocal), f
}

func TestMultiListsLocalThenRemote(t *testing.T) {
	l, _ := newLocal("")
	r := &fakeRemote{hosts: []Host{
		{ID: "zzzzzzzzzzzz", Name: "nas", Kind: KindAgent, Status: Online},
		{ID: "aaaaaaaaaaaa", Name: "Backup", Kind: KindAgent, Status: Offline},
		{ID: "bbbbbbbbbbbb", Name: "web", Kind: KindAgent, Status: Pending},
	}}
	hs := NewMulti(l, r).List(context.Background())
	var ids []string
	for _, h := range hs {
		ids = append(ids, h.ID)
	}
	if !slices.Equal(ids, []string{"local", "aaaaaaaaaaaa", "zzzzzzzzzzzz", "bbbbbbbbbbbb"}) {
		t.Fatalf("order %v", ids)
	}
	if hs[0].Name != "server" || hs[0].Kind != KindLocal {
		t.Fatalf("local %+v", hs[0])
	}
	// Without a remote, only the local host.
	if hs := NewMulti(l, nil).List(context.Background()); len(hs) != 1 {
		t.Fatalf("local only: %+v", hs)
	}
}

func TestMultiGetRoutesById(t *testing.T) {
	l, lf := newLocal("")
	rf := &dockertest.FakeAPI{}
	r := &fakeRemote{hosts: []Host{{ID: "aaaaaaaaaaaa", Name: "nas", Kind: KindAgent, Status: Online}},
		apis: map[string]docker.API{"aaaaaaaaaaaa": rf}}
	m := NewMulti(l, r)
	ctx := context.Background()
	h, api, err := m.Get(ctx, "local")
	if err != nil || h.ID != "local" || api != docker.API(lf) {
		t.Fatalf("local: %+v %v", h, err)
	}
	h, api, err = m.Get(ctx, "aaaaaaaaaaaa")
	if err != nil || h.Name != "nas" || api != docker.API(rf) {
		t.Fatalf("remote: %+v %v", h, err)
	}
	if _, _, err := m.Get(ctx, "cccccccccccc"); !errors.Is(err, ErrUnknownHost) {
		t.Fatalf("unknown: %v", err)
	}
	if _, _, err := NewMulti(l, nil).Get(ctx, "aaaaaaaaaaaa"); !errors.Is(err, ErrUnknownHost) {
		t.Fatalf("no remote: %v", err)
	}
	// Own self container is always protected.
	h, _, _ = m.Get(ctx, "local")
	if !slices.Equal(h.ProtectedContainerIDs, []string{selfLocal}) || len(h.SameEngineAs) != 0 {
		t.Fatalf("local protection %+v", h)
	}
}

func TestMultiProtectsAcrossSameEngine(t *testing.T) {
	l, _ := newLocal("ENGINE-1")
	r := &fakeRemote{hosts: []Host{
		{ID: "aaaaaaaaaaaa", Name: "same", Kind: KindAgent, Status: Online, EngineID: "ENGINE-1", SelfContainerID: selfA},
		{ID: "bbbbbbbbbbbb", Name: "other", Kind: KindAgent, Status: Online, EngineID: "ENGINE-2", SelfContainerID: selfB},
	}, apis: map[string]docker.API{"aaaaaaaaaaaa": &dockertest.FakeAPI{}, "bbbbbbbbbbbb": &dockertest.FakeAPI{}}}
	m := NewMulti(l, r)
	ctx := context.Background()
	byID := map[string]Host{}
	for _, h := range m.List(ctx) {
		byID[h.ID] = h
	}
	loc, same, other := byID["local"], byID["aaaaaaaaaaaa"], byID["bbbbbbbbbbbb"]
	if !loc.IsProtected(selfLocal) || !loc.IsProtected(selfA) || loc.IsProtected(selfB) {
		t.Fatalf("local protects %v", loc.ProtectedContainerIDs)
	}
	if !same.IsProtected(selfA) || !same.IsProtected(selfLocal) {
		t.Fatalf("same-engine host protects %v", same.ProtectedContainerIDs)
	}
	if !slices.Equal(other.ProtectedContainerIDs, []string{selfB}) || len(other.SameEngineAs) != 0 {
		t.Fatalf("other host %+v", other)
	}
	if !slices.Equal(loc.SameEngineAs, []string{"aaaaaaaaaaaa"}) || !slices.Equal(same.SameEngineAs, []string{"local"}) {
		t.Fatalf("sameEngineAs %v / %v", loc.SameEngineAs, same.SameEngineAs)
	}
	// Get carries the same fields.
	h, _, _ := m.Get(ctx, "aaaaaaaaaaaa")
	if !h.IsProtected(selfLocal) || !slices.Equal(h.SameEngineAs, []string{"local"}) {
		t.Fatalf("Get %+v", h)
	}
	h, _, _ = m.Get(ctx, "local")
	if !h.IsProtected(selfA) {
		t.Fatalf("Get local %+v", h)
	}
}

func TestMultiNoInfoCallWithoutAgents(t *testing.T) {
	l, f := newLocal("ENGINE-1")
	NewMulti(l, &fakeRemote{}).List(context.Background())
	for _, c := range f.Recorded() {
		if c == "info" {
			t.Fatal("Info called with no agent hosts")
		}
	}
}

func TestLocalSetName(t *testing.T) {
	l, _ := newLocal("")
	ctx := context.Background()
	if h := l.List(ctx)[0]; h.Name != "server" {
		t.Fatalf("name %q", h.Name)
	}
	l.SetName("main")
	if h := l.List(ctx)[0]; h.Name != "main" { // also inside the ping cache window
		t.Fatalf("after SetName: %q", h.Name)
	}
}

func TestStripAdminFields(t *testing.T) {
	h := Host{ID: "x", Agent: &AgentInfo{Version: "0.3.0", Fingerprint: "SHA256:x", RemoteAddr: "1.2.3.4", FirstAddr: "1.2.3.4"}}
	s := h.StripAdminFields()
	if s.Agent.Fingerprint != "" || s.Agent.RemoteAddr != "" || s.Agent.FirstAddr != "" || s.Agent.Version != "0.3.0" {
		t.Fatalf("%+v", s.Agent)
	}
	if h.Agent.Fingerprint == "" {
		t.Fatal("original modified")
	}
}
