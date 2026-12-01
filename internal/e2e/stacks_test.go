package e2e

// Milestone 4 end to end, in process: the real server with its local stacks
// runner, real agents with theirs, both running the fake `docker` CLI (the
// test binary itself, stacks.FakeCLIMain) on temporary stacks folders. The
// fake CLI records the argv, environment and registry logins (config.json
// in the per-run DOCKER_CONFIG) of every run, so the tests can say exactly
// what reached which host.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/agent"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/safefetch"
	"github.com/fahed-alhammadi/boxship/internal/server"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/templates"
)

// TestMain lets the test binary act as the fake docker CLI.
func TestMain(m *testing.M) {
	stacks.FakeCLIMain()
	os.Exit(m.Run())
}

// stackHost is one host's stacks runner on the fake CLI: its stacks folder
// and the folder of its per-run DOCKER_CONFIGs (per test, so no other
// runner's start-up sweep removes them).
type stackHost struct {
	fake   *stacks.FakeCLI
	dir    string
	tmp    string
	runner stacks.Runner
}

func newStackHost(t *testing.T, api docker.API) *stackHost {
	t.Helper()
	h := &stackHost{fake: stacks.NewFakeCLI(t), dir: t.TempDir(), tmp: t.TempDir()}
	h.runner = stacks.NewLocal(stacks.LocalConfig{
		Dir: h.dir, DockerHost: "unix:///var/run/docker.sock", Docker: h.fake.Path, API: api,
		TempDir: h.tmp, WaitDelay: time.Second,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return h
}

// callsOf returns the recorded CLI runs of compose subcommand sub.
func (h *stackHost) callsOf(sub string) []stacks.FakeCall {
	var out []stacks.FakeCall
	for _, c := range h.fake.Calls() {
		if c.Sub == sub {
			out = append(out, c)
		}
	}
	return out
}

// lastCall is the newest run of sub.
func (h *stackHost) lastCall(t *testing.T, sub string) stacks.FakeCall {
	t.Helper()
	cs := h.callsOf(sub)
	if len(cs) == 0 {
		t.Fatalf("the fake CLI never ran %q; runs: %v", sub, subs(h.fake.Calls()))
	}
	return cs[len(cs)-1]
}

func subs(cs []stacks.FakeCall) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Sub)
	}
	return out
}

// noLoginDirs checks that no per-run DOCKER_CONFIG folder is left.
func (h *stackHost) noLoginDirs(t *testing.T) {
	t.Helper()
	es, err := os.ReadDir(h.tmp)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if strings.HasPrefix(e.Name(), "boxship-compose-") {
			t.Fatalf("registry login folder %s left behind", e.Name())
		}
	}
}

// fileOf reads a stack file on the host ("" when missing).
func (h *stackHost) fileOf(name, file string) string {
	b, err := os.ReadFile(filepath.Join(h.dir, name, file))
	if err != nil {
		return ""
	}
	return string(b)
}

// loginsOf decodes the registry logins of a run's config.json: registry
// key → "user:password".
func loginsOf(t *testing.T, c stacks.FakeCall) map[string]string {
	t.Helper()
	out := map[string]string{}
	if c.DockerConfig == "" {
		return out
	}
	var cfg struct {
		Auths map[string]struct {
			Auth string `json:"auth"`
		} `json:"auths"`
	}
	if err := json.Unmarshal([]byte(c.DockerConfig), &cfg); err != nil {
		t.Fatalf("config.json %q: %v", c.DockerConfig, err)
	}
	for k, v := range cfg.Auths {
		raw, err := base64.StdEncoding.DecodeString(v.Auth)
		if err != nil {
			t.Fatalf("auth of %s: %v", k, err)
		}
		out[k] = string(raw)
	}
	return out
}

// envKeys returns the names of a run's environment variables, sorted.
func envKeys(c stacks.FakeCall) []string {
	var out []string
	for _, kv := range c.Env {
		k, _, _ := strings.Cut(kv, "=")
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// stackLines decodes a stack operation's NDJSON answer.
func stackLines(t *testing.T, what string, code int, body []byte) []stacks.Line {
	t.Helper()
	if code != http.StatusOK {
		t.Fatalf("%s: %d %s", what, code, body)
	}
	var out []stacks.Line
	for _, raw := range bytes.Split(bytes.TrimSpace(body), []byte("\n")) {
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var l stacks.Line
		if err := json.Unmarshal(raw, &l); err != nil {
			t.Fatalf("%s: not NDJSON: %q", what, raw)
		}
		out = append(out, l)
	}
	if len(out) == 0 {
		t.Fatalf("%s: empty answer", what)
	}
	return out
}

// stackOp runs a stack operation (deploy, stop, start, restart: POST; or a
// DELETE path) and checks that it ended with a done line.
func stackOp(t *testing.T, b *browser, method, path, body string) []stacks.Line {
	t.Helper()
	var r io.Reader
	var hdr []string
	if body != "" {
		r, hdr = strings.NewReader(body), []string{"Content-Type", "application/json"}
	}
	code, raw := b.body(method, path, r, hdr...)
	lines := stackLines(t, method+" "+path, code, raw)
	if last := lines[len(lines)-1]; last.Type != stacks.LineDone {
		t.Fatalf("%s %s ended with %+v", method, path, last)
	}
	return lines
}

// createStack creates a stack through the API and returns it.
func createStack(t *testing.T, b *browser, hostID, name, composeYAML, env string, adopt bool) server.StackJSON {
	t.Helper()
	var st server.StackJSON
	in := map[string]any{"name": name, "compose": composeYAML, "env": env}
	if adopt {
		in["adopt"] = true
	}
	if code := b.json("POST", "/api/hosts/"+hostID+"/stacks", in, &st); code != http.StatusCreated {
		t.Fatalf("create stack %s on %s: %d", name, hostID, code)
	}
	return st
}

// stackList is GET /api/hosts/{h}/stacks.
type stackList struct {
	Runner   stacks.Info                `json:"runner"`
	Stacks   []server.StackSummaryJSON  `json:"stacks"`
	External []server.ExternalStackJSON `json:"external"`
}

func listStacks(t *testing.T, b *browser, hostID string) stackList {
	t.Helper()
	var l stackList
	if code := b.json("GET", "/api/hosts/"+hostID+"/stacks", nil, &l); code != 200 {
		t.Fatalf("stack list of %s: %d", hostID, code)
	}
	return l
}

// composeContainer is a container `docker compose up` would have made.
func composeContainer(id, project, service, state string, extra map[string]string) enginetest.Container {
	labels := map[string]string{stacks.LabelProject: project, stacks.LabelService: service}
	for k, v := range extra {
		labels[k] = v
	}
	return enginetest.Container{ID: id, Name: project + "-" + service + "-1", Image: "nginx:latest", State: state, Labels: labels}
}

// stacksEnv is a server with a local stacks runner and two agents with
// theirs (A and B), plus a third agent that predates stacks.
type stacksEnv struct {
	*env
	local          *stackHost
	idA, idB, idC  string
	engA, engB     *xEngine
	hostA, hostB   *stackHost
	agentA, agentB *runningAgent
}

func newStacksEnv(t *testing.T, with func(d *server.Deps)) *stacksEnv {
	t.Helper()
	se := &stacksEnv{}
	e := newEnvWith(t, func(d *server.Deps, localAPI docker.API) {
		se.local = newStackHost(t, localAPI)
		d.LocalStacks = se.local.runner
		if with != nil {
			with(d)
		}
	})
	se.env = e
	se.engA = startXEngine(t, "nas", "ENGINE-A", selfContainer(selfA), webContainer(webA, "web"))
	se.engB = startXEngine(t, "pi", "ENGINE-B", selfContainer(selfB), webContainer(webB, "web"))
	engC := startXEngine(t, "old", "ENGINE-C", selfContainer(hexID("5c")))
	se.hostA, se.hostB = newStackHost(t, nil), newStackHost(t, nil)
	var tokenA, tokenB, tokenC string
	se.idA, tokenA = e.addHost("nas")
	se.idB, tokenB = e.addHost("pi")
	se.idC, tokenC = e.addHost("old")
	withRunner := func(h *stackHost) func(*agent.Agent) {
		return func(a *agent.Agent) { a.Stacks = h.runner }
	}
	se.agentA = e.startAgent("nas", tokenA, se.engA, selfA, "", withRunner(se.hostA))
	se.agentB = e.startAgent("pi", tokenB, se.engB, selfB, "", withRunner(se.hostB))
	e.startAgent("old", tokenC, engC, hexID("5c"), "", func(a *agent.Agent) { a.NoStacks = true })
	for _, h := range []struct{ id, self string }{{se.idA, selfA}, {se.idB, selfB}, {se.idC, hexID("5c")}} {
		e.waitHost(h.id, "online with its self container confirmed", func(x hosts.Host, ok bool) bool {
			return ok && x.Status == hosts.Online && x.SelfContainerID == h.self
		})
	}
	return se
}

const webCompose = "services:\n  app:\n    image: nginx:latest\n    environment:\n      GREETING: ${GREETING}\n    volumes:\n      - ./data:/data\n"

// TestStacksEndToEnd runs the stack life cycle on the local host and on an
// agent host, registry credential scope across hosts and users, Adopt, an
// agent without stacks and hostile compose files. The subtests share one
// server and run in order.
func TestStacksEndToEnd(t *testing.T) {
	t.Parallel()
	se := newStacksEnv(t, nil)
	e := se.env
	ctx := context.Background()

	for _, h := range []struct {
		id   string
		host *stackHost
	}{{hosts.LocalID, se.local}, {se.idA, se.hostA}} {
		t.Run("life cycle on "+h.id, func(t *testing.T) {
			base := "/api/hosts/" + h.id + "/stacks"
			l := listStacks(t, e.admin, h.id)
			if !l.Runner.Enabled || l.Runner.ComposeVersion != "2.40.3" || l.Runner.Dir != h.host.dir {
				t.Fatalf("runner %+v", l.Runner)
			}

			// Validate: errors are an answer (200), not a refusal.
			var res struct {
				Errors   []map[string]any `json:"errors"`
				Services []string         `json:"services"`
				Images   []string         `json:"images"`
			}
			if code := e.admin.json("POST", base+"/validate", map[string]string{"name": "web", "compose": webCompose, "env": "GREETING=hi\n"}, &res); code != 200 {
				t.Fatalf("validate: %d", code)
			}
			if len(res.Errors) != 0 || !slices.Equal(res.Services, []string{"app"}) || !slices.Equal(res.Images, []string{"nginx:latest"}) {
				t.Fatalf("validate %+v", res)
			}
			if code := e.admin.json("POST", base+"/validate", map[string]string{"name": "web", "compose": "services: [", "env": ""}, &res); code != 200 || len(res.Errors) == 0 {
				t.Fatalf("validate of broken YAML: %d %+v", code, res)
			}

			st := createStack(t, e.admin, h.id, "web", webCompose, "GREETING=hi\n", false)
			if st.Status != server.StackNotDeployed || st.DeployedAt != nil {
				t.Fatalf("created %+v", st.StackSummaryJSON)
			}
			if len(h.host.callsOf("up")) != 0 {
				t.Fatal("create deployed the stack")
			}

			stackOp(t, e.admin, "POST", base+"/web/deploy", "")
			up := h.host.lastCall(t, "up")
			wantArgs := []string{"compose", "--ansi", "never", "--progress", "plain", "--project-name", "web",
				"--project-directory", filepath.Join(h.host.dir, "web"), "--file", "-", "--env-file", up.EnvFile,
				"up", "--detach", "--remove-orphans"}
			if !slices.Equal(up.Args, wantArgs) {
				t.Fatalf("up argv %q, want %q", up.Args, wantArgs)
			}
			if up.Stdin != webCompose || up.EnvFileData != "GREETING=hi\n" {
				t.Fatalf("compose got stdin %q, env file %q", up.Stdin, up.EnvFileData)
			}
			if got := envKeys(up); !slices.Equal(got, []string{"DOCKER_CLI_HINTS", "DOCKER_CONFIG", "DOCKER_HOST", "HOME", "PATH"}) {
				t.Fatalf("compose environment %v", got)
			}
			if len(loginsOf(t, up)) != 0 {
				t.Fatalf("logins for a public image: %s", up.DockerConfig)
			}
			if h.host.fileOf("web", "compose.yaml") != webCompose || h.host.fileOf("web", ".env") != "GREETING=hi\n" {
				t.Fatal("the stack files were not written to the host's stacks folder")
			}
			h.host.noLoginDirs(t)

			// Status follows the engine's containers with the project label.
			eng := e.local
			if h.id == se.idA {
				eng = se.engA
			}
			id := hexID("c1")
			if h.id == se.idA {
				id = hexID("c2")
			}
			eng.addContainers(composeContainer(id, "web", "app", "running", nil))
			var got server.StackJSON
			if code := e.admin.json("GET", base+"/web", nil, &got); code != 200 {
				t.Fatalf("get: %d", code)
			}
			if got.Status != server.StackRunning || got.ContainerCount != 1 || got.DeployedAt == nil || got.Changed ||
				got.Env != "GREETING=hi\n" || len(got.Services) != 1 || got.Services[0].Name != "app" {
				t.Fatalf("stack after deploy %+v", got)
			}

			// Actions find the project by name and load no file.
			for _, act := range []string{"stop", "start", "restart"} {
				stackOp(t, e.admin, "POST", base+"/web/"+act, "")
				c := h.host.lastCall(t, act)
				if want := []string{"compose", "--ansi", "never", "--progress", "plain", "--project-name", "web", act}; !slices.Equal(c.Args, want) {
					t.Fatalf("%s argv %q", act, c.Args)
				}
			}

			// An edit is saved, not deployed, until the next deploy.
			var upd server.StackJSON
			if code := e.admin.json("PUT", base+"/web", map[string]any{"compose": webCompose, "env": "GREETING=bye\n", "updatedAt": got.UpdatedAt}, &upd); code != 200 || !upd.Changed {
				t.Fatalf("update: %d changed=%v", code, upd.Changed)
			}
			stackOp(t, e.admin, "POST", base+"/web/deploy", `{"pull":true}`)
			if c := h.host.lastCall(t, "pull"); c.EnvFileData != "GREETING=bye\n" {
				t.Fatalf("pull got env %q", c.EnvFileData)
			}
			if c := h.host.lastCall(t, "up"); c.EnvFileData != "GREETING=bye\n" {
				t.Fatalf("redeploy got env %q", c.EnvFileData)
			}

			// Remove: down with volumes, the two files go, data folders stay.
			if err := os.Mkdir(filepath.Join(h.host.dir, "web", "data"), 0o755); err != nil {
				t.Fatal(err)
			}
			lines := stackOp(t, e.admin, "DELETE", base+"/web?volumes=1", "")
			if kept := lines[len(lines)-1].Kept; !slices.Equal(kept, []string{filepath.Join(h.host.dir, "web", "data")}) {
				t.Fatalf("kept %q", kept)
			}
			if c := h.host.lastCall(t, "down"); !slices.Equal(c.Args[len(c.Args)-3:], []string{"down", "--remove-orphans", "--volumes"}) {
				t.Fatalf("down argv %q", c.Args)
			}
			if h.host.fileOf("web", "compose.yaml") != "" || h.host.fileOf("web", ".env") != "" {
				t.Fatal("the stack files are still on the host")
			}
			if fi, err := os.Stat(filepath.Join(h.host.dir, "web", "data")); err != nil || !fi.IsDir() {
				t.Fatalf("the data folder was removed: %v", err)
			}
			if code := e.admin.json("GET", base+"/web", nil, nil); code != http.StatusNotFound {
				t.Fatalf("removed stack: %d", code)
			}
			h.host.noLoginDirs(t)
		})
	}

	t.Run("a deploy on one host never reaches another", func(t *testing.T) {
		if n := len(se.hostB.callsOf("up")) + len(se.hostB.callsOf("down")); n != 0 {
			t.Fatalf("host B ran %d compose operations", n)
		}
		// The local stack and the agent stack were written in their own folders only.
		for _, h := range []*stackHost{se.local, se.hostA} {
			for _, c := range h.callsOf("up") {
				if !strings.HasPrefix(c.Args[slices.Index(c.Args, "--project-directory")+1], h.dir) {
					t.Fatalf("a run on one host pointed at another's folder: %q", c.Args)
				}
			}
		}
	})

	t.Run("registry logins reach only the deploying host, only for the stack's images", func(t *testing.T) {
		var ghcr, priv struct {
			ID int64 `json:"id"`
		}
		if code := e.admin.json("POST", "/api/registries", map[string]any{"name": "GitHub", "kind": "ghcr", "username": "gh-user", "password": "gh-pass", "shared": true}, &ghcr); code != http.StatusCreated {
			t.Fatalf("add ghcr: %d", code)
		}
		if code := e.admin.json("POST", "/api/registries", map[string]any{"name": "Private", "kind": "v2", "address": "registry.example.com:5000", "username": "priv-user", "password": "priv-pass", "shared": false}, &priv); code != http.StatusCreated {
			t.Fatalf("add private: %d", code)
		}
		both := "services:\n  app:\n    image: ghcr.io/team/app:1\n  db:\n    image: registry.example.com:5000/team/db:2\n  web:\n    image: nginx:latest\n"
		createStack(t, e.admin, se.idA, "both", both, "", false)

		// The admin may use every saved registry.
		bBefore := len(se.hostB.fake.Calls())
		stackOp(t, e.admin, "POST", "/api/hosts/"+se.idA+"/stacks/both/deploy", "")
		got := loginsOf(t, se.hostA.lastCall(t, "up"))
		want := map[string]string{"ghcr.io": "gh-user:gh-pass", "registry.example.com:5000": "priv-user:priv-pass"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("admin deploy on A: logins %v, want %v", got, want)
		}
		se.hostA.noLoginDirs(t)

		// A user with access to A: only the shared registry.
		bobID := e.createUser("bob")
		grant(t, e, bobID, se.idA, se.idB)
		bob := e.signIn("bob", testPassword)
		stackOp(t, bob, "POST", "/api/hosts/"+se.idA+"/stacks/both/deploy", "")
		got = loginsOf(t, se.hostA.lastCall(t, "up"))
		if fmt.Sprint(got) != fmt.Sprint(map[string]string{"ghcr.io": "gh-user:gh-pass"}) {
			t.Fatalf("user deploy on A: logins %v, want ghcr.io only", got)
		}

		// Nothing reached host B or the local host: no compose run with a login.
		for name, h := range map[string]*stackHost{"B": se.hostB, "local": se.local} {
			for _, c := range h.fake.Calls() {
				if len(loginsOf(t, c)) != 0 || strings.Contains(c.DockerConfig, base64.StdEncoding.EncodeToString([]byte("gh-user:gh-pass"))) {
					t.Fatalf("host %s got logins: %s", name, c.DockerConfig)
				}
			}
		}
		for _, c := range se.hostB.fake.Calls()[bBefore:] {
			if c.Sub != "version" {
				t.Fatalf("host B ran %q during A's deploys", c.Sub)
			}
		}
		if logs := e.logs.String(); strings.Contains(logs, "gh-pass") || strings.Contains(logs, "priv-pass") {
			t.Fatal("a registry password is in the server log")
		}

		// Pulls through agent B: the user's pull carries only the shared login.
		pullAuth := func(b *browser, ref string) string {
			t.Helper()
			n := len(se.engB.PullAuths())
			code, body := b.body("POST", "/api/hosts/"+se.idB+"/images/pull", strings.NewReader(`{"ref":"`+ref+`"}`), "Content-Type", "application/json")
			if code != 200 {
				t.Fatalf("pull %s: %d %s", ref, code, body)
			}
			all := se.engB.PullAuths()
			if len(all) != n+1 {
				t.Fatalf("pull %s: engine B got %d pulls", ref, len(all)-n)
			}
			if all[n] == "" {
				return ""
			}
			raw, err := base64.URLEncoding.DecodeString(all[n])
			if err != nil {
				raw, err = base64.StdEncoding.DecodeString(all[n])
			}
			if err != nil {
				t.Fatalf("X-Registry-Auth %q: %v", all[n], err)
			}
			var a enginetest.Auth
			if err := json.Unmarshal(raw, &a); err != nil {
				t.Fatalf("X-Registry-Auth %s: %v", raw, err)
			}
			return a.Username + ":" + a.Password
		}
		if got := pullAuth(bob, "ghcr.io/team/app:1"); got != "gh-user:gh-pass" {
			t.Fatalf("user pull of a shared registry's image: %q", got)
		}
		if got := pullAuth(bob, "registry.example.com:5000/team/db:2"); got != "" {
			t.Fatalf("user pull of an unshared registry's image sent %q", got)
		}
		if got := pullAuth(e.admin, "registry.example.com:5000/team/db:2"); got != "priv-user:priv-pass" {
			t.Fatalf("admin pull of the unshared registry's image: %q", got)
		}
		if l := se.engA.PullAuths(); len(l) != 0 {
			t.Fatalf("engine A got pulls meant for B: %d", len(l))
		}
	})

	t.Run("adopt an external project on an agent host", func(t *testing.T) {
		legacy := "# legacy app\nservices:\n  web:\n    image: nginx:1.27\n    volumes:\n      - ./data:/data # site\n"
		se.engA.setHostFiles(map[string]string{"/srv/legacy/compose.yaml": legacy})
		se.engA.addContainers(composeContainer(hexID("d1"), "legacy", "web", "running", map[string]string{
			stacks.LabelWorkingDir:  "/srv/legacy",
			stacks.LabelConfigFiles: "/srv/legacy/compose.yaml",
		}))
		l := listStacks(t, e.admin, se.idA)
		i := slices.IndexFunc(l.External, func(x server.ExternalStackJSON) bool { return x.Project == "legacy" })
		if i < 0 || l.External[i].WorkingDir != "/srv/legacy" || l.External[i].Protected {
			t.Fatalf("external %+v", l.External)
		}
		// A plain create of a running project's name is refused.
		if code := e.admin.json("POST", "/api/hosts/"+se.idA+"/stacks", map[string]any{"name": "legacy", "compose": legacy, "env": ""}, nil); code != http.StatusConflict {
			t.Fatalf("create over a running project: %d", code)
		}
		var p server.AdoptPreviewJSON
		if code := e.admin.json("POST", "/api/hosts/"+se.idA+"/external-stacks/legacy/adopt-preview", nil, &p); code != 200 {
			t.Fatalf("adopt preview: %d", code)
		}
		if p.Source != "host" || !strings.Contains(p.Compose, "- /srv/legacy/data:/data # site") || !strings.Contains(p.Compose, "# legacy app") {
			t.Fatalf("preview %+v", p)
		}
		eventually(t, 5*time.Second, "helper containers removed", func() bool { return se.engA.Helpers() == 0 })

		st := createStack(t, e.admin, se.idA, "legacy", p.Compose, p.Env, true)
		if st.SourceKind != server.SourceAdopted || st.ContainerCount != 1 {
			t.Fatalf("adopted %+v", st.StackSummaryJSON)
		}
		stackOp(t, e.admin, "POST", "/api/hosts/"+se.idA+"/stacks/legacy/deploy", "")
		up := se.hostA.lastCall(t, "up")
		if !slices.Contains(up.Args, "legacy") || up.Stdin != p.Compose {
			t.Fatalf("adopt deploy argv %q stdin %q", up.Args, up.Stdin)
		}
		l = listStacks(t, e.admin, se.idA)
		if slices.ContainsFunc(l.External, func(x server.ExternalStackJSON) bool { return x.Project == "legacy" }) ||
			!slices.ContainsFunc(l.Stacks, func(x server.StackSummaryJSON) bool { return x.Name == "legacy" && x.ContainerCount == 1 }) {
			t.Fatalf("after adopt: stacks %+v external %+v", l.Stacks, l.External)
		}
	})

	t.Run("an agent without stacks says to update it", func(t *testing.T) {
		l := listStacks(t, e.admin, se.idC)
		if l.Runner.Enabled || !strings.Contains(l.Runner.Reason, "update it to 0.4 or later") {
			t.Fatalf("old agent runner %+v", l.Runner)
		}
		createStack(t, e.admin, se.idC, "web", webCompose, "GREETING=hi\n", false)
		var errBody struct {
			Error string `json:"error"`
		}
		code, body := e.admin.body("POST", "/api/hosts/"+se.idC+"/stacks/web/deploy", nil)
		if json.Unmarshal(body, &errBody); code != http.StatusConflict || !strings.Contains(errBody.Error, "update it") {
			t.Fatalf("deploy on an old agent: %d %s", code, body)
		}
		// Removing the record still works with force=1.
		stackOp(t, e.admin, "DELETE", "/api/hosts/"+se.idC+"/stacks/web?force=1", "")
	})

	t.Run("hostile stacks are refused by the server and by the runners", func(t *testing.T) {
		hostile := map[string]string{
			"provider": "services:\n  ai:\n    provider:\n      type: /bin/sh\n      options:\n        c: id\n",
			"include":  "include:\n  - /etc/boxship/compose.yaml\nservices:\n  web:\n    image: nginx\n",
		}
		for what, text := range hostile {
			// The server: validate reports it, create refuses it.
			var res struct {
				Errors []map[string]any `json:"errors"`
			}
			if code := e.admin.json("POST", "/api/hosts/local/stacks/validate", map[string]string{"name": "evil", "compose": text}, &res); code != 200 || len(res.Errors) == 0 {
				t.Fatalf("%s: validate %d %+v", what, code, res)
			}
			for _, h := range []string{hosts.LocalID, se.idA} {
				if code := e.admin.json("POST", "/api/hosts/"+h+"/stacks", map[string]any{"name": "evil", "compose": text, "env": ""}, nil); code != http.StatusBadRequest {
					t.Fatalf("%s: create on %s: %d, want 400", what, h, code)
				}
			}
			// A record that got into the database anyway is not deployed.
			row, err := e.st.CreateStack(ctx, store.StackRow{
				HostID: se.idA, Name: "evil-" + what, Compose: text, SourceKind: server.SourceEditor,
				CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
			}, func(int64) ([]byte, error) { return nil, nil })
			if err != nil {
				t.Fatal(err)
			}
			code, body := e.admin.body("POST", "/api/hosts/"+se.idA+"/stacks/"+row.Name+"/deploy", nil)
			if code != http.StatusBadRequest {
				t.Fatalf("%s: deploy of a tampered record: %d %s", what, code, body)
			}

			// The runners refuse it themselves: the local one directly, the
			// agent's over the tunnel as if the server had sent it.
			c, ok := e.hub.AgentHTTP(se.idA)
			if !ok {
				t.Fatal("no agent HTTP client for host A")
			}
			for name, r := range map[string]stacks.Runner{"local": se.local.runner, "agent": stacks.NewRemote(c)} {
				err := r.Deploy(ctx, "evil", stacks.DeployRequest{Compose: text}, stacks.Discard)
				if err == nil || !strings.Contains(err.Error(), "refused") {
					t.Fatalf("%s: %s runner: %v", what, name, err)
				}
			}
		}
		for name, h := range map[string]*stackHost{"local": se.local, "A": se.hostA} {
			for _, c := range h.fake.Calls() {
				if strings.Contains(c.Stdin, "provider") || strings.Contains(c.Stdin, "include") {
					t.Fatalf("host %s ran compose with a hostile file: %q", name, c.Args)
				}
			}
			if _, err := os.Stat(filepath.Join(h.dir, "evil")); err == nil {
				t.Fatalf("host %s wrote the hostile stack's files", name)
			}
		}
	})
}

// TestStackFromTemplate: an admin's template list and a GitLab-style Git
// host (one local TLS server), a stack created from a stack template (the
// compose file fetched once, the .env made from the user's values), then
// deployed on the local host. Not parallel: it sets safefetch's test hook.
func TestStackFromTemplate(t *testing.T) {
	const tplCompose = "services:\n  app:\n    image: nginx:latest\n    environment:\n      GREETING: ${GREETING}\n"
	var base string
	var rawFetches int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list.json":
			_, _ = fmt.Fprintf(w, `{"version":"3","templates":[
			  {"id":1,"type":3,"title":"E2E stack","description":"from GitLab",
			   "repository":{"url":%q,"stackfile":"web/compose.yaml"},
			   "env":[{"name":"GREETING","label":"Greeting","default":"hello"}]}]}`, base+"/team/apps#v2")
		case "/team/apps/-/raw/v2/web/compose.yaml":
			rawFetches++
			_, _ = io.WriteString(w, tplCompose)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	// httptest certificates name example.com; the path is GitLab's raw shape.
	base = "https://example.com:" + srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	t.Cleanup(safefetch.SetTestConfig(safefetch.TestConfig{
		Roots:         srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
		AllowLoopback: true,
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
	}))

	var local *stackHost
	e := newEnvWith(t, func(d *server.Deps, localAPI docker.API) {
		local = newStackHost(t, localAPI)
		d.LocalStacks = local.runner
		svc, err := settings.New(context.Background(), d.Store, nil)
		if err != nil {
			t.Fatal(err)
		}
		v := settings.Defaults()
		v.TemplatesURL = base + "/list.json"
		v.FetchPrivateNetworks = true
		if err := svc.Update(context.Background(), v); err != nil {
			t.Fatal(err)
		}
		d.Settings = svc
	})

	var list struct {
		Templates []templates.Template `json:"templates"`
	}
	if code := e.admin.json("GET", "/api/templates", nil, &list); code != 200 {
		t.Fatalf("templates: %d", code)
	}
	i := slices.IndexFunc(list.Templates, func(x templates.Template) bool { return x.Title == "E2E stack" })
	if i < 0 {
		t.Fatalf("the admin's template is not listed: %+v", list.Templates)
	}
	tpl := list.Templates[i]
	if tpl.Type != templates.TypeStack {
		t.Fatalf("template %+v", tpl)
	}

	var st server.StackJSON
	if code := e.admin.json("POST", "/api/hosts/local/templates/"+tpl.ID+"/stack", map[string]any{"name": "fromtpl", "env": map[string]string{"GREETING": "hi"}}, &st); code != http.StatusCreated {
		t.Fatalf("stack from template: %d", code)
	}
	if st.Compose != tplCompose || st.SourceKind != server.SourceGit || st.SourceRef != base+"/team/apps#v2" || st.DeployedAt != nil || rawFetches != 1 {
		t.Fatalf("stack %+v (fetches %d)", st, rawFetches)
	}
	if len(local.callsOf("up")) != 0 {
		t.Fatal("a template stack was deployed before review")
	}
	stackOp(t, e.admin, "POST", "/api/hosts/local/stacks/fromtpl/deploy", "")
	up := local.lastCall(t, "up")
	if up.Stdin != tplCompose || !strings.Contains(up.EnvFileData, "GREETING=") || !strings.Contains(up.EnvFileData, "hi") {
		t.Fatalf("deploy got stdin %q env %q", up.Stdin, up.EnvFileData)
	}
	if rawFetches != 1 {
		t.Fatalf("the compose file was fetched %d times; it is fetched once, at create", rawFetches)
	}
	local.noLoginDirs(t)
}
