package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// b3Pass is the registry password the tests save; no response or log line
// may ever contain it.
const b3Pass = "s3cret-Registry-Pass!"

// b3Env is an accessEnv with a secret key, a captured log and the remote
// host's fake engine.
type b3Env struct {
	*accessEnv
	log    *syncBuffer
	logger *slog.Logger
	box    *secret.Box
	remote *dockertest.FakeAPI
	reg    *staticRegistry
	srv    *server
}

func b3NewEnv(t *testing.T, mutate func(*Deps)) *b3Env {
	t.Helper()
	box, err := secret.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	out := &b3Env{log: &syncBuffer{}, box: box}
	out.logger = slog.New(slog.NewTextHandler(out.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	out.accessEnv = newAccessEnv(t, func(d *Deps) {
		d.Secrets = box
		d.Logger = out.logger
		out.reg = d.Hosts.(*staticRegistry)
		out.remote = out.reg.apis[remoteID].(*dockertest.FakeAPI)
		if mutate != nil {
			mutate(d)
		}
	})
	t.Cleanup(func() {
		if strings.Contains(out.log.String(), b3Pass) {
			t.Errorf("the log contains the registry password:\n%s", out.log)
		}
	})
	return out
}

// b3Check fails when a response contains the password (or a "password"
// field).
func b3Check(t *testing.T, rec *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	if strings.Contains(rec.Body.String(), b3Pass) || strings.Contains(rec.Body.String(), `"password":`) {
		t.Fatalf("response leaks the password: %s", rec.Body)
	}
	return rec
}

func (e *b3Env) adminDo(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return b3Check(t, e.admin.do(e.h, method, path, body))
}

func (e *b3Env) bobDo(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return b3Check(t, e.bob.do(e.h, method, path, body))
}

// b3Add saves a registry as admin and returns it.
func (e *b3Env) b3Add(t *testing.T, name, kind, address, user string, shared bool) registryJSON {
	t.Helper()
	body := fmt.Sprintf(`{"name":%q,"kind":%q,"address":%q,"username":%q,"password":%q,"shared":%v}`,
		name, kind, address, user, b3Pass, shared)
	return b3Decode[registryJSON](t, e.adminDo(t, "POST", "/api/registries", body), http.StatusCreated)
}

func (e *b3Env) b3List(t *testing.T, s session) []registryJSON {
	t.Helper()
	return b3Decode[[]registryJSON](t, b3Check(t, s.do(e.h, "GET", "/api/registries", "")), http.StatusOK)
}

func TestRegistriesCreateAndList(t *testing.T) {
	e := b3NewEnv(t, nil)
	hub := e.b3Add(t, "Hub", "dockerhub", "", "me", false)
	if hub.Address != "docker.io" || !hub.HasPassword || hub.Shared || hub.Kind != "dockerhub" || hub.CreatedAt.IsZero() {
		t.Fatalf("hub %+v", hub)
	}
	gh := e.b3Add(t, "GitHub", "ghcr", "", "octo", true)
	if gh.Address != "ghcr.io" {
		t.Fatalf("ghcr %+v", gh)
	}
	v2 := e.b3Add(t, "Work", "v2", "https://Registry.Example.com:5000/", "ci", false)
	if v2.Address != "registry.example.com:5000" {
		t.Fatalf("v2 address %q", v2.Address)
	}
	if got := e.b3List(t, e.admin); len(got) != 3 {
		t.Fatalf("admin sees %+v", got)
	}
	got := e.b3List(t, e.bob)
	if len(got) != 1 || got[0].ID != gh.ID || !got[0].HasPassword {
		t.Fatalf("bob sees %+v", got)
	}
	// Sealed at rest: the row holds no clear text.
	var raw []byte
	if err := e.db.QueryRow(`SELECT secret FROM registries WHERE id = ?`, v2.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || bytes.Contains(raw, []byte(b3Pass)) {
		t.Fatalf("secret not sealed: %q", raw)
	}
}

func TestRegistriesCreateValidation(t *testing.T) {
	e := b3NewEnv(t, nil)
	e.b3Add(t, "Work", "v2", "registry.example.com", "ci", false)
	for _, c := range []struct {
		body  string
		code  int
		field string
	}{
		{`{"name":"","kind":"v2","address":"a.example.com","username":"u","password":"p"}`, 400, "name"},
		{`{"name":"../x","kind":"v2","address":"a.example.com","username":"u","password":"p"}`, 400, "name"},
		{`{"name":"x","kind":"quay","address":"a.example.com","username":"u","password":"p"}`, 400, "kind"},
		{`{"name":"x","kind":"v2","address":"","username":"u","password":"p"}`, 400, "address"},
		{`{"name":"x","kind":"v2","address":"https://user@a.example.com","username":"u","password":"p"}`, 400, "address"},
		{`{"name":"x","kind":"v2","address":"a.example.com/path","username":"u","password":"p"}`, 400, "address"},
		{`{"name":"x","kind":"ghcr","address":"quay.io","username":"u","password":"p"}`, 400, "address"},
		{`{"name":"x","kind":"v2","address":"a.example.com","username":"","password":"p"}`, 400, "username"},
		{`{"name":"x","kind":"v2","address":"a.example.com","username":"u","password":""}`, 400, "password"},
		{`{"name":"x","kind":"v2","address":"a.example.com","username":"u","password":"a\u0000b"}`, 400, "password"},
		{`{"name":"WORK","kind":"v2","address":"b.example.com","username":"u","password":"p"}`, 409, "name"},
		{`{"name":"Other","kind":"v2","address":"https://Registry.Example.com/","username":"u","password":"p"}`, 409, "address"},
	} {
		rec := e.adminDo(t, "POST", "/api/registries", c.body)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), `"field":"`+c.field+`"`) {
			t.Errorf("%s: %d %s, want %d on %s", c.body, rec.Code, rec.Body, c.code, c.field)
		}
	}
	// One login per address: Docker Hub aliases are the same address.
	e.b3Add(t, "Hub", "dockerhub", "", "me", false)
	rec := e.adminDo(t, "POST", "/api/registries", `{"name":"Hub 2","kind":"dockerhub","address":"index.docker.io","username":"u","password":"p"}`)
	b3Expect(t, rec, 409, `"field":"address"`)
}

// TestRegistryWritesNeedAdmin walks every /api/registries route: the user
// gets 403 for each change and the test endpoint, and nothing changes.
func TestRegistryWritesNeedAdmin(t *testing.T) {
	e := b3NewEnv(t, nil)
	reg := e.b3Add(t, "Shared", "ghcr", "", "octo", true)
	routes, ok := e.h.(chi.Routes)
	if !ok {
		t.Fatal("not a chi router")
	}
	n := 0
	err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/registries") || method == "GET" {
			return nil
		}
		n++
		p := strings.ReplaceAll(route, "{registryID}", fmt.Sprint(reg.ID))
		body := fmt.Sprintf(`{"name":"x","kind":"v2","address":"a.example.com","username":"u","password":"p","hostId":"local","id":%d}`, reg.ID)
		if rec := e.bobDo(t, method, p, body); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as user: %d %s", method, p, rec.Code, rec.Body)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("walked %d write routes, want 4", n)
	}
	if got := e.b3List(t, e.admin); len(got) != 1 || got[0].Name != "Shared" {
		t.Fatalf("changed by a user: %+v", got)
	}
	if len(e.fake.Logins()) != 0 {
		t.Fatalf("user triggered a login: %v", e.fake.Logins())
	}
	// CSRF applies to the admin too.
	rec := do(e.h, "DELETE", fmt.Sprintf("/api/registries/%d", reg.ID), "", nil, e.admin.cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("delete without CSRF: %d", rec.Code)
	}
}

func TestRegistryUpdate(t *testing.T) {
	e := b3NewEnv(t, nil)
	reg := e.b3Add(t, "Work", "v2", "registry.example.com", "ci", false)
	e.b3Add(t, "Other", "v2", "other.example.com", "ci", false)
	path := fmt.Sprintf("/api/registries/%d", reg.ID)

	got := b3Decode[registryJSON](t, e.adminDo(t, "PATCH", path, `{"name":"Work 2","shared":true}`), 200)
	if got.Name != "Work 2" || !got.Shared || got.Address != reg.Address || !got.HasPassword {
		t.Fatalf("rename %+v", got)
	}
	// Re-auth rule: address or user name changes need the password.
	for _, body := range []string{
		`{"address":"evil.example.com"}`,
		`{"username":"someone"}`,
		`{"address":"evil.example.com","name":"x"}`,
	} {
		b3Expect(t, e.adminDo(t, "PATCH", path, body), 400, "enter the password again", `"field":"password"`)
	}
	// The same address written differently is not a change.
	b3Decode[registryJSON](t, e.adminDo(t, "PATCH", path, `{"address":"https://REGISTRY.example.com/","username":"ci"}`), 200)
	// With the password it works, and the new secret opens for the new address.
	got = b3Decode[registryJSON](t, e.adminDo(t, "PATCH", path,
		fmt.Sprintf(`{"address":"new.example.com:5000","username":"bot","password":%q}`, b3Pass)), 200)
	if got.Address != "new.example.com:5000" || got.Username != "bot" {
		t.Fatalf("moved %+v", got)
	}
	auths, err := e.serverOf(t).credentialsFor(context.Background(), e.adminUser(t), []string{"new.example.com:5000/app"})
	if err != nil || auths["new.example.com:5000"].Password != b3Pass || auths["new.example.com:5000"].Username != "bot" {
		t.Fatalf("after move: %v %v", auths, err)
	}
	// Password only: sealed for the row's current address and user name.
	b3Decode[registryJSON](t, e.adminDo(t, "PATCH", path, `{"password":"another-pass"}`), 200)
	auths, _ = e.serverOf(t).credentialsFor(context.Background(), e.adminUser(t), []string{"new.example.com:5000/app"})
	if auths["new.example.com:5000"].Password != "another-pass" {
		t.Fatalf("new password does not open: %v", auths)
	}
	// Only the sent fields change: a value saved meanwhile by someone else
	// (here straight in the database) is not reverted.
	e.exec(t, `UPDATE registries SET shared = 0 WHERE id = ?`, reg.ID)
	got = b3Decode[registryJSON](t, e.adminDo(t, "PATCH", path, `{"name":"Work 3"}`), 200)
	if got.Shared || got.Name != "Work 3" {
		t.Fatalf("partial update %+v", got)
	}
	e.exec(t, `UPDATE registries SET name = 'Work 4' WHERE id = ?`, reg.ID)
	got = b3Decode[registryJSON](t, e.adminDo(t, "PATCH", path, `{"shared":true}`), 200)
	if !got.Shared || got.Name != "Work 4" {
		t.Fatalf("partial update %+v", got)
	}
	// Conflicts and validation.
	b3Expect(t, e.adminDo(t, "PATCH", path, `{"name":"other"}`), 409, `"field":"name"`)
	b3Expect(t, e.adminDo(t, "PATCH", path, fmt.Sprintf(`{"address":"other.example.com","password":%q}`, b3Pass)), 409, `"field":"address"`)
	b3Expect(t, e.adminDo(t, "PATCH", path, `{"name":""}`), 400, `"field":"name"`)
	b3Expect(t, e.adminDo(t, "PATCH", path, `{"password":""}`), 400, `"field":"password"`)
	b3Expect(t, e.adminDo(t, "PATCH", path, `{"kind":"ghcr"}`), 400)
	b3Expect(t, e.adminDo(t, "PATCH", "/api/registries/999", `{"name":"x"}`), 404)
	b3Expect(t, e.adminDo(t, "PATCH", "/api/registries/abc", `{"name":"x"}`), 404)

	// Delete.
	if rec := e.adminDo(t, "DELETE", path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete %d %s", rec.Code, rec.Body)
	}
	b3Expect(t, e.adminDo(t, "DELETE", path, ""), 404)
	if got := e.b3List(t, e.admin); len(got) != 1 {
		t.Fatalf("after delete %+v", got)
	}
}

// TestRegistrySecretBoundToRow: a sealed password copied to another row (or
// a row whose address was edited in the database) no longer opens; it is
// treated as unusable, logged once without content.
func TestRegistrySecretBoundToRow(t *testing.T) {
	e := b3NewEnv(t, nil)
	a := e.b3Add(t, "A", "v2", "a.example.com", "ci", true)
	b := e.b3Add(t, "B", "v2", "b.example.com", "ci", true)
	e.exec(t, `UPDATE registries SET secret = (SELECT secret FROM registries WHERE id = ?) WHERE id = ?`, a.ID, b.ID)
	s := e.serverOf(t)
	admin := e.adminUser(t)
	for range 3 {
		auths, err := s.credentialsFor(context.Background(), admin, []string{"a.example.com/x", "b.example.com/y"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := auths["b.example.com"]; ok || auths["a.example.com"].Password != b3Pass {
			t.Fatalf("auths %v", auths)
		}
	}
	if n := strings.Count(e.log.String(), "registry credential unusable"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, e.log)
	}
	// An address edited in the database: the secret does not open either.
	e.exec(t, `UPDATE registries SET address = 'evil.example.com' WHERE id = ?`, a.ID)
	if auths, _ := s.credentialsFor(context.Background(), admin, []string{"evil.example.com/x"}); len(auths) != 0 {
		t.Fatalf("moved secret opened: %v", auths)
	}
	// Test with the saved login reports it.
	rec := e.adminDo(t, "POST", "/api/registries/test", fmt.Sprintf(`{"hostId":"local","id":%d}`, b.ID))
	res := b3Decode[registryTestResult](t, rec, 200)
	if res.OK || !strings.Contains(res.Message, "Enter it again") {
		t.Fatalf("test %+v", res)
	}
}

func TestRegistryTestUsesChosenHost(t *testing.T) {
	e := b3NewEnv(t, nil)
	hub := e.b3Add(t, "Hub", "dockerhub", "", "me", false)
	e.remote.LoginErrs = map[string]error{"ghcr.io": fmt.Errorf("%w: unauthorized: wrong password %s", docker.ErrInvalid, "p4ss-typed")}

	// Saved login on the remote host only.
	res := b3Decode[registryTestResult](t, e.adminDo(t, "POST", "/api/registries/test",
		fmt.Sprintf(`{"hostId":%q,"id":%d}`, remoteID, hub.ID)), 200)
	if !res.OK || res.Message != "Login Succeeded" {
		t.Fatalf("result %+v", res)
	}
	if len(e.fake.Logins()) != 0 {
		t.Fatalf("local host got a login: %v", e.fake.Logins())
	}
	logins := e.remote.Logins()
	if len(logins) != 1 || logins[0].ServerAddress != dockerHubAuthKey || logins[0].Username != "me" || logins[0].Password != b3Pass {
		t.Fatalf("remote logins %v", logins)
	}

	// Form values; the engine's refusal comes back without the password.
	res = b3Decode[registryTestResult](t, e.adminDo(t, "POST", "/api/registries/test",
		`{"hostId":"local","kind":"ghcr","address":"","username":"octo","password":"p4ss-typed"}`), 200)
	if !res.OK || len(e.fake.Logins()) != 1 || e.fake.Logins()[0].ServerAddress != "ghcr.io" {
		t.Fatalf("local %+v %v", res, e.fake.Logins())
	}
	res = b3Decode[registryTestResult](t, e.adminDo(t, "POST", "/api/registries/test",
		fmt.Sprintf(`{"hostId":%q,"kind":"ghcr","username":"octo","password":"p4ss-typed"}`, remoteID)), 200)
	if res.OK || !strings.Contains(res.Message, "unauthorized") || strings.Contains(res.Message, "p4ss-typed") {
		t.Fatalf("refused %+v", res)
	}

	// Bad requests.
	b3Expect(t, e.adminDo(t, "POST", "/api/registries/test", `{"hostId":"nope00000000","id":1}`), 404, "unknown host")
	b3Expect(t, e.adminDo(t, "POST", "/api/registries/test", `{"hostId":"../x","id":1}`), 404, "unknown host")
	b3Expect(t, e.adminDo(t, "POST", "/api/registries/test", `{"hostId":"local","id":999}`), 404, "registry not found")
	b3Expect(t, e.adminDo(t, "POST", "/api/registries/test", fmt.Sprintf(`{"hostId":"local","id":%d,"password":"x"}`, hub.ID)), 400)
	b3Expect(t, e.adminDo(t, "POST", "/api/registries/test", `{"hostId":"local","kind":"v2","address":"a b","username":"u","password":"p"}`), 400, `"field":"address"`)

	// An offline host is 503 and gets nothing.
	e.reg.hosts[1].Status = hosts.Offline
	e.reg.hosts[1].Error = "agent offline"
	b3Expect(t, e.adminDo(t, "POST", "/api/registries/test", fmt.Sprintf(`{"hostId":%q,"id":%d}`, remoteID, hub.ID)), 503, "agent offline")
	if len(e.remote.Logins()) != 2 {
		t.Fatalf("offline host got a login: %d", len(e.remote.Logins()))
	}
}

func TestRegistryTestMessageTrimmed(t *testing.T) {
	e := b3NewEnv(t, nil)
	e.fake.LoginErrs = map[string]error{"a.example.com": errors.New(strings.Repeat("x", 2000))}
	res := b3Decode[registryTestResult](t, e.adminDo(t, "POST", "/api/registries/test",
		`{"hostId":"local","kind":"v2","address":"a.example.com","username":"u","password":"p"}`), 200)
	if res.OK || len(res.Message) != maxRegistryMessage {
		t.Fatalf("message %d bytes", len(res.Message))
	}
}

func TestRegistriesWithoutSecretKey(t *testing.T) {
	e := b3NewEnv(t, func(d *Deps) { d.Secrets = nil })
	rec := e.adminDo(t, "POST", "/api/registries", `{"name":"x","kind":"v2","address":"a.example.com","username":"u","password":"p"}`)
	b3Expect(t, rec, 503, "secret key")
	if got := e.b3List(t, e.admin); len(got) != 0 {
		t.Fatalf("row left: %+v", got)
	}
}

// serverOf returns a server over the env's store, key and log, for direct
// calls of the lookup functions.
func (e *b3Env) serverOf(t *testing.T) *server {
	t.Helper()
	if e.srv == nil {
		e.srv = &server{Deps: Deps{Store: e.st, Secrets: e.box, Logger: e.logger}}
	}
	return e.srv
}

func (e *b3Env) adminUser(t *testing.T) store.User {
	t.Helper()
	u, err := e.st.UserByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *b3Env) bobUser(t *testing.T) store.User {
	t.Helper()
	u, err := e.st.UserByUsername(context.Background(), "bob")
	if err != nil {
		t.Fatal(err)
	}
	return u
}
