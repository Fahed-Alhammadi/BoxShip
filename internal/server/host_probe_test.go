package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe/probetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

func TestHostProbeSelection(t *testing.T) {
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

	local := probetest.New(probetest.HostCounters(), hostprobe.Facts{})
	remote := probetest.New(probetest.HostCounters(), hostprobe.Facts{})
	var gotClient *http.Client
	s := &server{Deps: Deps{Hub: hub, LocalProbe: local, RemoteProbe: func(c *http.Client) hostprobe.Probe {
		gotClient = c
		return remote
	}}}

	if got := s.hostProbe(hosts.Host{ID: hosts.LocalID, Kind: hosts.KindLocal}); got != local {
		t.Fatalf("local host: %T", got)
	}
	if got := s.hostProbe(hosts.Host{ID: online, Kind: hosts.KindAgent, Status: hosts.Online}); got != remote {
		t.Fatalf("online agent: %T", got)
	}
	if want, _ := hub.AgentHTTP(online); gotClient == nil || gotClient != want {
		t.Fatal("the remote probe did not get the agent's session client")
	}
	checkUnsupported := func(name string, pr hostprobe.Probe, reason string) {
		t.Helper()
		_, err := pr.Counters(ctx)
		if !errors.Is(err, hostprobe.ErrUnavailable) || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: counters %v", name, err)
		}
		if _, err := pr.Facts(ctx); !errors.Is(err, hostprobe.ErrUnavailable) {
			t.Errorf("%s: facts %v", name, err)
		}
	}
	checkUnsupported("offline agent",
		s.hostProbe(hosts.Host{ID: offline, Kind: hosts.KindAgent, Status: hosts.Offline, Error: "the agent is not connected"}),
		"the agent is not connected")
	checkUnsupported("offline agent without error text",
		s.hostProbe(hosts.Host{ID: offline, Kind: hosts.KindAgent, Status: hosts.Offline}), "not connected")

	// The agent goes away: its probe is no longer the remote one.
	p.Server.Close(tunnel.CloseGoingAway, "bye")
	<-p.Server.Done()
	checkUnsupported("disconnected agent",
		s.hostProbe(hosts.Host{ID: online, Kind: hosts.KindAgent, Status: hosts.Offline, Error: "the agent is not connected"}),
		"not connected")

	// No local probe (not Linux), no hub.
	bare := &server{}
	checkUnsupported("nil LocalProbe", bare.hostProbe(hosts.Host{ID: hosts.LocalID, Kind: hosts.KindLocal}), "not running on Linux")
	checkUnsupported("nil hub", bare.hostProbe(hosts.Host{ID: online, Kind: hosts.KindAgent, Error: "x"}), "x")
	if local.CountersCalls() != 0 || remote.CountersCalls() != 0 {
		t.Fatal("selection called a probe")
	}
	// The exported form is the same choice (used by the collector).
	if got := SelectHostProbe(hosts.Host{ID: hosts.LocalID, Kind: hosts.KindLocal}, local, nil, nil); got != local {
		t.Fatalf("SelectHostProbe local: %T", got)
	}
}

// TestMilestone5StubRoutes: every Milestone 5 route exists from Phase A,
// with its access rule, so the areas only fill in handlers.
func TestMilestone5StubRoutes(t *testing.T) {
	e := newAccessEnv(t, nil)
	m5HostRoutes := [][2]string{
		{"GET", "/metrics?range=24h"}, {"GET", "/metrics/containers"}, {"GET", "/metrics/containers/web?range=1h"},
		{"GET", "/metrics/live"}, {"GET", "/gpus"}, {"GET", "/gpus?refresh=1"},
	}
	walked := map[string]bool{}
	for _, rt := range hostRoutes(t, e.h, "local") {
		walked[rt[0]+" "+rt[1]] = true
	}
	for _, want := range []string{"GET /api/hosts/local/metrics", "GET /api/hosts/local/metrics/containers",
		"GET /api/hosts/local/metrics/containers/web", "GET /api/hosts/local/metrics/live", "GET /api/hosts/local/gpus"} {
		if !walked[want] {
			t.Errorf("chi walk misses %s", want)
		}
	}
	for _, rt := range m5HostRoutes {
		path := "/api/hosts/local" + rt[1]
		if rec := e.bob.do(e.h, rt[0], path, ""); !isUnknownHost(rec) {
			t.Errorf("bob without access: %s %s → %d %s", rt[0], path, rec.Code, rec.Body)
		}
		if rec := e.admin.do(e.h, rt[0], path, ""); rec.Code != http.StatusNotImplemented && rec.Code/100 != 2 &&
			rec.Code != 400 && (rec.Code != 404 || isUnknownHost(rec)) {
			t.Errorf("admin: %s %s → %d %s", rt[0], path, rec.Code, rec.Body)
		}
		if rec := e.admin.do(e.h, rt[0], "/api/hosts/zzzzzzzzzzzz"+rt[1], ""); !isUnknownHost(rec) {
			t.Errorf("unknown host: %s %s → %d", rt[0], rt[1], rec.Code)
		}
		if rec := do(e.h, rt[0], path, "", nil); rec.Code != 401 {
			t.Errorf("signed out: %s %s → %d", rt[0], path, rec.Code)
		}
	}
	// Session-wide routes.
	rec := e.bob.do(e.h, "GET", "/api/metrics/summary", "")
	if rec.Code != 200 {
		t.Fatalf("summary for a user: %d %s", rec.Code, rec.Body)
	}
	var sum struct {
		Enabled  bool              `json:"enabled"`
		Interval int               `json:"interval"`
		Hosts    []json.RawMessage `json:"hosts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil || !sum.Enabled || sum.Interval != 60 || sum.Hosts == nil {
		t.Fatalf("summary %s %v", rec.Body, err)
	}
	if rec := e.bob.do(e.h, "DELETE", "/api/metrics", ""); rec.Code != 403 || !strings.Contains(rec.Body.String(), "admin only") {
		t.Errorf("bob deletes history: %d %s", rec.Code, rec.Body)
	}
	if rec := e.admin.do(e.h, "DELETE", "/api/metrics", ""); rec.Code == 403 || rec.Code == 404 || rec.Code == 405 {
		t.Errorf("admin deletes history: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/metrics/summary", "/api/metrics"} {
		for _, m := range []string{"GET", "DELETE"} {
			if rec := do(e.h, m, path, "", nil); rec.Code != 401 {
				t.Errorf("signed out: %s %s → %d", m, path, rec.Code)
			}
		}
	}
}

// TestBrandingPathsArePublic: exactly four /api paths answer GET without a
// session (the login page's branding, and whether it offers "Forgot
// password?"); changing them needs an admin; every other /api path still
// needs a session.
func TestBrandingPathsArePublic(t *testing.T) {
	want := []string{"/api/auth/options", "/api/branding", "/api/branding/favicon", "/api/branding/logo"}
	got := slices.Clone(publicReadPaths)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("publicReadPaths = %q, want exactly %q", got, want)
	}
	for _, p := range publicPaths {
		if strings.HasPrefix(p, "/api/branding") {
			t.Fatalf("branding path %s public for every method", p)
		}
	}

	e := newAccessEnv(t, nil)
	for _, p := range want {
		for _, m := range []string{"GET", "HEAD"} {
			rec := do(e.h, m, p, "", nil)
			if rec.Code == 401 || rec.Code == 403 {
				t.Errorf("signed out %s %s → %d", m, p, rec.Code)
			}
		}
	}
	rec := do(e.h, "GET", "/api/branding", "", nil)
	var text struct {
		AppName string `json:"appName"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &text) != nil || text.AppName != "BoxShip" {
		t.Fatalf("GET /api/branding: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("branding cache header %q", rec.Header().Get("Cache-Control"))
	}
	// Changes: signed out 401, user 403, admin passes the checks.
	changes := [][2]string{{"PUT", "/api/branding"}, {"PUT", "/api/branding/logo"}, {"PUT", "/api/branding/favicon"},
		{"DELETE", "/api/branding/logo"}, {"DELETE", "/api/branding/favicon"}}
	for _, c := range changes {
		if rec := do(e.h, c[0], c[1], `{}`, nil); rec.Code != 401 {
			t.Errorf("signed out %s %s → %d", c[0], c[1], rec.Code)
		}
		if rec := e.bob.do(e.h, c[0], c[1], `{}`); rec.Code != 403 {
			t.Errorf("user %s %s → %d %s", c[0], c[1], rec.Code, rec.Body)
		}
		if rec := e.admin.do(e.h, c[0], c[1], `{}`); rec.Code == 401 || rec.Code == 403 || rec.Code == 404 || rec.Code == 405 {
			t.Errorf("admin %s %s → %d %s", c[0], c[1], rec.Code, rec.Body)
		}
	}
	// Other paths under /api/branding, and look-alikes, need a session.
	for _, p := range []string{"/api/branding/other", "/api/branding/logo/x", "/api/branding/", "/api/brandings", "/api/branding/logo%2F..%2F..%2Fhosts"} {
		if rec := do(e.h, "GET", p, "", nil); rec.Code != 401 {
			t.Errorf("signed out GET %s → %d", p, rec.Code)
		}
	}

	// Every other GET route of the router needs a session.
	param := regexp.MustCompile(`\{[^}]+\}`)
	err := chi.Walk(e.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method != "GET" || !strings.HasPrefix(route, "/api/") {
			return nil
		}
		p := strings.ReplaceAll(param.ReplaceAllString(route, "local"), "/*", "/x")
		public := slices.Contains(publicPaths, p) || slices.Contains(publicReadPaths, p)
		if rec := do(e.h, "GET", p, "", nil); !public && rec.Code != 401 {
			t.Errorf("signed out GET %s → %d", p, rec.Code)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
