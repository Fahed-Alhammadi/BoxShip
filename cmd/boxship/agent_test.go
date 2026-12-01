package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/agent"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

const b1Token = "bsj_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"

func b1Env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestRunAgentConfigErrors(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want string
	}{
		{nil, "BOXSHIP_SERVER_URL is not set"},
		{map[string]string{"BOXSHIP_SERVER_URL": "http://boxship.lan"}, "BOXSHIP_ALLOW_INSECURE_AGENT"},
		{map[string]string{"BOXSHIP_SERVER_URL": "https://boxship.lan", "BOXSHIP_JOIN_TOKEN": "nope"}, "not a valid join token"},
		{map[string]string{"BOXSHIP_SERVER_URL": "https://boxship.lan", "BOXSHIP_DATA_DIR": t.TempDir()}, "not enrolled yet"},
	}
	for _, tc := range cases {
		err := runAgent(context.Background(), b1Env(tc.env))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("env %v: err %v, want %q", tc.env, err, tc.want)
		}
	}
	err := runAgent(context.Background(), b1Env(map[string]string{"BOXSHIP_SERVER_URL": "https://boxship.lan", "BOXSHIP_DATA_DIR": t.TempDir()}))
	if !errors.Is(err, agent.ErrNotEnrolled) {
		t.Fatalf("err %v", err)
	}
}

// End to end in one process: runAgent with only env, a server endpoint
// built from tunnel.AcceptAgent, and the HTTP engine fake.
func TestRunAgentEndToEnd(t *testing.T) {
	sock, _ := enginetest.Start(t)
	sessions := make(chan *tunnel.ServerSession, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := tunnel.AcceptAgent(w, r, func(_ context.Context, h tunnel.Hello, _ string) (tunnel.Welcome, error) {
			if h.JoinToken != b1Token {
				return tunnel.Welcome{}, &tunnel.RefusedError{Code: tunnel.CloseAuthFailed, Message: "bad token"}
			}
			return tunnel.Welcome{HostID: "abcdefghijkl", HostName: "nas", LogLevel: "info"}, nil
		}, tunnel.ServerOptions{Version: "dev", Gate: tunnel.NewHandshakeGate(4)})
		if err == nil {
			sessions <- s
		}
	}))
	defer srv.Close()

	data := t.TempDir()
	statusPath := filepath.Join(t.TempDir(), "status.json")
	old := agentStatusPath
	agentStatusPath = statusPath
	t.Cleanup(func() { agentStatusPath = old })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runAgent(ctx, b1Env(map[string]string{
			"BOXSHIP_SERVER_URL": srv.URL, "BOXSHIP_ALLOW_INSECURE_AGENT": "true", "BOXSHIP_JOIN_TOKEN": b1Token,
			"BOXSHIP_DATA_DIR": data, "BOXSHIP_DOCKER_HOST": "unix://" + sock,
		}))
	}()
	var sess *tunnel.ServerSession
	select {
	case sess = <-sessions:
	case err := <-done:
		t.Fatalf("agent ended: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("agent did not connect")
	}
	defer sess.Close(tunnel.CloseGoingAway, "")
	api, err := docker.NewDialerClient(sess.DockerDialer())
	if err != nil {
		t.Fatal(err)
	}
	lctx, lcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer lcancel()
	if list, err := api.ListContainers(lctx, false); err != nil || len(list) != 1 {
		t.Fatalf("list %v %v", list, err)
	}
	if code := runHealthcheck("http://127.0.0.1:1/api/health"); code != 0 {
		t.Fatalf("healthcheck %d in agent mode", code)
	}
	for _, f := range []string{agent.KeyFile, agent.StateFile} {
		if fi, err := os.Stat(filepath.Join(data, f)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", f, fi, err)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runAgent: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("agent did not stop")
	}
	if _, err := os.Stat(statusPath); !os.IsNotExist(err) {
		t.Fatal("status file left behind")
	}
}
