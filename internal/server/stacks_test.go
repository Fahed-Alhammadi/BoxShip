package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/stacks/stackstest"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// b2sEnv is a signed-in admin on the local host, with a fake engine, a fake
// stacks runner and a secret box.
type b2sEnv struct {
	*env
	st     *store.Store
	runner *stackstest.FakeRunner
}

func b2sNewEnv(t *testing.T, mutate func(*dockertest.FakeAPI), selfID string, deps func(*Deps)) *b2sEnv {
	t.Helper()
	fake := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0", OS: "linux", Arch: "amd64"}}
	if mutate != nil {
		mutate(fake)
	}
	box, err := secret.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	runner := &stackstest.FakeRunner{}
	var st *store.Store
	h := newTestHandler(t, func(d *Deps) {
		d.Hosts = hosts.NewLocal(fake, "local", selfID)
		d.LocalStacks = runner
		d.Secrets = box
		st = d.Store
		if deps != nil {
			deps(d)
		}
	})
	rec := login(h, "admin", testPassword, nil)
	if rec.Code != 200 {
		t.Fatalf("login %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return &b2sEnv{env: &env{h: h, fake: fake, cookie: sessionCookie(t, rec), csrf: resp.CSRFToken}, st: st, runner: runner}
}

const b2sCompose = "services:\n  web:\n    image: nginx:1.27\n    environment:\n      GREETING: ${GREETING}\n"

func b2sDecode[T any](t *testing.T, rec *httptest.ResponseRecorder, code int) T {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("code %d, want %d: %s", rec.Code, code, rec.Body)
	}
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return v
}

func (e *b2sEnv) create(t *testing.T, name, composeText, env string) StackJSON {
	t.Helper()
	return b2sDecode[StackJSON](t, e.send("POST", "/api/hosts/local/stacks",
		map[string]any{"name": name, "compose": composeText, "env": env}), http.StatusCreated)
}

// b2sLines parses an NDJSON answer.
func b2sLines(t *testing.T, rec *httptest.ResponseRecorder) []stacks.Line {
	t.Helper()
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("code %d %s: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	var out []stacks.Line
	sc := bufio.NewScanner(rec.Body)
	for sc.Scan() {
		var l stacks.Line
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		out = append(out, l)
	}
	if len(out) == 0 {
		t.Fatal("no lines")
	}
	return out
}

func TestStackValidateEndpoint(t *testing.T) {
	e := b2sNewEnv(t, nil, "", nil)
	res := b2sDecode[struct {
		Errors   []map[string]any `json:"errors"`
		Warnings []map[string]any `json:"warnings"`
		Services []string         `json:"services"`
		Images   []string         `json:"images"`
	}](t, e.send("POST", "/api/hosts/local/stacks/validate", map[string]any{
		"name": "web", "compose": b2sCompose + "    privileged: true\n", "env": "GREETING=hi\n",
	}), 200)
	if len(res.Errors) != 0 || len(res.Services) != 1 || res.Images[0] != "nginx:1.27" || len(res.Warnings) != 1 || res.Warnings[0]["code"] != "privileged" {
		t.Fatalf("%+v", res)
	}
	// Invalid YAML, a NUL byte, an unusable name: 200 with errors.
	for _, body := range []map[string]any{
		{"name": "web", "compose": "services:\n  web: [\n"},
		{"name": "web", "compose": "services: {}\x00"},
		{"name": "", "compose": "services:\n  web:\n    image: x\n    bogus: 1\n"},
	} {
		rec := e.send("POST", "/api/hosts/local/stacks/validate", body)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"errors":[{`) {
			t.Fatalf("%v → %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := e.send("POST", "/api/hosts/local/stacks/validate", `{"compose":"x","extra":1}`); rec.Code != 400 {
		t.Fatalf("unknown field: %d", rec.Code)
	}
}

func TestStackCreateReadUpdate(t *testing.T) {
	e := b2sNewEnv(t, nil, "", nil)
	st := e.create(t, "web", b2sCompose, "GREETING=hi\n")
	if st.Name != "web" || st.Status != StackNotDeployed || st.Env != "GREETING=hi\n" || st.CreatedBy != "Admin" ||
		st.SourceKind != SourceEditor || st.ServiceCount != 1 || len(st.Services) != 1 || st.Services[0].Name != "web" || st.DeployedAt != nil {
		t.Fatalf("created %+v", st)
	}
	if calls := e.runner.CallsOf("deploy"); len(calls) != 0 {
		t.Fatal("create deployed the stack")
	}

	// Refusals.
	wantError(t, e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": "web", "compose": b2sCompose}), 409, "a stack named web already exists on this host")
	for _, name := range []string{"Web", "-x", "a/b", "../x", strings.Repeat("a", 64), ""} {
		if rec := e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": name, "compose": b2sCompose}); rec.Code != 400 {
			t.Errorf("name %q: %d %s", name, rec.Code, rec.Body)
		}
	}
	rec := e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": "bad", "compose": "services:\n  web:\n    image: x\n    portz: 1\n"})
	bad := b2sDecode[struct {
		Error  string `json:"error"`
		Errors []struct {
			Line int `json:"line"`
		} `json:"errors"`
	}](t, rec, 400)
	if bad.Error != stackInvalidMessage || len(bad.Errors) != 1 || bad.Errors[0].Line != 4 {
		t.Fatalf("%+v", bad)
	}
	big := "# " + strings.Repeat("x", 520<<10) + "\nservices: {}\n"
	if rec := e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": "big", "compose": big}); rec.Code != 400 || !strings.Contains(rec.Body.String(), "KiB") {
		t.Fatalf("oversized: %d %s", rec.Code, rec.Body)
	}
	if rec := e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": "inc", "compose": "include: [/etc/passwd]\nservices: {}\n"}); rec.Code != 400 {
		t.Fatalf("include: %d", rec.Code)
	}

	// Read.
	got := b2sDecode[StackJSON](t, e.req("GET", "/api/hosts/local/stacks/web"), 200)
	if got.Env != "GREETING=hi\n" || got.Compose != b2sCompose {
		t.Fatalf("get %+v", got)
	}
	wantError(t, e.req("GET", "/api/hosts/local/stacks/nope"), 404, "stack not found")
	wantError(t, e.req("GET", "/api/hosts/local/stacks/BAD"), 404, "stack not found")

	// Optimistic save.
	upd := b2sDecode[StackJSON](t, e.send("PUT", "/api/hosts/local/stacks/web", map[string]any{
		"compose": b2sCompose, "env": "GREETING=hello\n", "updatedAt": got.UpdatedAt,
	}), 200)
	if upd.Env != "GREETING=hello\n" || !upd.UpdatedAt.After(got.UpdatedAt) {
		t.Fatalf("updated %+v", upd)
	}
	wantError(t, e.send("PUT", "/api/hosts/local/stacks/web", map[string]any{
		"compose": b2sCompose, "env": "", "updatedAt": got.UpdatedAt,
	}), 409, stackStaleMessage)
	if rec := e.send("PUT", "/api/hosts/local/stacks/web", map[string]any{
		"compose": "services: [", "env": "", "updatedAt": upd.UpdatedAt,
	}); rec.Code != 400 || !strings.Contains(rec.Body.String(), `"errors"`) {
		t.Fatalf("invalid save: %d %s", rec.Code, rec.Body)
	}

	// The list.
	list := b2sDecode[stacksListJSON](t, e.req("GET", "/api/hosts/local/stacks"), 200)
	if !list.Runner.Enabled || len(list.Stacks) != 1 || list.Stacks[0].Name != "web" || len(list.External) != 0 {
		t.Fatalf("list %+v", list)
	}
}

func TestStackEnvSealedAtRest(t *testing.T) {
	e := b2sNewEnv(t, nil, "", nil)
	e.create(t, "web", b2sCompose, "GREETING=top-secret-value\n")
	other := e.create(t, "other", b2sCompose, "")
	ctx := context.Background()
	row, err := e.st.StackByName(ctx, "local", "web")
	if err != nil {
		t.Fatal(err)
	}
	if len(row.EnvSealed) == 0 || bytes.Contains(row.EnvSealed, []byte("top-secret")) {
		t.Fatalf("env stored as %q", row.EnvSealed)
	}
	// The sealed value is bound to its row: copied to another stack it
	// does not open.
	orow, _ := e.st.StackByName(ctx, "local", "other")
	orow.UpdatedAt = other.UpdatedAt.Add(time.Second)
	if err := e.st.UpdateStack(ctx, orow, other.UpdatedAt, func(int64) ([]byte, error) { return row.EnvSealed, nil }); err != nil {
		t.Fatal(err)
	}
	if rec := e.req("GET", "/api/hosts/local/stacks/other"); rec.Code != 500 || strings.Contains(rec.Body.String(), "top-secret") {
		t.Fatalf("moved env: %d %s", rec.Code, rec.Body)
	}
}

func TestStackOwnProjectAndExternalNames(t *testing.T) {
	e := b2sNewEnv(t, func(f *dockertest.FakeAPI) {
		f.AddContainer(dockertest.Container{ID: testSelfID, Name: "boxship", Labels: map[string]string{stacks.LabelProject: "pilot"}})
		f.AddContainer(dockertest.Container{Name: "legacy-web-1", Labels: map[string]string{stacks.LabelProject: "legacy", stacks.LabelService: "web"}})
	}, testSelfID, nil)
	rec := e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": "pilot", "compose": b2sCompose})
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), stackOwnProjectMessage) {
		t.Fatalf("own project: %d %s", rec.Code, rec.Body)
	}
	if rec := e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": "pilot", "compose": b2sCompose, "adopt": true}); rec.Code != 409 {
		t.Fatalf("own project adopted: %d", rec.Code)
	}
	wantError(t, e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": "legacy", "compose": b2sCompose}), 409,
		"a stack named legacy already runs on this host: adopt it instead")
	st := b2sDecode[StackJSON](t, e.send("POST", "/api/hosts/local/stacks", map[string]any{"name": "legacy", "compose": b2sCompose, "adopt": true}), 201)
	if st.SourceKind != SourceAdopted || st.Status != StackRunning || st.ContainerCount != 1 {
		t.Fatalf("adopted %+v", st)
	}
	// Once adopted, it is no longer external.
	list := b2sDecode[stacksListJSON](t, e.req("GET", "/api/hosts/local/stacks"), 200)
	if len(list.External) != 1 || list.External[0].Project != "pilot" || !list.External[0].Protected {
		t.Fatalf("external %+v", list.External)
	}
}

func TestStackDeploy(t *testing.T) {
	e := b2sNewEnv(t, nil, "", nil)
	e.runner.Lines = []stacks.Line{stacks.Output("Pulling web"), stacks.Output("Container web-web-1 Started")}
	e.create(t, "web", b2sCompose, "GREETING=hi\n")
	b2sAddWeb(e)
	lines := b2sLines(t, e.send("POST", "/api/hosts/local/stacks/web/deploy", `{"pull":true}`))
	if len(lines) != 3 || lines[0].Text != "Pulling web" || lines[2].Type != stacks.LineDone {
		t.Fatalf("lines %+v", lines)
	}
	calls := e.runner.CallsOf("deploy")
	if len(calls) != 1 {
		t.Fatalf("calls %+v", calls)
	}
	d := calls[0].Deploy
	if calls[0].Name != "web" || d.Compose != b2sCompose || d.Env != "GREETING=hi\n" || !d.Pull || d.Timeout != 15*time.Minute || len(d.Auths) != 0 {
		t.Fatalf("deploy request %+v", d)
	}
	st := b2sDecode[StackJSON](t, e.req("GET", "/api/hosts/local/stacks/web"), 200)
	if st.DeployedAt == nil || st.Changed || st.LastError != "" || st.Status != StackRunning || len(st.Services[0].Containers) != 1 {
		t.Fatalf("after deploy %+v", st)
	}
	// An empty body deploys without pull.
	b2sLines(t, e.req("POST", "/api/hosts/local/stacks/web/deploy"))
	if calls := e.runner.CallsOf("deploy"); calls[1].Deploy.Pull {
		t.Fatal("pull without asking")
	}
	// A saved change shows as not deployed.
	b2sDecode[StackJSON](t, e.send("PUT", "/api/hosts/local/stacks/web", map[string]any{"compose": b2sCompose, "env": "GREETING=x\n", "updatedAt": st.UpdatedAt}), 200)
	if st := b2sDecode[StackJSON](t, e.req("GET", "/api/hosts/local/stacks/web"), 200); !st.Changed {
		t.Fatal("change not flagged")
	}

	// A failed deploy is recorded with the end of its output.
	e.runner.Errs = map[string]error{"deploy": errors.New("exit status 1")}
	lines = b2sLines(t, e.req("POST", "/api/hosts/local/stacks/web/deploy"))
	if last := lines[len(lines)-1]; last.Type != stacks.LineError || last.Message != "exit status 1" {
		t.Fatalf("lines %+v", lines)
	}
	st = b2sDecode[StackJSON](t, e.req("GET", "/api/hosts/local/stacks/web"), 200)
	if !strings.HasPrefix(st.LastError, "exit status 1\n") || !strings.Contains(st.LastError, "Container web-web-1 Started") || st.DeployedAt == nil {
		t.Fatalf("last error %q", st.LastError)
	}
	wantError(t, e.req("POST", "/api/hosts/local/stacks/nope/deploy"), 404, "stack not found")
}

func TestStackDeployOutlivesBrowserAndLocks(t *testing.T) {
	e := b2sNewEnv(t, nil, "", nil)
	e.create(t, "web", b2sCompose, "")
	e.runner.Lines = []stacks.Line{stacks.Output("starting")}
	e.runner.Gate = make(chan struct{})
	e.runner.Started = make(chan stackstest.Call, 4)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("POST", "/api/hosts/local/stacks/web/deploy", strings.NewReader(`{"pull":false}`)).WithContext(ctx)
	req.Header.Set(csrfHeader, e.csrf)
	req.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { e.h.ServeHTTP(rec, req); close(done) }()
	select {
	case <-e.runner.Started:
	case <-time.After(5 * time.Second):
		t.Fatal("deploy did not start")
	}

	// One operation per stack.
	wantError(t, e.req("POST", "/api/hosts/local/stacks/web/deploy"), 409, stackBusyMessage)
	wantError(t, e.req("POST", "/api/hosts/local/stacks/web/stop"), 409, stackBusyMessage)
	wantError(t, e.req("DELETE", "/api/hosts/local/stacks/web"), 409, stackBusyMessage)

	// The browser leaves; the deploy goes on and its result is stored.
	cancel()
	time.Sleep(50 * time.Millisecond)
	close(e.runner.Gate)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not finish")
	}
	st := b2sDecode[StackJSON](t, e.req("GET", "/api/hosts/local/stacks/web"), 200)
	if st.DeployedAt == nil || st.LastError != "" {
		t.Fatalf("deploy not recorded after the browser left: %+v", st)
	}
	// The lock is free again.
	e.runner.Gate = nil
	b2sLines(t, e.req("POST", "/api/hosts/local/stacks/web/deploy"))
}

func TestStackActions(t *testing.T) {
	e := b2sNewEnv(t, nil, "", nil)
	e.create(t, "web", b2sCompose, "")
	for _, a := range []stacks.Action{stacks.ActStop, stacks.ActStart, stacks.ActRestart} {
		lines := b2sLines(t, e.req("POST", "/api/hosts/local/stacks/web/"+string(a)))
		if lines[len(lines)-1].Type != stacks.LineDone {
			t.Fatalf("%s: %+v", a, lines)
		}
	}
	calls := e.runner.CallsOf("act")
	if len(calls) != 3 || calls[0].Act.Action != stacks.ActStop || calls[2].Act.Action != stacks.ActRestart || calls[1].Act.Timeout != 15*time.Minute {
		t.Fatalf("calls %+v", calls)
	}
	e.runner.Errs = map[string]error{"act:stop": errors.New("compose failed")}
	lines := b2sLines(t, e.req("POST", "/api/hosts/local/stacks/web/stop"))
	if lines[len(lines)-1].Message != "compose failed" {
		t.Fatalf("%+v", lines)
	}

	// A host that cannot run stacks: 409 with the reason, nothing runs.
	e.runner.InfoResult = &stacks.Info{Enabled: false, Reason: "Add - /opt/boxship/stacks:/opt/boxship/stacks to docker-compose.yaml"}
	before := len(e.runner.CallsOf("act"))
	for _, p := range []string{"deploy", "stop", "start", "restart"} {
		wantError(t, e.req("POST", "/api/hosts/local/stacks/web/"+p), 409, e.runner.InfoResult.Reason)
	}
	if len(e.runner.CallsOf("act")) != before || len(e.runner.CallsOf("deploy")) != 0 {
		t.Fatal("an unsupported runner was used")
	}
	list := b2sDecode[stacksListJSON](t, e.req("GET", "/api/hosts/local/stacks"), 200)
	if list.Runner.Enabled || list.Runner.Reason != e.runner.InfoResult.Reason {
		t.Fatalf("runner %+v", list.Runner)
	}
	// An old agent (transport error) is a disabled runner too.
	e.runner.InfoResult = nil
	e.runner.Errs = map[string]error{"info": stacks.ErrNotSupported}
	wantError(t, e.req("POST", "/api/hosts/local/stacks/web/deploy"), 409, stacks.ErrNotSupported.Error())
}

func TestStackRemove(t *testing.T) {
	e := b2sNewEnv(t, nil, "", nil)
	e.create(t, "web", b2sCompose, "")
	b2sAddWeb(e)
	e.create(t, "fresh", b2sCompose, "")
	e.runner.Kept = []string{"data"}
	lines := b2sLines(t, e.req("DELETE", "/api/hosts/local/stacks/web?volumes=1"))
	last := lines[len(lines)-1]
	if last.Type != stacks.LineDone || len(last.Kept) != 1 || last.Kept[0] != "data" {
		t.Fatalf("lines %+v", lines)
	}
	acts := e.runner.CallsOf("act")
	if len(acts) != 1 || acts[0].Act.Action != stacks.ActDown || !acts[0].Act.Volumes {
		t.Fatalf("acts %+v", acts)
	}
	if rf := e.runner.CallsOf("remove-files"); len(rf) != 1 || rf[0].Name != "web" {
		t.Fatalf("remove-files %+v", rf)
	}
	wantError(t, e.req("GET", "/api/hosts/local/stacks/web"), 404, "stack not found")

	// Never deployed: no down, files and record removed.
	b2sLines(t, e.req("DELETE", "/api/hosts/local/stacks/fresh"))
	if acts := e.runner.CallsOf("act"); len(acts) != 1 {
		t.Fatalf("down for a stack that never ran: %+v", acts)
	}

	// A failed down keeps the record.
	e.create(t, "keep", b2sCompose, "")
	if err := e.st.RecordDeploy(context.Background(), b2sMustRow(t, e.st, "keep").ID, []byte{1}, time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	e.runner.Errs = map[string]error{"act:down": errors.New("down failed")}
	lines = b2sLines(t, e.req("DELETE", "/api/hosts/local/stacks/keep"))
	if lines[len(lines)-1].Message != "down failed" {
		t.Fatalf("%+v", lines)
	}
	b2sMustRow(t, e.st, "keep")
}

// b2sAddWeb adds the container a deploy of stack "web" would create.
func b2sAddWeb(e *b2sEnv) {
	e.fake.AddContainer(dockertest.Container{Name: "web-web-1", Labels: map[string]string{stacks.LabelProject: "web", stacks.LabelService: "web"}})
}

func b2sMustRow(t *testing.T, st *store.Store, name string) store.StackRow {
	t.Helper()
	r, err := st.StackByName(context.Background(), "local", name)
	if err != nil {
		t.Fatalf("stack %s: %v", name, err)
	}
	return r
}

func TestStackRemoveOfflineHost(t *testing.T) {
	const agentID = "cccccccccccc"
	var reg *staticRegistry
	e := b2sNewEnv(t, nil, "", func(d *Deps) {
		if _, err := d.Store.CreateHost(context.Background(), agentID, "nas"); err != nil {
			t.Fatal(err)
		}
		reg = &staticRegistry{
			hosts: []hosts.Host{{ID: agentID, Name: "nas", Kind: hosts.KindAgent, Status: hosts.Offline, Error: "the agent is not connected"}},
			apis:  map[string]docker.API{agentID: docker.Unavailable(errors.New("offline"))},
		}
		d.Hosts = reg
	})
	// Create the record while the host is offline (no engine checks).
	st := b2sDecode[StackJSON](t, e.send("POST", "/api/hosts/"+agentID+"/stacks", map[string]any{"name": "web", "compose": b2sCompose}), 201)
	if st.HostID != agentID {
		t.Fatalf("%+v", st)
	}
	wantError(t, e.req("DELETE", "/api/hosts/"+agentID+"/stacks/web"), 503, "the agent is not connected")
	wantError(t, e.req("POST", "/api/hosts/"+agentID+"/stacks/web/deploy"), 503, "the agent is not connected")
	lines := b2sLines(t, e.req("DELETE", "/api/hosts/"+agentID+"/stacks/web?force=1"))
	if lines[len(lines)-1].Type != stacks.LineDone || !strings.Contains(lines[0].Text, "Only the record was removed") {
		t.Fatalf("%+v", lines)
	}
	if _, err := e.st.StackByName(context.Background(), agentID, "web"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("record left: %v", err)
	}
	// The list still answers, with the reason.
	list := b2sDecode[stacksListJSON](t, e.req("GET", "/api/hosts/"+agentID+"/stacks"), 200)
	if list.Runner.Enabled || !strings.Contains(list.Runner.Reason, "not connected") {
		t.Fatalf("%+v", list.Runner)
	}
}
