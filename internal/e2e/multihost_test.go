package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// Container IDs on the agents' fake engines.
var (
	selfA = hexID("5a") // agent A's own container
	webA  = hexID("a1")
	selfB = hexID("5b")
	webB  = hexID("b1")
)

// twoAgents is an env with two agent hosts, each a real agent.Agent on its
// own fake engine, enrolled with join tokens from the API.
type twoAgents struct {
	*env
	idA, idB       string
	tokenA         string
	engA, engB     *xEngine
	agentA, agentB *runningAgent
}

func newTwoAgents(t *testing.T) *twoAgents {
	t.Helper()
	e := newEnv(t)
	ta := &twoAgents{env: e}
	ta.engA = startXEngine(t, "nas", "ENGINE-A", selfContainer(selfA), webContainer(webA, "web"))
	ta.engB = startXEngine(t, "pi", "ENGINE-B", selfContainer(selfB), webContainer(webB, "web"))
	var tokenB string
	ta.idA, ta.tokenA = e.addHost("nas")
	ta.idB, tokenB = e.addHost("pi")
	ta.agentA = e.startAgent("nas", ta.tokenA, ta.engA, selfA, "")
	ta.agentB = e.startAgent("pi", tokenB, ta.engB, selfB, "")
	for _, h := range []struct{ id, self, hostname string }{{ta.idA, selfA, "nas"}, {ta.idB, selfB, "pi"}} {
		got := e.waitHost(h.id, "online with its self container confirmed", func(x hosts.Host, ok bool) bool {
			return ok && x.Status == hosts.Online && x.SelfContainerID == h.self
		})
		if got.Kind != hosts.KindAgent || got.Agent == nil || got.Agent.Hostname != h.hostname || got.Engine.Version == "" {
			t.Fatalf("host %s: %+v (agent %+v)", h.id, got, got.Agent)
		}
		if len(got.SameEngineAs) != 0 {
			t.Fatalf("host %s claims the same engine as %v", h.id, got.SameEngineAs)
		}
	}
	return ta
}

// ndjsonLines decodes an NDJSON body.
func ndjsonLines(t *testing.T, body []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("not NDJSON: %q", sc.Bytes())
		}
		out = append(out, m)
	}
	return out
}

// streamDone checks that a progress stream ended with a done line and no
// error line, and returns that line.
func streamDone(t *testing.T, what string, code int, body []byte) map[string]any {
	t.Helper()
	if code != 200 {
		t.Fatalf("%s: %d %s", what, code, body)
	}
	lines := ndjsonLines(t, body)
	for _, l := range lines {
		if e, ok := l["error"]; ok {
			t.Fatalf("%s: error line %v", what, e)
		}
	}
	if len(lines) == 0 || lines[len(lines)-1]["done"] != true {
		t.Fatalf("%s: no done line: %s", what, body)
	}
	return lines[len(lines)-1]
}

// openConsole opens a console on container and authenticates it.
func openConsole(t *testing.T, ctx context.Context, b *browser, hostID, container string) *websocket.Conn {
	t.Helper()
	conn, code, err := b.ws(ctx, "/api/hosts/"+hostID+"/containers/"+container+"/exec")
	if err != nil {
		t.Fatalf("console handshake: %d %v", code, err)
	}
	auth, _ := json.Marshal(map[string]string{"type": "auth", "csrf": b.csrf})
	if err := conn.Write(ctx, websocket.MessageText, auth); err != nil {
		t.Fatal(err)
	}
	return conn
}

// consoleSays sends line as stdin and waits until the output contains it.
func consoleSays(t *testing.T, ctx context.Context, conn *websocket.Conn, line string) {
	t.Helper()
	if err := conn.Write(ctx, websocket.MessageBinary, []byte(line+"\n")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	readUntil(t, ctx, conn, "console echo of "+line, func(typ websocket.MessageType, b []byte) bool {
		if typ == websocket.MessageText {
			t.Fatalf("console sent %s before echoing %q", b, line)
		}
		out.Write(b)
		return strings.Contains(out.String(), line)
	})
}

// lastExec waits for the newest console exec on x after n earlier ones.
func lastExec(t *testing.T, x *xEngine, n int) *fakeExec {
	t.Helper()
	var ex *fakeExec
	eventually(t, 5*time.Second, "exec created", func() bool {
		all := x.Execs()
		if len(all) > n {
			ex = all[len(all)-1]
			return true
		}
		return false
	})
	return ex
}

// assertHungUp checks that a console closed without "exit" made the
// server hang the shell up (Ctrl-C, then Ctrl-D) and that it ended.
func assertHungUp(t *testing.T, ex *fakeExec) {
	t.Helper()
	select {
	case <-ex.ended:
	case <-time.After(10 * time.Second):
		t.Fatalf("the console shell still runs after the console closed; its input: %q", ex.Input())
	}
	in := ex.Input()
	if !bytes.HasSuffix(in, []byte{0x03, 0x04}) {
		t.Fatalf("console input %q does not end with Ctrl-C, Ctrl-D", in)
	}
}

// TestMultiHost runs every Milestone 2 route group, streams included,
// against agent hosts through real tunnels, then per-host access, join
// token reuse, agent restart and host removal. The subtests share one
// server and run in order.
func TestMultiHost(t *testing.T) {
	t.Parallel()
	ta := newTwoAgents(t)
	e := ta.env
	A, B := "/api/hosts/"+ta.idA, "/api/hosts/"+ta.idB
	ctx := context.Background()

	t.Run("hosts list shows both agents and local", func(t *testing.T) {
		hs := e.admin.listHosts()
		for _, id := range []string{hosts.LocalID, ta.idA, ta.idB} {
			if h, ok := findHost(hs, id); !ok || h.Status != hosts.Online {
				t.Fatalf("host %s: %+v (present %v)", id, h, ok)
			}
		}
		if h, _ := findHost(hs, ta.idA); h.Agent.Fingerprint == "" || h.Agent.RemoteAddr == "" {
			t.Fatalf("admin does not see the agent details: %+v", h.Agent)
		}
	})

	t.Run("containers: list, inspect, top, actions, rename, remove reach the right engine", func(t *testing.T) {
		var list []struct{ ID, Name string }
		if code := e.admin.json("GET", A+"/containers?all=1", nil, &list); code != 200 {
			t.Fatalf("list: %d", code)
		}
		ids := []string{}
		for _, c := range list {
			ids = append(ids, c.ID)
		}
		if !slices.Contains(ids, webA) || !slices.Contains(ids, selfA) || slices.Contains(ids, webB) {
			t.Fatalf("host A lists %v", ids)
		}
		if code := e.admin.json("GET", B+"/containers", nil, &list); code != 200 || len(list) != 2 || !slices.ContainsFunc(list, func(c struct{ ID, Name string }) bool { return c.ID == webB }) {
			t.Fatalf("host B lists %d %+v", code, list)
		}
		var detail map[string]any
		if code := e.admin.json("GET", A+"/containers/web", nil, &detail); code != 200 {
			t.Fatalf("inspect: %d", code)
		}
		var top struct{ Processes [][]string }
		if code := e.admin.json("GET", A+"/containers/"+webA+"/top", nil, &top); code != 200 || len(top.Processes) != 1 {
			t.Fatalf("top: %d %+v", code, top)
		}
		for _, act := range []string{"stop", "start", "restart", "kill", "pause", "unpause"} {
			if code := e.admin.json("POST", A+"/containers/"+webA+"/"+act, nil, nil); code != http.StatusNoContent {
				t.Fatalf("%s: %d", act, code)
			}
		}
		if code := e.admin.json("POST", A+"/containers/"+webA+"/rename", map[string]string{"name": "web2"}, nil); code != http.StatusNoContent {
			t.Fatalf("rename: %d", code)
		}
		if code := e.admin.json("DELETE", A+"/containers/"+webA+"?force=1", nil, nil); code != http.StatusNoContent {
			t.Fatalf("remove: %d", code)
		}
		want := []string{"stop", "start", "restart", "kill", "pause", "unpause", "rename", "remove"}
		got := ta.engA.Actions()
		if len(got) != len(want) {
			t.Fatalf("engine A saw %v", got)
		}
		for i, w := range want {
			if got[i] != w+" "+webA {
				t.Fatalf("engine A action %d = %q, want %q", i, got[i], w+" "+webA)
			}
		}
		if n := len(ta.engB.Actions()); n != 0 {
			t.Fatalf("engine B saw %v", ta.engB.Actions())
		}
	})

	t.Run("self-protection: the agent's own container is refused", func(t *testing.T) {
		before := len(ta.engA.Actions())
		for _, act := range []string{"stop", "kill", "pause"} {
			if code := e.admin.json("POST", A+"/containers/"+selfA+"/"+act, nil, nil); code != http.StatusConflict {
				t.Fatalf("%s of the agent's container: %d, want 409", act, code)
			}
		}
		if code := e.admin.json("DELETE", A+"/containers/boxship-agent?force=1", nil, nil); code != http.StatusConflict {
			t.Fatalf("remove of the agent's container by name: %d, want 409", code)
		}
		if code := e.admin.json("POST", A+"/containers/"+selfA+"/recreate", map[string]any{"spec": map[string]string{"image": "busybox"}}, nil); code != http.StatusConflict {
			t.Fatalf("recreate of the agent's container: %d, want 409", code)
		}
		if got := ta.engA.Actions()[before:]; len(got) != 0 {
			t.Fatalf("refused actions reached the engine: %v", got)
		}
		// Another host's agent container is not protected on host A's
		// engine (different engines), but host B protects its own.
		if code := e.admin.json("POST", B+"/containers/"+selfB+"/stop", nil, nil); code != http.StatusConflict {
			t.Fatalf("stop of agent B's container: %d, want 409", code)
		}
	})

	t.Run("logs: download and live WebSocket", func(t *testing.T) {
		code, body := e.admin.body("GET", A+"/containers/"+webA+"/logs?tail=10", nil)
		if code != 200 || !strings.Contains(string(body), "line 1\nline 2\nline 3\n") || bytes.ContainsAny(body, "\x01\x02") {
			t.Fatalf("logs download: %d %q", code, body)
		}
		conn, status, err := e.admin.ws(ctx, A+"/containers/"+webA+"/logs?follow=1&tail=10")
		if err != nil {
			t.Fatalf("live logs: %d %v", status, err)
		}
		defer conn.CloseNow()
		var all strings.Builder
		readUntil(t, ctx, conn, "followed log line", func(typ websocket.MessageType, b []byte) bool {
			all.Write(b)
			return strings.Contains(all.String(), "line 6\n")
		})
		conn.Close(websocket.StatusNormalClosure, "")
	})

	t.Run("console: echo, exit code, and hang-up when the console closes", func(t *testing.T) {
		n := len(ta.engA.Execs())
		conn := openConsole(t, ctx, e.admin, ta.idA, webA)
		ex := lastExec(t, ta.engA, n)
		consoleSays(t, ctx, conn, "echo dp-42")
		if err := conn.Write(ctx, websocket.MessageBinary, []byte("exit\n")); err != nil {
			t.Fatal(err)
		}
		readUntil(t, ctx, conn, "exit frame", func(typ websocket.MessageType, b []byte) bool {
			var m struct {
				Type string
				Code *int
			}
			if typ != websocket.MessageText || json.Unmarshal(b, &m) != nil || m.Type != "exit" {
				return false
			}
			if m.Code == nil || *m.Code != 0 {
				t.Fatalf("exit frame %s, want code 0", b)
			}
			return true
		})
		if st, _, err := closeStatus(ctx, conn, 5*time.Second); err != nil || st != websocket.StatusNormalClosure {
			t.Fatalf("close after exit: %v %v", st, err)
		}
		if bytes.ContainsAny(ex.Input(), "\x03\x04") {
			t.Fatalf("a console that exited was hung up: %q", ex.Input())
		}

		// Closed by the browser without "exit": the shell is hung up.
		conn = openConsole(t, ctx, e.admin, ta.idA, webA)
		ex = lastExec(t, ta.engA, n+1)
		consoleSays(t, ctx, conn, "sleep 300")
		conn.Close(websocket.StatusNormalClosure, "tab closed")
		assertHungUp(t, ex)
	})

	t.Run("stats WebSocket", func(t *testing.T) {
		conn, status, err := e.admin.ws(ctx, A+"/containers/"+webA+"/stats")
		if err != nil {
			t.Fatalf("stats: %d %v", status, err)
		}
		defer conn.CloseNow()
		readUntil(t, ctx, conn, "stats sample", func(_ websocket.MessageType, b []byte) bool {
			var s struct {
				Type     string
				MemLimit int64 `json:"memLimit"`
			}
			if json.Unmarshal(b, &s) != nil || s.Type == "error" {
				t.Fatalf("stats frame %s", b)
			}
			return s.MemLimit == 1<<30
		})
		conn.Close(websocket.StatusNormalClosure, "")
	})

	t.Run("events WebSocket", func(t *testing.T) {
		conn, status, err := e.admin.ws(ctx, A+"/events?type=container")
		if err != nil {
			t.Fatalf("events: %d %v", status, err)
		}
		defer conn.CloseNow()
		readUntil(t, ctx, conn, "start event", func(_ websocket.MessageType, b []byte) bool {
			var ev struct{ Type, Action, ActorName string }
			_ = json.Unmarshal(b, &ev)
			return ev.Type == "container" && ev.Action == "start" && ev.ActorName == "web"
		})
		conn.Close(websocket.StatusNormalClosure, "")
	})

	t.Run("image pull streams NDJSON progress", func(t *testing.T) {
		code, body := e.admin.body("POST", A+"/images/pull", strings.NewReader(`{"ref":"busybox:latest"}`), "Content-Type", "application/json")
		done := streamDone(t, "pull", code, body)
		if done["imageId"] != fakeImageID || fmt.Sprint(done["tags"]) != "[busybox:latest]" {
			t.Fatalf("pull done line %v", done)
		}
		if lines := ndjsonLines(t, body); len(lines) < 4 {
			t.Fatalf("pull streamed %d lines", len(lines))
		}
	})

	t.Run("image build (Dockerfile mode) through the tunnel", func(t *testing.T) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("options", `{"mode":"dockerfile","tags":["e2e:1"]}`)
		fw, _ := mw.CreateFormFile("dockerfile", "Dockerfile")
		_, _ = io.WriteString(fw, "FROM busybox:latest\nRUN echo built > /built\n")
		_ = mw.Close()
		code, body := e.admin.body("POST", A+"/images/build", &buf, "Content-Type", mw.FormDataContentType())
		done := streamDone(t, "build", code, body)
		if done["imageId"] != fmt.Sprintf("sha256:%064x", 0xb0001) {
			t.Fatalf("build done line %v", done)
		}
		if b := ta.engA.Builds(); len(b) != 1 || !strings.HasPrefix(b[0], "FROM busybox:latest") {
			t.Fatalf("engine A built %q", b)
		}
	})

	t.Run("image import upload and export download keep every byte", func(t *testing.T) {
		size := int64(32 << 20)
		if testing.Short() {
			size = 1 << 20
		}
		h := sha256.New()
		upload := io.TeeReader(enginetest.SaveData(size), h)
		code, body := e.admin.body("POST", A+"/images/import", upload, "Content-Type", "application/x-tar")
		streamDone(t, "import", code, body)
		gotSHA, gotN := ta.engA.Loaded()
		if gotN != size || gotSHA != hex.EncodeToString(h.Sum(nil)) {
			t.Fatalf("engine A loaded %d bytes (sha %s), sent %d", gotN, gotSHA, size)
		}

		ta.engA.Lock()
		ta.engA.SaveSize = size
		ta.engA.Unlock()
		res := e.admin.do("GET", A+"/images/"+strings.TrimPrefix(fakeImageID, "sha256:")+"/export", nil)
		defer res.Body.Close()
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
			t.Fatalf("export: %d %v", res.StatusCode, res.Header)
		}
		want := sha256.New()
		_, _ = io.Copy(want, enginetest.SaveData(size))
		got := sha256.New()
		n, err := io.Copy(got, res.Body)
		if err != nil || n != size || !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
			t.Fatalf("export: %d bytes, err %v, same content %v", n, err, bytes.Equal(got.Sum(nil), want.Sum(nil)))
		}
	})

	t.Run("lists: images, image history, networks, volumes, overview", func(t *testing.T) {
		for _, c := range []struct{ path, want string }{
			{A + "/images", "nginx:latest"},
			{A + "/images/" + strings.TrimPrefix(fakeImageID, "sha256:") + "/history", "CMD"},
			{A + "/networks", "bridge"},
			{A + "/volumes", "appdata"},
			{A + "/overview", "27.0.0-fake"},
		} {
			code, body := e.admin.body("GET", c.path, nil)
			if code != 200 || !strings.Contains(string(body), c.want) {
				t.Fatalf("GET %s: %d %s", c.path, code, body)
			}
		}
	})

	t.Run("create a container from a spec, read its spec; create and remove a network and a volume", func(t *testing.T) {
		var made struct{ ID string }
		spec := map[string]any{"spec": map[string]any{"image": "nginx:latest", "name": "made"}, "pull": "never", "start": true}
		if code := e.admin.json("POST", A+"/containers", spec, &made); code != http.StatusCreated || made.ID == "" {
			t.Fatalf("create: %d %+v", code, made)
		}
		acts := ta.engA.Actions()
		if !slices.Contains(acts, "create "+made.ID) || !slices.Contains(acts, "start "+made.ID) {
			t.Fatalf("engine A saw %v", acts)
		}
		var got struct{ Image string }
		if code := e.admin.json("GET", A+"/containers/made/spec", nil, &got); code != 200 || got.Image != "nginx:latest" {
			t.Fatalf("spec: %d %+v", code, got)
		}
		var nw struct{ ID string }
		if code := e.admin.json("POST", A+"/networks", map[string]any{"name": "e2e-net", "driver": "bridge"}, &nw); code != http.StatusCreated || nw.ID == "" {
			t.Fatalf("network create: %d", code)
		}
		if code := e.admin.json("DELETE", A+"/networks/e2e-net", nil, nil); code != http.StatusNoContent {
			t.Fatalf("network remove: %d", code)
		}
		if code := e.admin.json("DELETE", A+"/networks/bridge", nil, nil); code != http.StatusConflict {
			t.Fatalf("removing bridge: %d, want 409", code)
		}
		if code := e.admin.json("POST", A+"/volumes", map[string]any{"name": "e2e-vol", "driver": "local"}, nil); code != http.StatusCreated {
			t.Fatalf("volume create: %d", code)
		}
		if code := e.admin.json("DELETE", A+"/volumes/e2e-vol", nil, nil); code != http.StatusNoContent {
			t.Fatalf("volume remove: %d", code)
		}
	})

	t.Run("volume browse runs the helper on the agent's engine", func(t *testing.T) {
		var l struct {
			Entries []struct{ Name, Type string }
		}
		if code := e.admin.json("GET", A+"/volumes/appdata/files?path=", nil, &l); code != 200 ||
			len(l.Entries) != 1 || l.Entries[0].Name != "hello.txt" || l.Entries[0].Type != "file" {
			t.Fatalf("listing: %d %+v", code, l)
		}
		res := e.admin.do("GET", A+"/volumes/appdata/files/content?path=hello.txt", nil)
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || string(body) != "dp-42\n" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
			t.Fatalf("download: %d %q %v", res.StatusCode, body, res.Header)
		}
		if code := e.admin.json("GET", A+"/volumes/appdata/files/content?path=missing.txt", nil, nil); code != http.StatusNotFound {
			t.Fatalf("missing file: %d, want 404", code)
		}
		if code := e.admin.json("GET", A+"/volumes/nosuchvol/files?path=", nil, nil); code != http.StatusNotFound {
			t.Fatalf("missing volume: %d, want 404", code)
		}
		eventually(t, 5*time.Second, "helper containers removed", func() bool { return ta.engA.Helpers() == 0 })
	})

	t.Run("unknown host is 404 on HTTP and WebSocket", func(t *testing.T) {
		if code := e.admin.json("GET", "/api/hosts/zzzzzzzzzzzz/containers", nil, nil); code != http.StatusNotFound {
			t.Fatalf("unknown host: %d", code)
		}
		if _, code, err := e.admin.ws(ctx, "/api/hosts/zzzzzzzzzzzz/events"); err == nil || code != http.StatusNotFound {
			t.Fatalf("unknown host events socket: %d %v", code, err)
		}
	})

	t.Run("a user granted host A only", func(t *testing.T) {
		bobID := e.createUser("bob")
		grant(t, e, bobID, ta.idA)
		bob := e.signIn("bob", testPassword)
		hs := bob.listHosts()
		if len(hs) != 1 || hs[0].ID != ta.idA {
			t.Fatalf("bob sees %+v", hs)
		}
		if hs[0].Agent != nil && (hs[0].Agent.Fingerprint != "" || hs[0].Agent.RemoteAddr != "") {
			t.Fatalf("bob sees admin-only agent fields: %+v", hs[0].Agent)
		}
		if code := bob.json("GET", A+"/containers", nil, nil); code != 200 {
			t.Fatalf("bob on host A: %d", code)
		}
		for _, p := range []string{B + "/containers", "/api/hosts/local/containers", B + "/volumes/appdata/files?path="} {
			if code := bob.json("GET", p, nil, nil); code != http.StatusNotFound {
				t.Fatalf("bob GET %s: %d, want 404", p, code)
			}
		}
		if code := bob.json("POST", B+"/containers/"+webB+"/stop", nil, nil); code != http.StatusNotFound {
			t.Fatalf("bob stop on host B: %d, want 404", code)
		}
		for _, p := range []string{B + "/events", B + "/containers/" + webB + "/stats", B + "/containers/" + webB + "/exec", B + "/containers/" + webB + "/logs?follow=1"} {
			if _, code, err := bob.ws(ctx, p); err == nil || code != http.StatusNotFound {
				t.Fatalf("bob socket %s: %d %v, want 404", p, code, err)
			}
		}
		// No console in BoxShip's own containers for non-admins.
		if _, code, err := bob.ws(ctx, A+"/containers/"+selfA+"/exec"); err == nil || code != http.StatusForbidden {
			t.Fatalf("bob console in the agent's container: %d %v, want 403", code, err)
		}
		conn := openConsole(t, ctx, bob, ta.idA, webA)
		consoleSays(t, ctx, conn, "id")
		conn.Close(websocket.StatusNormalClosure, "")
		if code := bob.json("POST", "/api/hosts", map[string]string{"name": "evil"}, nil); code != http.StatusForbidden {
			t.Fatalf("bob adds a host: %d, want 403", code)
		}
	})

	t.Run("the join token is single use", func(t *testing.T) {
		thief := e.startAgent("thief", ta.tokenA, startXEngine(t, "thief", "ENGINE-T"), "", "")
		eventually(t, 15*time.Second, "second enrolment with the same token refused", func() bool {
			return strings.Contains(thief.logs.String(), "join token rejected")
		})
		h, _ := findHost(e.admin.listHosts(), ta.idA)
		if h.Status != hosts.Online || h.Agent.Hostname != "nas" {
			t.Fatalf("host A after the stolen-token attempt: %+v %+v", h, h.Agent)
		}
		thief.stop(t)
	})

	t.Run("agent restart: offline, then online again with its key", func(t *testing.T) {
		dataDir := ta.agentA.DataDir
		ta.agentA.stop(t)
		e.waitHost(ta.idA, "offline", func(h hosts.Host, ok bool) bool { return ok && h.Status == hosts.Offline })
		// No join token this time: the pinned key authenticates it.
		ta.agentA = e.startAgent("nas-again", "", ta.engA, selfA, dataDir)
		e.waitOnline(ta.idA)
		if code := e.admin.json("GET", A+"/containers", nil, nil); code != 200 {
			t.Fatalf("containers after reconnect: %d", code)
		}
	})

	t.Run("host removal ends its open streams and its agent's session", func(t *testing.T) {
		conn, status, err := e.admin.ws(ctx, B+"/containers/"+webB+"/stats")
		if err != nil {
			t.Fatalf("stats: %d %v", status, err)
		}
		defer conn.CloseNow()
		readUntil(t, ctx, conn, "first stats sample", func(websocket.MessageType, []byte) bool { return true })
		if code := e.admin.json("DELETE", B, nil, nil); code != http.StatusNoContent {
			t.Fatalf("remove host B: %d", code)
		}
		if _, _, err := closeStatus(ctx, conn, 10*time.Second); err != nil {
			t.Fatalf("stats socket on a removed host: %v", err)
		}
		eventually(t, 10*time.Second, "agent B told it was removed", func() bool {
			return strings.Contains(ta.agentB.logs.String(), "this host was removed from BoxShip")
		})
		if _, ok := findHost(e.admin.listHosts(), ta.idB); ok {
			t.Fatal("host B still listed")
		}
		if code := e.admin.json("GET", B+"/containers", nil, nil); code != http.StatusNotFound {
			t.Fatalf("removed host: %d, want 404", code)
		}
		// Host A is unaffected.
		if code := e.admin.json("GET", A+"/containers", nil, nil); code != 200 {
			t.Fatalf("host A after removing B: %d", code)
		}
	})
}

// grant replaces the user's direct host grants through the users API.
func grant(t *testing.T, e *env, userID int64, hostIDs ...string) {
	t.Helper()
	var u struct {
		HostsVersion string `json:"hostsVersion"`
	}
	path := fmt.Sprintf("/api/users/%d", userID)
	if code := e.admin.json("GET", path, nil, &u); code != 200 {
		t.Fatalf("get user: %d", code)
	}
	if hostIDs == nil {
		hostIDs = []string{}
	}
	if code := e.admin.json("PUT", path+"/hosts", map[string]any{"hostIds": hostIDs, "version": u.HostsVersion}, nil); code/100 != 2 {
		t.Fatalf("grant hosts %v: %d", hostIDs, code)
	}
}

// TestAccessRevocationEndsOpenStreams: taking a user's access to a host
// away closes their open sockets on it (console, stats, events, live logs)
// at the next re-check, and the console's shell is hung up. The re-check
// runs every 30 s (internal/server.wsSessionRecheck, not reachable from
// this package), so this test is slow and skipped under -short.
func TestAccessRevocationEndsOpenStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 30 s access re-check")
	}
	t.Parallel()
	e := newEnv(t)
	eng := startXEngine(t, "nas", "ENGINE-R", selfContainer(selfA), webContainer(webA, "web"))
	id, token := e.addHost("nas")
	e.startAgent("nas", token, eng, selfA, "")
	e.waitOnline(id)
	A := "/api/hosts/" + id
	ctx := context.Background()

	carolID := e.createUser("carol")
	grant(t, e, carolID, id)
	carol := e.signIn("carol", testPassword)

	console := openConsole(t, ctx, carol, id, webA)
	defer console.CloseNow()
	ex := lastExec(t, eng, 0)
	consoleSays(t, ctx, console, "sleep 300")
	var socks []*websocket.Conn
	for _, p := range []string{A + "/containers/" + webA + "/stats", A + "/events", A + "/containers/" + webA + "/logs?follow=1"} {
		c, code, err := carol.ws(ctx, p)
		if err != nil {
			t.Fatalf("%s: %d %v", p, code, err)
		}
		defer c.CloseNow()
		readUntil(t, ctx, c, p, func(websocket.MessageType, []byte) bool { return true })
		socks = append(socks, c)
	}

	grant(t, e, carolID) // none
	if code := carol.json("GET", A+"/containers", nil, nil); code != http.StatusNotFound {
		t.Fatalf("HTTP after revocation: %d, want 404 at once", code)
	}
	for i, c := range append([]*websocket.Conn{console}, socks...) {
		st, last, err := closeStatus(ctx, c, 45*time.Second)
		if err != nil || st != websocket.StatusPolicyViolation {
			t.Fatalf("socket %d after revocation: status %v, err %v, last frame %s", i, st, err, last)
		}
	}
	assertHungUp(t, ex)
}
