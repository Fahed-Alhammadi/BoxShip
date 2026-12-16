package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// m6Routes are the Milestone 6 routes and who may use them.
var m6Routes = []struct {
	method, route string
	admin         bool // admin only
	host          bool // resolves {hostID} with hostFor
}{
	{"GET", "/api/updates/summary", false, false},
	{"POST", "/api/updates/check", true, false},
	{"GET", "/api/hosts/{hostID}/updates", false, true},
	{"POST", "/api/hosts/{hostID}/updates/check", false, true},
	{"POST", "/api/hosts/{hostID}/updates/check-image", false, true},
	{"POST", "/api/hosts/{hostID}/updates/ignore", false, true},
	{"DELETE", "/api/hosts/{hostID}/updates/ignore", false, true},
	{"PUT", "/api/hosts/{hostID}/updates/auto", true, true},
	{"POST", "/api/hosts/{hostID}/containers/{id}/update", false, true},
	{"POST", "/api/hosts/{hostID}/containers/{id}/rollback", false, true},
	{"DELETE", "/api/hosts/{hostID}/containers/{id}/rollback", false, true},
	{"POST", "/api/hosts/{hostID}/stacks/{name}/update", false, true},
	{"POST", "/api/hosts/{hostID}/stacks/{name}/rollback", false, true},
	{"DELETE", "/api/hosts/{hostID}/stacks/{name}/rollback", false, true},
	{"GET", "/api/hosts/{hostID}/updates/plan", false, true},
	{"POST", "/api/hosts/{hostID}/updates/all", false, true},
	{"GET", "/api/hosts/{hostID}/updates/jobs", false, true},
	{"GET", "/api/updates/jobs/{jobID}", false, false},
	{"GET", "/api/system/update", true, false},
	{"POST", "/api/system/update/check", true, false},
	{"POST", "/api/system/update", true, false},
	{"POST", "/api/hosts/{hostID}/agent/update", true, true},
	{"POST", "/api/agents/update", true, false},
}

func m6Path(route, hostID string) string {
	p := strings.Replace(route, "{hostID}", hostID, 1)
	p = strings.Replace(p, "{jobID}", "0123456789abcdef", 1)
	p = strings.Replace(p, "{id}", "web", 1)
	return strings.Replace(p, "{name}", "blog", 1)
}

func TestUpdateRoutesRegistered(t *testing.T) {
	e := newAccessEnv(t, nil)
	var got []string
	_ = chi.Walk(e.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		got = append(got, method+" "+route)
		return nil
	})
	for _, rt := range m6Routes {
		if !slices.Contains(got, rt.method+" "+rt.route) {
			t.Errorf("route %s %s missing", rt.method, rt.route)
		}
	}
}

// TestUpdateRoutesAccess: every Milestone 6 route checks access before it
// does anything. Without the update services wired (this env), the real
// handlers answer 503; an unfinished stub would answer 501.
func TestUpdateRoutesAccess(t *testing.T) {
	e := newAccessEnv(t, nil)
	before := len(e.fake.Recorded())
	for _, rt := range m6Routes {
		path := m6Path(rt.route, "local")
		rec := e.bob.do(e.h, rt.method, path, `{}`)
		switch {
		case rt.admin:
			if rec.Code != 403 || !strings.Contains(rec.Body.String(), "admin only") {
				t.Errorf("bob %s %s: %d %s, want 403", rt.method, path, rec.Code, rec.Body)
			}
		case rt.host:
			if !isUnknownHost(rec) {
				t.Errorf("bob without access %s %s: %d %s, want unknown host", rt.method, path, rec.Code, rec.Body)
			}
		default:
			if !notWired(rec.Code) {
				t.Errorf("bob %s %s: %d %s", rt.method, path, rec.Code, rec.Body)
			}
		}
		if rec := e.admin.do(e.h, rt.method, path, `{}`); !notWired(rec.Code) {
			t.Errorf("admin %s %s: %d %s, want 503 (not wired)", rt.method, path, rec.Code, rec.Body)
		}
		if rt.host {
			if rec := e.admin.do(e.h, rt.method, m6Path(rt.route, "zzzzzzzzzzzz"), `{}`); !isUnknownHost(rec) {
				t.Errorf("admin unknown host %s %s: %d", rt.method, rt.route, rec.Code)
			}
		}
	}
	// With access to the host, users reach the host routes that are not
	// admin only.
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	for _, rt := range m6Routes {
		if !rt.host || rt.admin {
			continue
		}
		path := m6Path(rt.route, "local")
		if rec := e.bob.do(e.h, rt.method, path, `{}`); !notWired(rec.Code) {
			t.Errorf("bob with access %s %s: %d %s", rt.method, path, rec.Code, rec.Body)
		}
	}
	if calls := e.fake.Recorded()[before:]; len(calls) != 0 {
		t.Fatalf("the stubs called the engine: %v", calls)
	}
	// Invalid job IDs are 404.
	for _, id := range []string{"x", "0123456789ABCDEF", "0123456789abcdef0"} {
		if rec := e.admin.do(e.h, "GET", "/api/updates/jobs/"+id, ""); rec.Code != 404 {
			t.Errorf("job %q: %d", id, rec.Code)
		}
	}
	// State-changing routes need the CSRF header.
	rec := do(e.h, "POST", "/api/hosts/local/updates/check", `{}`, nil, e.admin.cookie)
	if rec.Code != 403 {
		t.Fatalf("no CSRF: %d", rec.Code)
	}
}

// notWired: the answer of a real handler whose update service is nil (503),
// or of a body/ID check that runs first (400). Never 501: every route is built.
func notWired(code int) bool { return code == 503 || code == 400 }
