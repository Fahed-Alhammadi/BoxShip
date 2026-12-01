package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

func settingsBody(t *testing.T, v settings.Server) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestServerSettingsRequireAdmin(t *testing.T) {
	var st *store.Store
	h := newTestHandler(t, func(d *Deps) { st = d.Store })
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(context.Background(), "viewer", hash, false); err != nil {
		t.Fatal(err)
	}
	rec := login(h, "viewer", testPassword, nil)
	if rec.Code != 200 {
		t.Fatalf("login %d", rec.Code)
	}
	var s struct{ CSRFToken string }
	_ = json.Unmarshal(rec.Body.Bytes(), &s)
	c := sessionCookie(t, rec)
	wantError(t, do(h, "GET", "/api/settings/server", "", nil, c), 403, "admin only")
	wantError(t, do(h, "PUT", "/api/settings/server", settingsBody(t, settings.Defaults()), map[string]string{csrfHeader: s.CSRFToken}, c), 403, "admin only")
	wantError(t, do(h, "GET", "/api/settings/server", "", nil), 401, "not signed in")
}

func TestServerSettingsGetPut(t *testing.T) {
	e := newEnv(t, nil)
	rec := e.req("GET", "/api/settings/server")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got serverSettingsJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Values != settings.Defaults() || got.Defaults != settings.Defaults() ||
		got.Bounds["sessionTtlHours"] != [2]int{1, 720} || len(got.LogLevels) != 4 {
		t.Fatalf("got %+v", got)
	}
	v := settings.Defaults()
	v.UploadLimitMB = 10
	v.LogLevel = "debug"
	rec = do(e.h, "PUT", "/api/settings/server", settingsBody(t, v), map[string]string{csrfHeader: e.csrf}, e.cookie)
	if rec.Code != 200 {
		t.Fatalf("put %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(e.req("GET", "/api/settings/server").Body.Bytes(), &got)
	if got.Values != v {
		t.Fatalf("after put %+v", got.Values)
	}
}

func TestServerSettingsPutValidation400WithField(t *testing.T) {
	e := newEnv(t, nil)
	v := settings.Defaults()
	v.LoginMaxFailures = 2
	rec := do(e.h, "PUT", "/api/settings/server", settingsBody(t, v), map[string]string{csrfHeader: e.csrf}, e.cookie)
	var body map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != 400 || body["field"] != "loginMaxFailures" || body["error"] == "" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	rec = do(e.h, "PUT", "/api/settings/server", `{"sessionTtlHours":1,"bogus":1}`, map[string]string{csrfHeader: e.csrf}, e.cookie)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid request body") {
		t.Fatalf("unknown field: %d %s", rec.Code, rec.Body)
	}
}

func TestServerSettingsPutNeedsCSRF(t *testing.T) {
	e := newEnv(t, nil)
	v := settings.Defaults()
	v.SessionTTLHours = 2
	wantError(t, do(e.h, "PUT", "/api/settings/server", settingsBody(t, v), nil, e.cookie), 403, "invalid csrf token")
	wantError(t, do(e.h, "PUT", "/api/settings/server", settingsBody(t, v), map[string]string{csrfHeader: "wrong"}, e.cookie), 403, "invalid csrf token")
}

// A shorter session length applies to the next sign-in without a restart,
// and does not end the current session.
func TestCookieMaxAgeFollowsTTL(t *testing.T) {
	e := newEnv(t, nil)
	if e.cookie.MaxAge != 7*24*3600 {
		t.Fatalf("default Max-Age %d", e.cookie.MaxAge)
	}
	v := settings.Defaults()
	v.SessionTTLHours = 1
	if rec := do(e.h, "PUT", "/api/settings/server", settingsBody(t, v), map[string]string{csrfHeader: e.csrf}, e.cookie); rec.Code != 200 {
		t.Fatalf("put %d %s", rec.Code, rec.Body)
	}
	rec := login(e.h, "admin", testPassword, nil)
	if c := sessionCookie(t, rec); c.MaxAge != 3600 {
		t.Fatalf("new Max-Age %d, want 3600", c.MaxAge)
	}
	if rec := e.req("GET", "/api/auth/me"); rec.Code != 200 {
		t.Fatalf("current session ended: %d", rec.Code)
	}
}

// Login limits come from the settings on every attempt.
func TestLoginLimitFollowsSettings(t *testing.T) {
	e := newEnv(t, nil)
	v := settings.Defaults()
	v.LoginMaxFailures = 3
	if rec := do(e.h, "PUT", "/api/settings/server", settingsBody(t, v), map[string]string{csrfHeader: e.csrf}, e.cookie); rec.Code != 200 {
		t.Fatalf("put %d %s", rec.Code, rec.Body)
	}
	for i := range 3 {
		if rec := login(e.h, "admin", "wrong", nil); rec.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	if rec := login(e.h, "admin", "wrong", nil); rec.Code != 429 {
		t.Fatalf("4th attempt %d, want 429", rec.Code)
	}
}

// An older client that sends only the Milestone 3 fields keeps the
// Milestone 4 values; the new fields are validated like the others.
func TestServerSettingsPartialPutKeepsOtherFields(t *testing.T) {
	e := newEnv(t, nil)
	put := func(body string) (int, string) {
		rec := do(e.h, "PUT", "/api/settings/server", body, map[string]string{csrfHeader: e.csrf}, e.cookie)
		return rec.Code, rec.Body.String()
	}
	if code, body := put(`{"templatesUrl":"https://t.example.com/l.json","fetchPrivateNetworks":true,"stackFileLimitKb":64}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if code, body := put(`{"sessionTtlHours":2,"loginMaxFailures":5,"loginWindowMinutes":15,"logLevel":"info","uploadLimitMb":2048,"volumeDownloadLimitMb":10,"consoleIdleMinutes":30,"agentJoinTokenHours":24}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var got serverSettingsJSON
	_ = json.Unmarshal(e.req("GET", "/api/settings/server").Body.Bytes(), &got)
	if got.Values.SessionTTLHours != 2 || got.Values.TemplatesURL != "https://t.example.com/l.json" ||
		!got.Values.FetchPrivateNetworks || got.Values.StackFileLimitKB != 64 {
		t.Fatalf("values %+v", got.Values)
	}
	if got.Bounds["stackFileLimitKb"] != [2]int{16, 4096} {
		t.Fatalf("bounds %v", got.Bounds)
	}
	code, body := put(`{"templatesUrl":"http://t.example.com"}`)
	if code != 400 || !strings.Contains(body, `"field":"templatesUrl"`) {
		t.Fatalf("http URL: %d %s", code, body)
	}
}
