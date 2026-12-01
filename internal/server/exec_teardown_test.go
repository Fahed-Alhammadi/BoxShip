package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/settings"
)

// b1HangupEnv is a console test env whose logs are captured.
func b1HangupEnv(t *testing.T, mutate func(*dockertest.FakeAPI)) (*env, *httptest.Server, *syncBuffer) {
	t.Helper()
	fake := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0", OS: "linux", Arch: "amd64"}}
	if mutate != nil {
		mutate(fake)
	}
	logs := &syncBuffer{}
	e := newEnvDeps(t, fake, func(d *Deps) {
		d.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	return e, srv, logs
}

// b1WantHangupKeys checks that the session received Ctrl-C, then Ctrl-D,
// after the user's own input, and was closed afterwards.
func b1WantHangupKeys(t *testing.T, es *dockertest.FakeExec, typed string) {
	t.Helper()
	execWaitFor(t, "session closed", es.Closed)
	want := typed + string([]byte{docker.KeyCtrlC, docker.KeyCtrlD})
	if got := string(es.Stdin()); got != want {
		t.Fatalf("stdin %q, want %q", got, want)
	}
}

func TestExecHangupOnClientLeave(t *testing.T) {
	e, srv, logs := b1HangupEnv(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("sleep 100"))
	execReadOutput(t, ctx, conn, "sleep 100")
	conn.CloseNow()
	es := e.fake.ExecSessions()[0]
	b1WantHangupKeys(t, es, "sleep 100")
	if !es.Exited() {
		t.Fatal("the shell did not end on Ctrl-D")
	}
	if strings.Contains(logs.String(), "still running") {
		t.Fatalf("survivor logged: %s", logs.String())
	}
}

func TestExecNoHangupAfterExit(t *testing.T) {
	e, srv, _ := b1HangupEnv(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("exit\n"))
	if m := execReadControl(t, ctx, conn); m["type"] != "exit" {
		t.Fatalf("control %v", m)
	}
	execWantClosed(t, ctx, conn, websocket.StatusNormalClosure)
	es := e.fake.ExecSessions()[0]
	execWaitFor(t, "session closed", es.Closed)
	if n := es.Hangups(); n != 0 {
		t.Fatalf("hangups %d, want 0", n)
	}
	if got := string(es.Stdin()); got != "exit\n" {
		t.Fatalf("stdin %q", got)
	}
}

func TestExecHangupOnIdleTimeout(t *testing.T) {
	setExecTiming(t, 0, 100*time.Millisecond)
	e, srv, _ := b1HangupEnv(t, nil)
	v := settings.Defaults()
	v.ConsoleIdleMinutes = 1
	if rec := do(e.h, "PUT", "/api/settings/server", settingsBody(t, v), map[string]string{csrfHeader: e.csrf}, e.cookie); rec.Code != 200 {
		t.Fatalf("put settings %d %s", rec.Code, rec.Body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	if m := execReadControl(t, ctx, conn); m["type"] != "error" {
		t.Fatalf("control %v", m)
	}
	execWantClosed(t, ctx, conn, websocket.StatusNormalClosure)
	b1WantHangupKeys(t, e.fake.ExecSessions()[0], "")
}

func TestExecHangupOnLogout(t *testing.T) {
	setSessionRecheck(t, 50*time.Millisecond)
	e, srv, _ := b1HangupEnv(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("x"))
	execReadOutput(t, ctx, conn, "x")
	wsLogout(t, e)
	execWantClosed(t, ctx, conn, websocket.StatusPolicyViolation)
	b1WantHangupKeys(t, e.fake.ExecSessions()[0], "x")
}

func TestExecHangupReportsSurvivor(t *testing.T) {
	e, srv, logs := b1HangupEnv(t, func(f *dockertest.FakeAPI) { f.ExecIgnoreHangup = true })
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("vi"))
	execReadOutput(t, ctx, conn, "vi")
	conn.CloseNow()
	es := e.fake.ExecSessions()[0]
	deadline := time.Now().Add(docker.HangupWait + 3*time.Second)
	for !es.Closed() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	b1WantHangupKeys(t, es, "vi")
	out := logs.String()
	if !strings.Contains(out, `"msg":"console process still running after close"`) ||
		!strings.Contains(out, `"container":"abc"`) || !strings.Contains(out, `"exec":"fakeexec1"`) ||
		!strings.Contains(out, `"level":"WARN"`) {
		t.Fatalf("logs: %s", out)
	}
}

// Security review (INFO): queued input must never be written between the
// hang-up's Ctrl-C and Ctrl-D, nor after them.
func TestExecHangupKeysNotInterleaved(t *testing.T) {
	e, srv, _ := b1HangupEnv(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for i := range 10 {
		conn := openConsole(t, ctx, srv, e, "")
		execWaitFor(t, "exec started", func() bool { return len(e.fake.ExecSessions()) == i+1 })
		for range 40 {
			_ = conn.Write(ctx, websocket.MessageBinary, []byte("ab"))
		}
		conn.CloseNow()
		es := e.fake.ExecSessions()[i]
		execWaitFor(t, "session closed", es.Closed)
		in := string(es.Stdin())
		keys := string([]byte{docker.KeyCtrlC, docker.KeyCtrlD})
		if !strings.HasSuffix(in, keys) || strings.Count(in, "\x03") != 1 {
			t.Fatalf("console %d: stdin %q", i, in)
		}
	}
}

// The hang-up must not hold the handler when the process does not read its
// stdin: the slot comes back quickly.
func TestExecHangupBlockedStdinDoesNotHang(t *testing.T) {
	e, srv, _ := b1HangupEnv(t, func(f *dockertest.FakeAPI) { f.ExecBlockStdin = true })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	execWaitFor(t, "exec started", func() bool { return len(e.fake.ExecSessions()) == 1 })
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("x"))
	es := e.fake.ExecSessions()[0]
	execWaitFor(t, "stdin blocked", func() bool { return es.BlockedWriters() == 1 })
	conn.CloseNow()
	execWaitFor(t, "session closed", es.Closed)
	if len(es.Stdin()) != 0 {
		t.Fatalf("stdin %q", es.Stdin())
	}
}

// setSessionRecheck shortens how often sockets re-validate the session.
func setSessionRecheck(t *testing.T, d time.Duration) {
	t.Helper()
	old := wsSessionRecheck.Load()
	wsSessionRecheck.Store(int64(d))
	t.Cleanup(func() { wsSessionRecheck.Store(old) })
}

func wsLogout(t *testing.T, e *env) {
	t.Helper()
	rec := do(e.h, "POST", "/api/auth/logout", "", map[string]string{csrfHeader: e.csrf, "X-Requested-With": "boxship"}, e.cookie)
	if rec.Code != 204 {
		t.Fatalf("logout %d %s", rec.Code, rec.Body)
	}
}

// Regression: a process that never reads stdin used to block the socket
// reader inside the engine write, so a client that went away was never
// noticed and the console slot leaked. Fill every slot the user may hold that way, drop the
// clients, and every slot must come back.
func TestExecBlockedStdinClientGoneFreesSlot(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.ExecBlockStdin = true })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for i := range maxConsolesPerUser {
		conn := openConsole(t, ctx, srv, e, "")
		execWaitFor(t, "exec started", func() bool { return len(e.fake.ExecSessions()) == i+1 })
		for range 3 { // one blocks in the engine, the rest wait in the queue
			if err := conn.Write(ctx, websocket.MessageBinary, []byte("paste")); err != nil {
				t.Fatal(err)
			}
		}
		es := e.fake.ExecSessions()[i]
		execWaitFor(t, "stdin write blocked", func() bool { return es.BlockedWriters() == 1 })
		conn.CloseNow()
	}
	for i, es := range e.fake.ExecSessions() {
		execWaitFor(t, fmt.Sprintf("session %d closed", i), es.Closed)
	}
	for i := range maxConsolesPerUser {
		execWaitFor(t, fmt.Sprintf("slot %d free", i), func() bool {
			c, _, err := dialExec(ctx, srv, e, "", nil)
			if err != nil {
				return false
			}
			t.Cleanup(func() { c.CloseNow() })
			return true
		})
	}
}

func TestExecInputQueueFullCloses(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.ExecBlockStdin = true })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	execWaitFor(t, "exec started", func() bool { return len(e.fake.ExecSessions()) == 1 })
	for range execStdinQueue + 10 {
		if err := conn.Write(ctx, websocket.MessageBinary, []byte("x")); err != nil {
			break // the server may already have closed
		}
	}
	m := execReadControl(t, ctx, conn)
	if m["type"] != "error" || !strings.Contains(m["message"].(string), "not reading its input") {
		t.Fatalf("control %v", m)
	}
	execWantClosed(t, ctx, conn, websocket.StatusPolicyViolation)
	execWaitFor(t, "session closed", e.fake.ExecSessions()[0].Closed)
}

func TestExecClosedAfterLogout(t *testing.T) {
	setSessionRecheck(t, 50*time.Millisecond)
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := openConsole(t, ctx, srv, e, "")
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("x"))
	execReadOutput(t, ctx, conn, "x")
	time.Sleep(150 * time.Millisecond) // rechecks while signed in keep it open
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("y"))
	execReadOutput(t, ctx, conn, "y")
	wsLogout(t, e)
	m := execReadControl(t, ctx, conn)
	if m["type"] != "error" || !strings.Contains(m["message"].(string), "session ended") {
		t.Fatalf("control %v", m)
	}
	execWantClosed(t, ctx, conn, websocket.StatusPolicyViolation)
	execWaitFor(t, "session closed", e.fake.ExecSessions()[0].Closed)
}

func TestStatsClosedAfterLogout(t *testing.T) {
	setSessionRecheck(t, 50*time.Millisecond)
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.StatsFollow = true })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := dialStats(ctx, srv, e, "abc", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	execWaitFor(t, "stream opened", func() bool { return len(e.fake.StatsStreams()) == 1 })
	wsLogout(t, e)
	execWantClosed(t, ctx, conn, websocket.StatusPolicyViolation)
	execWaitFor(t, "stream closed", e.fake.StatsStreams()[0].Closed)
}

func TestLogsFollowClosedAfterLogout(t *testing.T) {
	setSessionRecheck(t, 50*time.Millisecond)
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.LogChunks = []string{"first\n", "never\n"}
		f.LogChunkDelay = 10 * time.Second
	})
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/containers/abc/logs?follow=1", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{e.cookie.String()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	execWaitFor(t, "stream opened", func() bool { return len(e.fake.LogStreams()) == 1 })
	wsLogout(t, e)
	execWantClosed(t, ctx, conn, websocket.StatusPolicyViolation)
	execWaitFor(t, "docker log stream closed", e.fake.LogStreams()[0].Closed)
}
