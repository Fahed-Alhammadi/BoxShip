package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/safefetch"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks/stackstest"
	"github.com/fahed-alhammadi/boxship/internal/templates"
)

const b4Compose = "services:\n  app:\n    image: nginx\n    environment:\n      PASSWORD: ${DB_PASSWORD}\n"

// b4TemplateEnv is an access env whose template URL points at a local TLS
// server playing both the template list and a Gitea-style Git host.
type b4TemplateEnv struct {
	*accessEnv
	runner    *stackstest.FakeRunner
	listCalls *atomic.Int32
	base      string
}

func b4NewTemplateEnv(t *testing.T) *b4TemplateEnv {
	t.Helper()
	var listCalls atomic.Int32
	var base string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/list.json":
			listCalls.Add(1)
			list := `{"version":"3","templates":[
			  {"id":1,"type":1,"title":"Public app","image":"nginx","categories":["Web"]},
			  {"id":2,"type":1,"title":"Admin app","image":"redis","administrator_only":true},
			  {"id":3,"type":3,"title":"Team stack","repository":{"url":"` + base + `/team/app#v1","stackfile":"compose.yaml"},
			   "env":[{"name":"DB_PASSWORD","label":"Password"},
			          {"name":"MODE","select":[{"text":"A","value":"a","default":true},{"text":"B","value":"b"}]},
			          {"name":"FIXED","default":"preset-value","preset":true}]},
			  {"id":4,"type":3,"title":"Admin stack","administrator_only":true,"repository":{"url":"` + base + `/team/app#v1","stackfile":"compose.yaml"}},
			  {"id":5,"type":3,"title":"Missing stack","repository":{"url":"` + base + `/team/gone","stackfile":"compose.yaml"}},
			  {"id":6,"type":2,"title":"Swarm"}
			]}`
			_, _ = w.Write([]byte(list))
		case r.URL.Path == "/api/v1/repos/team/app/raw/compose.yaml" && r.URL.Query().Get("ref") == "v1":
			_, _ = w.Write([]byte(b4Compose))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	base = "https://example.com:" + srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	t.Cleanup(safefetch.SetTestConfig(safefetch.TestConfig{
		Roots:         srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
		AllowLoopback: true,
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
	}))
	runner := &stackstest.FakeRunner{}
	e := newAccessEnv(t, func(d *Deps) {
		svc, err := settings.New(context.Background(), d.Store, nil)
		if err != nil {
			t.Fatal(err)
		}
		v := settings.Defaults()
		v.TemplatesURL = base + "/list.json?token=s3cret"
		if err := svc.Update(context.Background(), v); err != nil {
			t.Fatal(err)
		}
		d.Settings = svc
		d.LocalStacks = runner
		// A template stack's .env is sealed like any stack's.
		box, err := secret.New(bytes.Repeat([]byte{9}, 32))
		if err != nil {
			t.Fatal(err)
		}
		d.Secrets = box
	})
	return &b4TemplateEnv{accessEnv: e, runner: runner, listCalls: &listCalls, base: base}
}

func b4List(t *testing.T, e *b4TemplateEnv, s session) templatesJSON {
	t.Helper()
	rec := s.do(e.h, "GET", "/api/templates", "")
	if rec.Code != 200 {
		t.Fatalf("GET /api/templates: %d %s", rec.Code, rec.Body)
	}
	var got templatesJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func b4ByTitle(ts []templates.Template) map[string]templates.Template {
	m := map[string]templates.Template{}
	for _, t := range ts {
		m[t.Title] = t
	}
	return m
}

func TestTemplatesListVisibility(t *testing.T) {
	e := b4NewTemplateEnv(t)
	builtin, _, _ := templates.Builtin()

	admin := b4List(t, e, e.admin)
	if len(admin.Templates) != len(builtin)+5 || admin.Skipped != 1 || admin.Source.URL != e.base+"/list.json?token=s3cret" ||
		admin.Source.FetchedAt == nil || admin.Source.Error != "" {
		t.Fatalf("admin: %d templates, %d skipped, %+v", len(admin.Templates), admin.Skipped, admin.Source)
	}
	if admin.Templates[0].ID != builtin[0].ID {
		t.Fatal("built-in templates do not come first")
	}
	am := b4ByTitle(admin.Templates)
	if am["Public app"].ContainerSpec == nil || am["Public app"].ContainerSpec.Image != "nginx" || am["Team stack"].Repository == nil {
		t.Fatalf("%+v", am["Public app"])
	}

	bob := b4List(t, e, e.bob)
	bm := b4ByTitle(bob.Templates)
	// Users see only the list's host, never its query (a token).
	if wantHost := strings.TrimPrefix(e.base, "https://"); bob.Source.URL != wantHost {
		t.Fatalf("bob sees source %q, want %q", bob.Source.URL, wantHost)
	}
	if rec := e.bob.do(e.h, "GET", "/api/templates", ""); strings.Contains(rec.Body.String(), "s3cret") {
		t.Fatal("the list URL's token reached a user")
	}
	if len(bob.Templates) != len(builtin)+3 {
		t.Fatalf("bob sees %d templates", len(bob.Templates))
	}
	if _, ok := bm["Admin app"]; ok {
		t.Fatal("bob sees an administrator-only container template")
	}
	if _, ok := bm["Admin stack"]; ok {
		t.Fatal("bob sees an administrator-only stack template")
	}
	// Cached: one fetch for both lists.
	if n := e.listCalls.Load(); n != 1 {
		t.Fatalf("%d list fetches", n)
	}
	// The raw JSON never mentions logos.
	if rec := e.admin.do(e.h, "GET", "/api/templates", ""); strings.Contains(rec.Body.String(), "logo") {
		t.Fatal("logo in the answer")
	}
	if rec := do(e.h, "GET", "/api/templates", "", nil); rec.Code != 401 {
		t.Fatalf("without session: %d", rec.Code)
	}
}

func TestTemplatesRefresh(t *testing.T) {
	e := b4NewTemplateEnv(t)
	b4List(t, e, e.admin)
	if rec := e.bob.do(e.h, "POST", "/api/templates/refresh", ""); rec.Code != 403 {
		t.Fatalf("bob refresh: %d", rec.Code)
	}
	if rec := do(e.h, "POST", "/api/templates/refresh", "", map[string]string{}, e.admin.cookie); rec.Code != 403 {
		t.Fatalf("refresh without CSRF: %d", rec.Code)
	}
	rec := e.admin.do(e.h, "POST", "/api/templates/refresh", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Team stack") {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	if n := e.listCalls.Load(); n != 2 {
		t.Fatalf("%d list fetches after refresh", n)
	}
}

// A list URL on a private network is refused unless the admin allowed it;
// the built-in list still answers and the error is reported.
func TestTemplatesListPrivateNetworkRefused(t *testing.T) {
	e := b4NewTemplateEnv(t)
	t.Cleanup(safefetch.SetTestConfig(safefetch.TestConfig{Lookup: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.168.1.20")}, nil
	}}))
	got := b4List(t, e, e.admin)
	builtin, _, _ := templates.Builtin()
	if len(got.Templates) != len(builtin) || !strings.Contains(got.Source.Error, "private network") {
		t.Fatalf("%d templates, %+v", len(got.Templates), got.Source)
	}
	// Users get a generic message without the internal address.
	bob := b4List(t, e, e.bob)
	if bob.Source.Error != "the administrator's template list could not be loaded" {
		t.Fatalf("bob sees error %q", bob.Source.Error)
	}

	// The stack route: admins get the details, users the host only.
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	ts, _, _ := templates.Builtin()
	var builtinStack string
	for _, x := range ts {
		if x.Type == templates.TypeStack {
			builtinStack = x.ID
			break
		}
	}
	path := "/api/hosts/local/templates/" + builtinStack + "/stack"
	rec := e.admin.do(e.h, "POST", path, `{"name":"wp"}`)
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "192.168.1.20") {
		t.Fatalf("admin: %d %s", rec.Code, rec.Body)
	}
	rec = e.bob.do(e.h, "POST", path, `{"name":"wp"}`)
	if rec.Code != 502 || strings.Contains(rec.Body.String(), "192.168") ||
		!strings.Contains(rec.Body.String(), "could not fetch the compose file from github.com; paste it into a new stack instead") {
		t.Fatalf("bob: %d %s", rec.Code, rec.Body)
	}
}

func TestTemplateStackRoute(t *testing.T) {
	e := b4NewTemplateEnv(t)
	m := b4ByTitle(b4List(t, e, e.admin).Templates)
	team, adminStack, missing, app := m["Team stack"].ID, m["Admin stack"].ID, m["Missing stack"].ID, m["Public app"].ID
	path := func(id string) string { return "/api/hosts/local/templates/" + id + "/stack" }

	// Bob has no access to the host yet.
	if rec := e.bob.do(e.h, "POST", path(team), `{"name":"team"}`); !isUnknownHost(rec) {
		t.Fatalf("no host access: %d %s", rec.Code, rec.Body)
	}
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)

	for name, c := range map[string]struct {
		s      session
		id     string
		body   string
		status int
		msg    string
	}{
		"admin-only for users":  {e.bob, adminStack, `{"name":"x"}`, 404, "unknown template"},
		"container template":    {e.bob, app, `{"name":"x"}`, 404, "unknown template"},
		"unknown id":            {e.admin, "000000000000", `{"name":"x"}`, 404, "unknown template"},
		"invalid id":            {e.admin, "web", `{"name":"x"}`, 404, "unknown template"},
		"bad name":              {e.bob, team, `{"name":"Bad Name"}`, 400, "stack name"},
		"newline injection":     {e.bob, team, `{"name":"team","env":{"DB_PASSWORD":"a\nB=c"}}`, 400, "one line"},
		"carriage return":       {e.bob, team, `{"name":"team","env":{"DB_PASSWORD":"a\rB=c"}}`, 400, "one line"},
		"unknown variable":      {e.bob, team, `{"name":"team","env":{"OTHER":"1"}}`, 400, "not a variable"},
		"bad variable name":     {e.bob, team, `{"name":"team","env":{"A=B":"1"}}`, 400, "invalid variable"},
		"select outside":        {e.bob, team, `{"name":"team","env":{"MODE":"c"}}`, 400, "listed choices"},
		"unknown field":         {e.bob, team, `{"name":"team","deploy":true}`, 400, "invalid request body"},
		"fetch error":           {e.admin, missing, `{"name":"gone"}`, 502, "could not fetch the compose file from example.com"},
		"admin-only for admins": {e.admin, adminStack, `{"name":"Bad"}`, 400, "stack name"},
	} {
		rec := c.s.do(e.h, "POST", path(c.id), c.body)
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.msg) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}

	// A good request: the compose file is fetched once and handed to the
	// stack service with a quoted .env, never deployed.
	value := `p"a$s\w 'x'`
	body, _ := json.Marshal(map[string]any{"name": "team", "env": map[string]string{"DB_PASSWORD": value, "MODE": "b", "FIXED": "changed"}})
	rec := e.bob.do(e.h, "POST", path(team), string(body))
	if len(e.runner.CallsOf("deploy")) != 0 {
		t.Fatal("a template stack was deployed")
	}
	if rec.Code == http.StatusNotImplemented && strings.Contains(rec.Body.String(), "not implemented yet") {
		t.Skip("createStack is not implemented in this tree (area B2); the rest needs it")
	}
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var st StackJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Name != "team" || st.Compose != b4Compose || st.SourceKind != SourceGit || st.SourceRef != e.base+"/team/app#v1" || st.DeployedAt != nil {
		t.Fatalf("%+v", st)
	}
	vars, issues := compose.ParseEnv(st.Env)
	if len(issues) > 0 || vars["DB_PASSWORD"] != value || vars["MODE"] != "b" || vars["FIXED"] != "preset-value" {
		t.Fatalf("env %q → %v %v", st.Env, vars, issues)
	}
	if len(e.runner.CallsOf("deploy")) != 0 {
		t.Fatal("a template stack was deployed")
	}
}

func TestTemplateEnvFile(t *testing.T) {
	tpl := templates.Template{Env: []templates.EnvField{
		{Name: "A", Default: "da"},
		{Name: "B", Default: "x", Select: []templates.EnvOption{{Value: "x"}, {Value: "y"}}},
		{Name: "C", Default: "fixed", Preset: true},
	}}
	got, err := templateEnvFile(tpl, map[string]string{"A": `$HOME "q" \n`, "C": "other"})
	if err != nil {
		t.Fatal(err)
	}
	vars, issues := compose.ParseEnv(got)
	if len(issues) > 0 || vars["A"] != `$HOME "q" \n` || vars["B"] != "x" || vars["C"] != "fixed" || len(vars) != 3 {
		t.Fatalf("%q → %v %v", got, vars, issues)
	}
	if got, err := templateEnvFile(templates.Template{}, nil); err != nil || got != "" {
		t.Fatalf("no variables: %q %v", got, err)
	}
	for _, in := range []map[string]string{
		{"A": "x\nB=y"}, {"A": "x\x00"}, {"A": strings.Repeat("a", 4097)}, {"B": "z"}, {"D": "1"},
	} {
		if _, err := templateEnvFile(tpl, in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}
