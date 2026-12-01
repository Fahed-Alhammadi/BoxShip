package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/stacks/stackstest"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

func TestStackRunnerSelection(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	const online, offline = "aaaaaaaaaaaa", "bbbbbbbbbbbb"
	keys := map[string]ed25519.PrivateKey{}
	for _, id := range []string{online, offline} {
		if _, err := st.CreateHost(ctx, id, "h-"+id); err != nil {
			t.Fatal(err)
		}
		_, key, _ := ed25519.GenerateKey(rand.Reader)
		sum := sha256.Sum256([]byte("tok-" + id))
		if err := st.SetJoinToken(ctx, id, sum[:], time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.EnrolAgent(ctx, sum[:], key.Public().(ed25519.PublicKey), time.Now()); err != nil {
			t.Fatal(err)
		}
		keys[id] = key
	}
	hub := hosts.NewHub(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(hub.CloseAll)
	p := tunnel.NewPair(t, tunnel.PairOptions{Key: keys[online]})
	hub.Attach(online, p.Server, hosts.AgentInfo{})

	local := &stackstest.FakeRunner{}
	remote := &stackstest.FakeRunner{}
	var gotClient *http.Client
	s := &server{Deps: Deps{Hub: hub, LocalStacks: local, RemoteStacks: func(c *http.Client) stacks.Runner {
		gotClient = c
		return remote
	}}}

	if r := s.stackRunner(hosts.Host{ID: hosts.LocalID, Kind: hosts.KindLocal}); r != local {
		t.Fatalf("local host: %T", r)
	}
	if r := s.stackRunner(hosts.Host{ID: online, Kind: hosts.KindAgent, Status: hosts.Online}); r != remote {
		t.Fatalf("online agent: %T", r)
	}
	if want, _ := hub.AgentHTTP(online); gotClient == nil || gotClient != want {
		t.Fatal("the remote runner did not get the agent's session client")
	}
	checkUnsupported := func(name string, r stacks.Runner, reason string) {
		t.Helper()
		info, err := r.Info(ctx)
		if err != nil || info.Enabled || !strings.Contains(info.Reason, reason) {
			t.Errorf("%s: info %+v %v", name, info, err)
		}
		if err := r.Deploy(ctx, "web", stacks.DeployRequest{}, stacks.Discard); !errors.Is(err, stacks.ErrUnavailable) {
			t.Errorf("%s: deploy %v", name, err)
		}
	}
	checkUnsupported("offline agent",
		s.stackRunner(hosts.Host{ID: offline, Kind: hosts.KindAgent, Status: hosts.Offline, Error: "the agent is not connected"}),
		"the agent is not connected")
	checkUnsupported("offline agent without error text",
		s.stackRunner(hosts.Host{ID: offline, Kind: hosts.KindAgent, Status: hosts.Offline}), "not connected")

	// The agent goes away: its runner is no longer the remote one.
	p.Server.Close(tunnel.CloseGoingAway, "bye")
	<-p.Server.Done()
	checkUnsupported("disconnected agent",
		s.stackRunner(hosts.Host{ID: online, Kind: hosts.KindAgent, Status: hosts.Offline, Error: "the agent is not connected"}),
		"not connected")

	// No local runner, no hub.
	bare := &server{}
	checkUnsupported("nil LocalStacks", bare.stackRunner(hosts.Host{ID: hosts.LocalID, Kind: hosts.KindLocal}), "no usable Docker socket")
	checkUnsupported("nil hub", bare.stackRunner(hosts.Host{ID: online, Kind: hosts.KindAgent, Error: "x"}), "x")
	if len(local.Calls()) != 0 || len(remote.Calls()) != 0 {
		t.Fatal("selection called a runner")
	}
}

// TestMilestone4StubRoutes: every Milestone 4 route exists from Phase A,
// with its access rule, so the areas only fill in handlers.
func TestMilestone4StubRoutes(t *testing.T) {
	e := newAccessEnv(t, nil)
	m4HostRoutes := [][2]string{
		{"GET", "/stacks"}, {"POST", "/stacks"}, {"POST", "/stacks/validate"},
		{"GET", "/stacks/web"}, {"PUT", "/stacks/web"}, {"DELETE", "/stacks/web?volumes=1&force=1"},
		{"POST", "/stacks/web/deploy"}, {"POST", "/stacks/web/stop"}, {"POST", "/stacks/web/start"}, {"POST", "/stacks/web/restart"},
		{"GET", "/external-stacks/legacy"}, {"DELETE", "/external-stacks/legacy?volumes=1"},
		{"POST", "/external-stacks/legacy/start"}, {"POST", "/external-stacks/legacy/stop"},
		{"POST", "/external-stacks/legacy/adopt-preview"},
		{"POST", "/templates/abc123/stack"},
	}
	// The chi walk of TestEveryHostRouteChecksAccess sees them all.
	walked := map[string]bool{}
	for _, rt := range hostRoutes(t, e.h, "local") {
		walked[rt[0]+" "+rt[1]] = true
	}
	for _, want := range []string{"GET /api/hosts/local/stacks", "POST /api/hosts/local/stacks/web/deploy",
		"POST /api/hosts/local/external-stacks/web/adopt-preview", "POST /api/hosts/local/templates/web/stack"} {
		if !walked[want] {
			t.Errorf("chi walk misses %s", want)
		}
	}
	for _, rt := range m4HostRoutes {
		path := "/api/hosts/local" + rt[1]
		if rec := e.bob.do(e.h, rt[0], path, `{}`); !isUnknownHost(rec) {
			t.Errorf("bob without access: %s %s → %d %s", rt[0], path, rec.Code, rec.Body)
		}
		// The routes are real now: a missing stack or template answers 404,
		// which is fine as long as it isn't the access check's "unknown host".
		if rec := e.admin.do(e.h, rt[0], path, `{}`); rec.Code != http.StatusNotImplemented && rec.Code/100 != 2 && rec.Code != 400 && rec.Code != 409 && (rec.Code != 404 || isUnknownHost(rec)) {
			t.Errorf("admin: %s %s → %d %s", rt[0], path, rec.Code, rec.Body)
		}
		if rec := e.admin.do(e.h, rt[0], "/api/hosts/zzzzzzzzzzzz"+rt[1], `{}`); !isUnknownHost(rec) {
			t.Errorf("unknown host: %s %s → %d", rt[0], rt[1], rec.Code)
		}
	}
	// Session-wide routes: everyone may list; changes are for admins.
	for _, c := range []struct {
		method, path string
		adminOnly    bool
	}{
		{"GET", "/api/registries", false},
		{"POST", "/api/registries", true},
		{"POST", "/api/registries/test", true},
		{"PATCH", "/api/registries/1", true},
		{"DELETE", "/api/registries/1", true},
		{"GET", "/api/templates", false},
		{"POST", "/api/templates/refresh", true},
	} {
		rec := e.bob.do(e.h, c.method, c.path, `{}`)
		if c.adminOnly && (rec.Code != 403 || !strings.Contains(rec.Body.String(), "admin only")) {
			t.Errorf("bob: %s %s → %d %s", c.method, c.path, rec.Code, rec.Body)
		}
		if !c.adminOnly && (rec.Code == 403 || rec.Code == 404 || rec.Code == 401) {
			t.Errorf("bob: %s %s → %d %s", c.method, c.path, rec.Code, rec.Body)
		}
		// 404 "registry not found" is a real answer for registry 1, which doesn't exist here.
		if rec := e.admin.do(e.h, c.method, c.path, `{}`); rec.Code == 403 || rec.Code == 405 || (rec.Code == 404 && !strings.Contains(rec.Body.String(), "registry not found")) {
			t.Errorf("admin: %s %s → %d %s", c.method, c.path, rec.Code, rec.Body)
		}
		// Signed out: 401 like every other route.
		if rec := do(e.h, c.method, c.path, `{}`, nil); rec.Code != 401 {
			t.Errorf("signed out: %s %s → %d", c.method, c.path, rec.Code)
		}
	}
}
