package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/settings"
)

// setExecTiming shortens the console's auth wait and idle "minute" for one test.
func setExecTiming(t *testing.T, authWait, minute time.Duration) {
	t.Helper()
	oldA, oldM := execAuthWait.Load(), consoleMinute.Load()
	if authWait > 0 {
		execAuthWait.Store(int64(authWait))
	}
	if minute > 0 {
		consoleMinute.Store(int64(minute))
	}
	t.Cleanup(func() {
		execAuthWait.Store(oldA)
		consoleMinute.Store(oldM)
	})
}

func dialExec(ctx context.Context, srv *httptest.Server, e *env, query string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
	h := http.Header{"Cookie": []string{e.cookie.String()}}
	for k, v := range hdr {
		h[k] = v
	}
	return websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/containers/abc/exec"+query, &websocket.DialOptions{HTTPHeader: h})
}

func execSendJSON(t *testing.T, ctx context.Context, conn *websocket.Conn, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
}

// openConsole dials and authenticates.
func openConsole(t *testing.T, ctx context.Context, srv *httptest.Server, e *env, query string) *websocket.Conn {
	t.Helper()
	conn, _, err := dialExec(ctx, srv, e, query, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	execSendJSON(t, ctx, conn, map[string]string{"type": "auth", "csrf": e.csrf})
	return conn
}

// readOutput reads binary frames until their concatenation contains want.
func execReadOutput(t *testing.T, ctx context.Context, conn *websocket.Conn, want string) {
	t.Helper()
	var got bytes.Buffer
	for !strings.Contains(got.String(), want) {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v (got %q, want %q)", err, got.String(), want)
		}
		if typ != websocket.MessageBinary {
			t.Fatalf("unexpected text frame %s", data)
		}
		got.Write(data)
	}
}

// readControl skips binary frames and returns the next text frame.
func execReadControl(t *testing.T, ctx context.Context, conn *websocket.Conn) map[string]any {
	t.Helper()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if typ == websocket.MessageText {
			var m map[string]any
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			return m
		}
	}
}

// wantClosed reads until the socket closes and checks the close status.
func execWantClosed(t *testing.T, ctx context.Context, conn *websocket.Conn, status websocket.StatusCode) {
	t.Helper()
	for {
		_, _, err := conn.Read(ctx)
		if err == nil {
			continue
		}
		if got := websocket.CloseStatus(err); got != status {
			t.Fatalf("close status %v (err %v), want %v", got, err, status)
		}
		return
	}
}

func execCalls(f *dockertest.FakeAPI) []string {
	var out []string
	for _, c := range f.Recorded() {
		if strings.HasPrefix(c, "exec ") {
			out = append(out, c)
		}
	}
	return out
}

func execWaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestExecRequiresAuthFrame(t *testing.T) {
	setExecTiming(t, 200*time.Millisecond, 0)
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := dialExec(ctx, srv, e, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	execWantClosed(t, ctx, conn, websocket.StatusPolicyViolation)
	if c := execCalls(e.fake); len(c) != 0 {
		t.Fatalf("exec created without auth: %v", c)
	}
}

func TestExecWrongCSRFRejected(t *testing.T) {
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	for _, tc := range []struct {
		name string
		typ  websocket.MessageType
		data string
	}{
		{"wrong token", websocket.MessageText, `{"type":"auth","csrf":"wrong"}`},
		{"empty token", websocket.MessageText, `{"type":"auth","csrf":""}`},
		{"not auth", websocket.MessageText, `{"type":"resize","cols":80,"rows":24}`},
		{"binary first", websocket.MessageBinary, `{"type":"auth","csrf":"` + e.csrf + `"}`},
		{"not json", websocket.MessageText, `hello`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, _, err := dialExec(ctx, srv, e, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if err := conn.Write(ctx, tc.typ, []byte(tc.data)); err != nil {
				t.Fatal(err)
			}
			execWantClosed(t, ctx, conn, websocket.StatusPolicyViolation)
		})
	}
	if c := execCalls(e.fake); len(c) != 0 {
		t.Fatalf("exec created without auth: %v", c)
	}
}

func TestExecCrossOriginRejected(t *testing.T) {
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := dialExec(ctx, srv, e, "", http.Header{"Origin": []string{"https://evil.example"}})
	if err == nil {
		t.Fatal("cross-origin console accepted")
	}
	if resp == nil || resp.StatusCode != 403 {
		t.Fatalf("resp %+v err %v", resp, err)
	}
	if c := execCalls(e.fake); len(c) != 0 {
		t.Fatalf("exec created: %v", c)
	}
}

func TestExecRequiresSession(t *testing.T) {
	e := newEnv(t, nil)
	wantError(t, do(e.h, "GET", "/api/hosts/local/containers/abc/exec", "", nil), 401, "not signed in")
}

func TestExecEchoAndExit(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.ExecExitCode = 3 })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "?cmd=/bin/bash&cmd=-l&user=app:staff&cols=120&rows=40")
	if err := conn.Write(ctx, websocket.MessageBinary, []byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	execReadOutput(t, ctx, conn, "hi\n")
	if err := conn.Write(ctx, websocket.MessageBinary, []byte("exit\n")); err != nil {
		t.Fatal(err)
	}
	m := execReadControl(t, ctx, conn)
	if m["type"] != "exit" || m["code"] != float64(3) {
		t.Fatalf("control %v", m)
	}
	execWantClosed(t, ctx, conn, websocket.StatusNormalClosure)
	if c := execCalls(e.fake); !slices.Equal(c, []string{"exec abc cmd=/bin/bash,-l user=app:staff size=120x40"}) {
		t.Fatalf("calls %v", c)
	}
	execWaitFor(t, "session closed", func() bool { return e.fake.ExecSessions()[0].Closed() })
}

func TestExecDefaultCommandIsSh(t *testing.T) {
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	if err := conn.Write(ctx, websocket.MessageBinary, []byte("x")); err != nil {
		t.Fatal(err)
	}
	execReadOutput(t, ctx, conn, "x")
	if c := execCalls(e.fake); !slices.Equal(c, []string{"exec abc cmd=/bin/sh user= size=0x0"}) {
		t.Fatalf("calls %v", c)
	}
}

func TestExecResizeForwarded(t *testing.T) {
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	execSendJSON(t, ctx, conn, map[string]any{"type": "resize", "cols": 132, "rows": 43})
	// A marker after the resize: once it is echoed, the resize was handled.
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("m"))
	execReadOutput(t, ctx, conn, "m")
	if r := e.fake.ExecSessions()[0].Resizes(); !slices.Equal(r, [][2]uint{{132, 43}}) {
		t.Fatalf("resizes %v", r)
	}
}

func TestExecResizeBounds(t *testing.T) {
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	for _, sz := range [][2]int{{0, 24}, {80, 0}, {5000, 24}, {80, 5000}, {-1, 10}} {
		execSendJSON(t, ctx, conn, map[string]any{"type": "resize", "cols": sz[0], "rows": sz[1]})
	}
	execSendJSON(t, ctx, conn, map[string]any{"type": "resize", "cols": 1000, "rows": 1})
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("m"))
	execReadOutput(t, ctx, conn, "m")
	if r := e.fake.ExecSessions()[0].Resizes(); !slices.Equal(r, [][2]uint{{1000, 1}}) {
		t.Fatalf("resizes %v", r)
	}
}

func TestExecCmdValidation(t *testing.T) {
	e := newEnv(t, nil)
	many := strings.Repeat("&cmd=a", 17)[1:]
	for _, q := range []string{
		"?" + many,
		"?cmd=",
		"?cmd=/bin/sh&cmd=",
		"?cmd=/bin/sh%00x",
		"?cmd=" + strings.Repeat("a", 257),
		"?cols=0", "?rows=1001", "?cols=abc",
	} {
		rec := e.req("GET", "/api/hosts/local/containers/abc/exec"+q)
		if rec.Code != 400 {
			t.Errorf("%.40s: %d %s", q, rec.Code, rec.Body)
		}
	}
	wantError(t, e.req("GET", "/api/hosts/local/containers/bad%20id/exec"), 400, "invalid container id")
	if c := execCalls(e.fake); len(c) != 0 {
		t.Fatalf("exec created: %v", c)
	}
}

func TestExecUserValidation(t *testing.T) {
	e := newEnv(t, nil)
	for _, u := range []string{"a%20b", "root%3Bid", "a:b:c", strings.Repeat("u", 65), "%24(id)"} {
		rec := e.req("GET", "/api/hosts/local/containers/abc/exec?user="+u)
		if rec.Code != 400 {
			t.Errorf("user %q: %d %s", u, rec.Code, rec.Body)
		}
	}
}

func TestExecIdleTimeout(t *testing.T) {
	setExecTiming(t, 0, 100*time.Millisecond) // one setting "minute" = 100 ms
	e := newEnv(t, nil)
	v := settings.Defaults()
	v.ConsoleIdleMinutes = 1
	if rec := do(e.h, "PUT", "/api/settings/server", settingsBody(t, v), map[string]string{csrfHeader: e.csrf}, e.cookie); rec.Code != 200 {
		t.Fatalf("put settings %d %s", rec.Code, rec.Body)
	}
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	// Activity keeps it open past one timeout period.
	for range 4 {
		time.Sleep(50 * time.Millisecond)
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("."))
	}
	execReadOutput(t, ctx, conn, "....")
	start := time.Now()
	m := execReadControl(t, ctx, conn)
	if m["type"] != "error" || !strings.Contains(m["message"].(string), "without activity") {
		t.Fatalf("control %v", m)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("idle close after %v", d)
	}
	execWantClosed(t, ctx, conn, websocket.StatusNormalClosure)
	execWaitFor(t, "session closed", func() bool { return e.fake.ExecSessions()[0].Closed() })
}

func TestExecIdleZeroMeansNever(t *testing.T) {
	setExecTiming(t, 0, 10*time.Millisecond)
	e := newEnv(t, nil)
	v := settings.Defaults()
	v.ConsoleIdleMinutes = 0
	if rec := do(e.h, "PUT", "/api/settings/server", settingsBody(t, v), map[string]string{csrfHeader: e.csrf}, e.cookie); rec.Code != 200 {
		t.Fatalf("put settings %d %s", rec.Code, rec.Body)
	}
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	time.Sleep(300 * time.Millisecond)
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("still here"))
	execReadOutput(t, ctx, conn, "still here")
}

func TestExecConcurrencyCap(t *testing.T) {
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// One user reaches the per-user cap first (the server-wide cap of
	// maxConsoles uses the same path with 503).
	conns := make([]*websocket.Conn, 0, maxConsolesPerUser)
	for i := range maxConsolesPerUser {
		c := openConsole(t, ctx, srv, e, "")
		_ = c.Write(ctx, websocket.MessageBinary, []byte{'a' + byte(i)})
		execReadOutput(t, ctx, c, string(rune('a'+i)))
		conns = append(conns, c)
	}
	_, resp, err := dialExec(ctx, srv, e, "", nil)
	if err == nil || resp == nil || resp.StatusCode != 429 {
		t.Fatalf("console %d of one user: resp %+v err %v", maxConsolesPerUser+1, resp, err)
	}
	// Closing one frees its slot.
	conns[0].Close(websocket.StatusNormalClosure, "")
	execWaitFor(t, "slot released", func() bool { return len(e.fake.ExecSessions()) > 0 && e.fake.ExecSessions()[0].Closed() })
	var ok atomic.Bool
	execWaitFor(t, "new console accepted", func() bool {
		c, _, err := dialExec(ctx, srv, e, "", nil)
		if err == nil {
			c.CloseNow()
			ok.Store(true)
		}
		return ok.Load()
	})
}

func TestExecClientGoneClosesSession(t *testing.T) {
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("x"))
	execReadOutput(t, ctx, conn, "x")
	conn.CloseNow() // abrupt: no close frame
	execWaitFor(t, "session closed", func() bool { return e.fake.ExecSessions()[0].Closed() })
}

func TestExecStartErrorFrame(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.AddContainer(dockertest.Container{ID: "abc", Name: "web", State: "exited"})
	})
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	m := execReadControl(t, ctx, conn)
	if m["type"] != "error" || !strings.Contains(m["message"].(string), "is not running") {
		t.Fatalf("control %v", m)
	}
	execWantClosed(t, ctx, conn, websocket.StatusNormalClosure)
}

func TestExecEngineErrorFrame(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.Errs = map[string]error{"Exec": errors.New(`OCI runtime exec failed: exec: "/bin/bash": executable file not found in $PATH`)}
	})
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "?cmd=/bin/bash")
	m := execReadControl(t, ctx, conn)
	if m["type"] != "error" || !strings.Contains(m["message"].(string), "executable file not found") {
		t.Fatalf("control %v", m)
	}
}
