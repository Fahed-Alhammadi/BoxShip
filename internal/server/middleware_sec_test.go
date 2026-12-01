package server

import (
	"net/http/httptest"
	"testing"
)

// The path checks in front of the router compare the path chi routes on.
// A %-encoded spelling of an exempt path must not pass the check as the
// plain path: it gets the default treatment (a session is required).
func TestEncodedPublicPathNeedsSession(t *testing.T) {
	h := newTestHandler(t, nil)
	for _, p := range []string{"/api/h%65alth", "/api/agent/conn%65ct", "/api/auth/log%69n", "/api/agent%2Fconnect"} {
		if rec := do(h, "GET", p, "", nil); rec.Code != 401 {
			t.Errorf("GET %s without a session: %d %s", p, rec.Code, rec.Body)
		}
	}
	// The plain spellings stay public.
	if rec := do(h, "GET", "/api/health", "", nil); rec.Code != 200 {
		t.Fatalf("health %d", rec.Code)
	}
}

func TestMustChangeAllowedComparesRoutedPath(t *testing.T) {
	for _, c := range []struct {
		method, target string
		want           bool
	}{
		{"GET", "/api/auth/me", true},
		{"POST", "/api/auth/logout", true},
		{"POST", "/api/account/password", true},
		{"DELETE", "/api/account", true},
		{"GET", "/api/auth/m%65", false},
		{"POST", "/api/account%2Fpassword", false},
		{"GET", "/api/containers", false},
	} {
		r := httptest.NewRequest(c.method, c.target, nil)
		if got := mustChangeAllowed(r); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.method, c.target, got, c.want)
		}
	}
}

func TestRoutePathMatchesChi(t *testing.T) {
	for target, want := range map[string]string{
		"/api/health":                          "/api/health",
		"/api/h%65alth":                        "/api/h%65alth",
		"/api/hosts/local/images/sha256%3Aabc": "/api/hosts/local/images/sha256%3Aabc",
	} {
		if got := routePath(httptest.NewRequest("GET", target, nil)); got != want {
			t.Errorf("%s: %q, want %q", target, got, want)
		}
	}
}
