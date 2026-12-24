package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// testServer is a BoxShip server reduced to the agent endpoint: a
// real tunnel.AcceptAgent with a scripted authenticator.
type testServer struct {
	url      *url.URL
	hellos   chan tunnel.Hello
	sessions chan *tunnel.ServerSession
	mu       sync.Mutex
	auth     func(n int, h tunnel.Hello) (tunnel.Welcome, error)
	n        int
}

func startServer(t *testing.T, auth func(n int, h tunnel.Hello) (tunnel.Welcome, error)) *testServer {
	t.Helper()
	ts := &testServer{hellos: make(chan tunnel.Hello, 16), sessions: make(chan *tunnel.ServerSession, 16), auth: auth}
	if ts.auth == nil {
		ts.auth = func(int, tunnel.Hello) (tunnel.Welcome, error) {
			return tunnel.Welcome{HostID: "abcdefghijkl", HostName: "nas", LogLevel: "info"}, nil
		}
	}
	gate := tunnel.NewHandshakeGate(32)
	var all []*tunnel.ServerSession
	var allMu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := tunnel.AcceptAgent(w, r, func(_ context.Context, h tunnel.Hello, _ string) (tunnel.Welcome, error) {
			ts.mu.Lock()
			ts.n++
			n := ts.n
			ts.mu.Unlock()
			ts.hellos <- h
			return ts.auth(n, h)
		}, tunnel.ServerOptions{Version: "dev", Gate: gate})
		if err != nil {
			return
		}
		allMu.Lock()
		all = append(all, s)
		allMu.Unlock()
		ts.sessions <- s
	}))
	t.Cleanup(func() {
		allMu.Lock()
		for _, s := range all {
			_ = s.Close(tunnel.CloseGoingAway, "test done")
		}
		allMu.Unlock()
		srv.Close()
	})
	ts.url, _ = url.Parse(srv.URL)
	return ts
}

func (ts *testServer) nextSession(t *testing.T) *tunnel.ServerSession {
	t.Helper()
	select {
	case s := <-ts.sessions:
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("agent did not connect")
		return nil
	}
}

func (ts *testServer) nextHello(t *testing.T) tunnel.Hello {
	t.Helper()
	select {
	case h := <-ts.hellos:
		return h
	case <-time.After(10 * time.Second):
		t.Fatal("no hello")
		return tunnel.Hello{}
	}
}

// testAgent is a running Agent plus what the test observes of it.
type testAgent struct {
	*Agent
	logs   *syncBuf
	delays chan time.Duration
	cancel context.CancelFunc
	done   chan error
}

// newTestAgent builds an agent for ts and the engine at sock. holdSlow
// makes slow retries (≥ 5 min) block until the test ends instead of
// returning at once, so a slow retry is observed exactly once.
func newTestAgent(t *testing.T, ts *testServer, token, sock string, mutate func(*Agent)) *testAgent {
	t.Helper()
	logs := &syncBuf{}
	api, err := docker.NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	ta := &testAgent{logs: logs, delays: make(chan time.Duration, 64), done: make(chan error, 1)}
	a := &Agent{
		Config: Config{ServerURL: ts.url, JoinToken: token, AllowInsecure: true,
			DataDir: t.TempDir(), DockerHost: "unix://" + sock},
		Docker: api,
		Logger: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Level:  new(slog.LevelVar),
		Root:   fstest.MapFS{},
	}
	a.sleep = func(ctx context.Context, d time.Duration) error {
		ta.delays <- d
		if d >= slowRetry {
			<-ctx.Done()
			return ctx.Err()
		}
		return ctx.Err()
	}
	if mutate != nil {
		mutate(a)
	}
	ta.Agent = a
	ctx, cancel := context.WithCancel(context.Background())
	ta.cancel = cancel
	go func() { ta.done <- a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-ta.done:
		case <-time.After(10 * time.Second):
			t.Error("agent did not stop")
		}
	})
	return ta
}

// waitConnected waits until the agent side has finished its handshake
// (enrolment committed, sessionStart set).
func (ta *testAgent) waitConnected(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ta.connected.Load() {
		if time.Now().After(deadline) {
			t.Fatalf("agent not connected; logs: %s", ta.logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (ta *testAgent) nextDelay(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-ta.delays:
		return d
	case <-time.After(10 * time.Second):
		t.Fatalf("no retry; logs: %s", ta.logs.String())
		return 0
	}
}

func TestAgentConnectsAndPipesDocker(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, nil)
	h := ts.nextHello(t)
	if h.JoinToken != testToken {
		t.Fatalf("first connect without the token: %+v", h)
	}
	sess := ts.nextSession(t)
	api, err := docker.NewDialerClient(sess.DockerDialer())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "web" {
		t.Fatalf("containers %+v", list)
	}
}

// After enrolling, the agent saves its state and reconnects with its key
// only (no token), with the same public key.
func TestAgentEnrolsThenReconnectsWithKey(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	ta := newTestAgent(t, ts, testToken, sock, nil)
	h1 := ts.nextHello(t)
	s1 := ts.nextSession(t)
	ta.waitConnected(t)
	st, err := LoadState(ta.DataDir)
	if err != nil || st == nil || st.HostID != "abcdefghijkl" || !bytes.Equal(st.PublicKey, h1.PublicKey) {
		t.Fatalf("state %+v %v", st, err)
	}
	for _, f := range []string{KeyFile, StateFile} {
		fi, err := os.Stat(filepath.Join(ta.DataDir, f))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", f, fi, err)
		}
	}
	_ = s1.Close(tunnel.CloseGoingAway, "restart")
	if d := ta.nextDelay(t); d > time.Second {
		t.Fatalf("first backoff %v", d)
	}
	h2 := ts.nextHello(t)
	ts.nextSession(t)
	if h2.JoinToken != "" || !bytes.Equal(h2.PublicKey, h1.PublicKey) {
		t.Fatalf("reconnect hello %+v", h2)
	}
}

func TestAgentReportsSelfID(t *testing.T) {
	sock, _ := enginetest.Start(t)
	self := strings.Repeat("a1", 32)
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, func(a *Agent) {
		a.Root = fstest.MapFS{"proc/self/mountinfo": {Data: []byte(
			"1 2 0:1 /var/lib/docker/containers/" + self + "/hostname /etc/hostname rw - ext4 /dev/sda rw\n")}}
	})
	h := ts.nextHello(t)
	if h.SelfContainerID != self {
		t.Fatalf("self %q", h.SelfContainerID)
	}
	if h.Hostname != "fake-engine" {
		t.Fatalf("hostname %q (want the engine's name)", h.Hostname)
	}
}

func TestAgentEngineDownStillConnected(t *testing.T) {
	missing := filepath.Join(enginetest.ShortTempDir(t), "none.sock")
	ts := startServer(t, nil)
	ta := newTestAgent(t, ts, testToken, missing, nil)
	sess := ts.nextSession(t)
	api, _ := docker.NewDialerClient(sess.DockerDialer())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := api.ListContainers(ctx, false); err == nil {
		t.Fatal("list worked without an engine")
	}
	// The session is still up: the agent API answers.
	resp, err := sess.AgentHTTP().Get("http://agent/agent/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	select {
	case <-sess.Done():
		t.Fatal("session ended")
	case d := <-ta.delays:
		t.Fatalf("agent reconnecting (%v)", d)
	default:
	}
}

func TestAgentInfoEndpoint(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, nil)
	sess := ts.nextSession(t)
	resp, err := sess.AgentHTTP().Get("http://agent/agent/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var info Info
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&info) != nil {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if info.Version != version.Version || info.Protocol != tunnel.Protocol || info.Hostname != "fake-engine" ||
		info.StartedAt.IsZero() || time.Since(info.StartedAt) > time.Minute || !slices.Equal(info.Features, []string{"stacks", "host"}) {
		t.Fatalf("info %+v", info)
	}
	resp2, err := sess.AgentHTTP().Post("http://agent/agent/v1/info", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST %d", resp2.StatusCode)
	}
}

func TestAgentLogLevelFromWelcome(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, func(int, tunnel.Hello) (tunnel.Welcome, error) {
		return tunnel.Welcome{HostID: "abcdefghijkl", HostName: "nas", LogLevel: "warn"}, nil
	})
	ta := newTestAgent(t, ts, testToken, sock, nil)
	ts.nextSession(t)
	deadline := time.Now().Add(5 * time.Second)
	for ta.Level.Level() != slog.LevelWarn {
		if time.Now().After(deadline) {
			t.Fatalf("level %v", ta.Level.Level())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Close codes and refusals choose the retry interval.
func TestAgentSlowRetries(t *testing.T) {
	cases := []struct {
		name    string
		refuse  tunnel.CloseCode // refused at handshake
		close   tunnel.CloseCode // or accepted, then closed
		want    time.Duration
		logPart string
	}{
		{"removed", 0, tunnel.CloseRemoved, 5 * time.Minute, "this host was removed from BoxShip"},
		{"repaired", 0, tunnel.CloseRepaired, 5 * time.Minute, "a new join token was issued"},
		{"auth failed", tunnel.CloseAuthFailed, 0, 5 * time.Minute, "join token rejected"},
		{"version", tunnel.CloseIncompatible, 0, 10 * time.Minute, "update the agent and the server"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sock, _ := enginetest.Start(t)
			ts := startServer(t, func(int, tunnel.Hello) (tunnel.Welcome, error) {
				if tc.refuse != 0 {
					return tunnel.Welcome{}, &tunnel.RefusedError{Code: tc.refuse, Message: "no"}
				}
				return tunnel.Welcome{HostID: "abcdefghijkl", HostName: "nas"}, nil
			})
			ta := newTestAgent(t, ts, testToken, sock, nil)
			if tc.close != 0 {
				_ = ts.nextSession(t).Close(tc.close, "bye")
			}
			if d := ta.nextDelay(t); d != tc.want {
				t.Fatalf("delay %v, want %v", d, tc.want)
			}
			if !strings.Contains(ta.logs.String(), tc.logPart) {
				t.Fatalf("logs: %s", ta.logs.String())
			}
		})
	}
}

// A refused join token leaves no enrolment behind and keeps retrying with
// the same pending key.
func TestAgentRefusedTokenNotCommitted(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, func(int, tunnel.Hello) (tunnel.Welcome, error) {
		return tunnel.Welcome{}, &tunnel.RefusedError{Code: tunnel.CloseAuthFailed, Message: "join token not accepted"}
	})
	ta := newTestAgent(t, ts, testToken, sock, nil)
	ta.nextDelay(t)
	if st, _ := LoadState(ta.DataDir); st != nil {
		t.Fatalf("state saved: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(ta.DataDir, KeyFile)); !os.IsNotExist(err) {
		t.Fatal("key promoted without enrolment")
	}
}

func TestAgentBackoffResetAfterLongSession(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	var clockMu sync.Mutex
	clock := time.Unix(1_800_000_000, 0)
	now := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	advance := func(d time.Duration) { clockMu.Lock(); clock = clock.Add(d); clockMu.Unlock() }
	ta := newTestAgent(t, ts, testToken, sock, func(a *Agent) {
		a.Now = now
		a.backoff.rand = func() float64 { return 0.5 }
	})
	_ = ts.nextSession(t).Close(tunnel.CloseGoingAway, "")
	if d := ta.nextDelay(t); d != 500*time.Millisecond {
		t.Fatalf("1st %v", d)
	}
	_ = ts.nextSession(t).Close(tunnel.CloseReplaced, "")
	if d := ta.nextDelay(t); d != time.Second {
		t.Fatalf("2nd %v", d)
	}
	s := ts.nextSession(t)
	ta.waitConnected(t)
	advance(61 * time.Second)
	_ = s.Close(tunnel.CloseGoingAway, "")
	if d := ta.nextDelay(t); d != 500*time.Millisecond {
		t.Fatalf("after a long session %v, want the backoff reset", d)
	}
}

func TestAgentNotEnrolledFails(t *testing.T) {
	ts := startServer(t, nil)
	a := &Agent{Config: Config{ServerURL: ts.url, DataDir: t.TempDir(), DockerHost: "unix:///nonexistent.sock"},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := a.Run(context.Background()); !errors.Is(err, ErrNotEnrolled) {
		t.Fatalf("err %v", err)
	}
}

func TestAgentStatusFile(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, nil)
	path := filepath.Join(t.TempDir(), "status.json")
	ta := newTestAgent(t, ts, testToken, sock, func(a *Agent) { a.StatusPath = path })
	ts.nextSession(t)
	// The status loop runs in its own goroutine: wait for its first write.
	healthy, found := CheckStatus(path, time.Now())
	for deadline := time.Now().Add(5 * time.Second); (!found || !healthy) && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
		healthy, found = CheckStatus(path, time.Now())
	}
	if !found || !healthy {
		t.Fatalf("healthy %v found %v", healthy, found)
	}
	ta.cancel()
	<-ta.done
	ta.done <- nil // for the cleanup
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("status file left behind")
	}
}

func TestNoSecretsInLogs(t *testing.T) {
	sock, _ := enginetest.Start(t)
	ts := startServer(t, func(n int, _ tunnel.Hello) (tunnel.Welcome, error) {
		if n == 1 {
			return tunnel.Welcome{}, &tunnel.RefusedError{Code: tunnel.CloseIncompatible, Message: "old"}
		}
		return tunnel.Welcome{HostID: "abcdefghijkl", HostName: "nas", LogLevel: "debug"}, nil
	})
	ta := newTestAgent(t, ts, testToken, sock, func(a *Agent) {
		a.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	})
	sess := ts.nextSession(t)
	api, _ := docker.NewDialerClient(sess.DockerDialer())
	_, _ = api.ListContainers(context.Background(), true)
	_ = sess.Close(tunnel.CloseAuthFailed, "bye")
	ts.nextSession(t)
	ta.cancel()
	<-ta.done
	ta.done <- nil
	logs := ta.logs.String()
	key, err := loadOrCreateKeyFile(filepath.Join(ta.DataDir, KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	pemBytes, _ := os.ReadFile(filepath.Join(ta.DataDir, KeyFile))
	for _, secret := range []string{
		testToken, "PRIVATE KEY", string(pemBytes),
		base64.StdEncoding.EncodeToString(key.Seed()),
		base64.StdEncoding.EncodeToString(key),
		base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)),
	} {
		if strings.Contains(logs, secret) {
			t.Fatalf("log contains a secret (%.12q…): %s", secret, logs)
		}
	}
	if !strings.Contains(logs, "connected to BoxShip") {
		t.Fatalf("logs: %s", logs)
	}
}

// The docker pipe passes half-closes: a hijacked exec through the agent
// still works (the request side ends while the answer flows).
func TestAgentExecThroughTunnel(t *testing.T) {
	sock, e := enginetest.Start(t)
	ts := startServer(t, nil)
	newTestAgent(t, ts, testToken, sock, nil)
	sess := ts.nextSession(t)
	api, _ := docker.NewDialerClient(sess.DockerDialer())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	es, err := api.Exec(ctx, "web", docker.ExecOptions{Cmd: []string{"/bin/sh"}})
	if err != nil {
		t.Fatal(err)
	}
	defer es.Close()
	_, _ = es.Write([]byte("echo hi\nexit\n"))
	out, _ := io.ReadAll(es)
	if !strings.Contains(string(out), "echo hi") || e.ExecStarted.Load() != 1 {
		t.Fatalf("out %q", out)
	}
}
