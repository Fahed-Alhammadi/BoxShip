package server

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// Every route with a method other than GET is in routeChanges: with what it
// publishes, or with the reason why it publishes nothing.
func TestEveryChangingRouteIsAnnounced(t *testing.T) {
	e := newAccessEnv(t, nil)
	seen := map[string]bool{}
	err := chi.Walk(e.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method == http.MethodGet || method == http.MethodHead {
			return nil
		}
		key := method + " " + route
		seen[key] = true
		if _, ok := routeChanges[key]; !ok {
			t.Errorf("%s is not in routeChanges (live_routes.go): say what other pages must refresh, or why nothing", key)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) < 80 {
		t.Fatalf("only %d changing routes found", len(seen))
	}
	for key, c := range routeChanges {
		if !seen[key] {
			t.Errorf("routeChanges has %s, which is not a route", key)
		}
		publishes := len(c.areas) > 0 || c.hosts || c.me || c.user || c.stack || c.updates || c.session
		if publishes == (c.why != "") {
			t.Errorf("%s: needs either something to publish or a reason, not both", key)
		}
	}
}

// types reads the next n events as "type" or "type:area".
func liveTypes(t *testing.T, ch <-chan liveEvent, n int) []string {
	t.Helper()
	var out []string
	for range n {
		ev := nextLive(t, ch)
		if ev.Area != "" {
			ev.Type += ":" + ev.Area
		}
		out = append(out, ev.Type)
	}
	return out
}

func wantTypes(t *testing.T, what string, ch <-chan liveEvent, want ...string) {
	t.Helper()
	got := liveTypes(t, ch, len(want))
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: got %v, want %v", what, got, want)
		}
	}
}

func TestChangesAreAnnounced(t *testing.T) {
	e, srv := liveEnv(t, nil)
	admin, bob := liveStream(t, srv, e.admin), liveStream(t, srv, e.bob)
	do := func(s session, method, path, body string, code int) {
		t.Helper()
		if rec := s.do(e.h, method, path, body); rec.Code != code {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
	}
	bobPath := "/api/users/" + strconv.FormatInt(e.bobID, 10)

	do(e.admin, "PATCH", "/api/hosts/"+remoteID, `{"name":"nas2"}`, 200)
	wantTypes(t, "rename host", admin, "hosts")
	wantTypes(t, "rename host", bob, "hosts")

	do(e.bob, "PATCH", "/api/account/profile", `{"firstName":"Bob"}`, 200)
	wantTypes(t, "profile", bob, "me")
	wantTypes(t, "profile", admin, "app:users")

	do(e.admin, "POST", "/api/teams", `{"name":"ops"}`, 201)
	wantTypes(t, "team", admin, "app:teams")
	do(e.admin, "PUT", "/api/teams/1/members/"+strconv.FormatInt(e.bobID, 10), ``, 200)
	wantTypes(t, "member", bob, "me", "hosts")
	wantTypes(t, "member", admin, "hosts", "app:teams", "app:users")
	// The members of a team hear of a change to the team's hosts, and of
	// its removal.
	do(e.admin, "DELETE", "/api/teams/1", ``, 204)
	wantTypes(t, "delete team", bob, "me", "hosts")
	wantTypes(t, "delete team", admin, "hosts", "app:teams", "app:users")

	do(e.admin, "PATCH", bobPath, `{"isAdmin":true}`, 200)
	wantTypes(t, "promoted", bob, "me", "hosts", "app:users") // an administrator from the first event on
	wantTypes(t, "promoted", admin, "hosts", "app:users")

	// Refused and read-only requests say nothing.
	do(e.admin, "PATCH", "/api/hosts/"+remoteID, `{"name":"/"}`, 400)
	do(e.admin, "POST", "/api/hosts/local/stacks/validate", `{"name":"a","compose":"services: {}"}`, 200)
	do(e.admin, "GET", "/api/users", ``, 200)
	noLive(t, admin)
	noLive(t, bob)
}

// A stack operation is announced when it starts and when it ends; a second
// one that is refused says nothing.
func TestStackOperationsAreAnnounced(t *testing.T) {
	e, srv := liveEnv(t, nil)
	admin := liveStream(t, srv, e.admin)
	yes, no := true, false
	release, ok := e.s.lockStack("local", "web")
	if !ok {
		t.Fatal("not locked")
	}
	wantLive(t, "start", admin, liveEvent{Type: "stack", HostID: "local", Name: "web", Running: &yes})
	if _, ok := e.s.lockStack("local", "web"); ok {
		t.Fatal("locked twice")
	}
	e.s.publishStack("local", "web") // saved by someone while it runs
	wantLive(t, "saved", admin, liveEvent{Type: "stack", HostID: "local", Name: "web", Running: &yes})
	release()
	wantLive(t, "end", admin, liveEvent{Type: "stack", HostID: "local", Name: "web", Running: &no})

	rec := e.admin.do(e.h, "POST", "/api/hosts/local/stacks", `{"name":"blog","compose":"services:\n  a:\n    image: nginx\n"}`)
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	wantLive(t, "created", admin, liveEvent{Type: "stack", HostID: "local", Name: "blog", Running: &no})
	noLive(t, admin)
}

// The own-updates event carries no host, so it is for administrators.
func TestIgnoredUpdateIsAnnounced(t *testing.T) {
	e, srv := liveEnv(t, func(d *Deps) {
		d.Updates = updates.New(updates.Config{Store: d.Store, Hosts: d.Hosts, Settings: d.Settings.Get, Logger: d.Logger})
	})
	admin := liveStream(t, srv, e.admin)
	no := false
	e.s.publishUpdates("local")
	wantLive(t, "updates", admin, liveEvent{Type: "check", HostID: "local", Checking: &no})
}
