package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// No test in this package may see a real agent status file in /tmp.
func init() {
	agentStatusPath = filepath.Join(os.TempDir(), fmt.Sprintf("dp-test-no-agent-status-%d.json", os.Getpid()))
}

// b1AgentStatus points the health check at a status file for one test.
func b1AgentStatus(t *testing.T, pid int, updated time.Time) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agent.json")
	b, _ := json.Marshal(map[string]any{"pid": pid, "updatedAt": updated, "connected": false})
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	old := agentStatusPath
	agentStatusPath = p
	t.Cleanup(func() { agentStatusPath = old })
}

func TestHealthcheckAgentFresh(t *testing.T) {
	// Written now: a file older than this (test) process would be refused
	// as left by an earlier process (Linux /proc start-time check).
	b1AgentStatus(t, os.Getpid(), time.Now())
	// No server listens there: the agent status alone decides.
	if code := runHealthcheck("http://127.0.0.1:1/api/health"); code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
}

func TestHealthcheckAgentStale(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	b1AgentStatus(t, os.Getpid(), time.Now().Add(-2*time.Minute))
	if code := runHealthcheck(srv.URL); code != 1 {
		t.Fatalf("stale: code = %d, want 1", code)
	}
	b1AgentStatus(t, 1<<22, time.Now())
	if code := runHealthcheck(srv.URL); code != 1 {
		t.Fatalf("dead pid: code = %d, want 1", code)
	}
}

func TestHealthcheckOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	if code := runHealthcheck(srv.URL); code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
}

func TestHealthcheckOKOverTLSWithUntrustedCert(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	if code := runHealthcheck(srv.URL); code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
}

func TestHealthcheckFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	if code := runHealthcheck(srv.URL); code != 1 {
		t.Fatalf("500: code = %d, want 1", code)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	ln.Close()
	if code := runHealthcheck(url); code != 1 {
		t.Fatalf("closed port: code = %d, want 1", code)
	}
}

func TestHealthcheckURL(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"default", nil, "http://127.0.0.1:8080/api/health"},
		{"port only", map[string]string{"BOXSHIP_LISTEN": ":9000"}, "http://127.0.0.1:9000/api/health"},
		{"host and port", map[string]string{"BOXSHIP_LISTEN": "0.0.0.0:9001"}, "http://127.0.0.1:9001/api/health"},
		{"ipv6 any", map[string]string{"BOXSHIP_LISTEN": "[::]:9002"}, "http://127.0.0.1:9002/api/health"},
		{"tls", map[string]string{"BOXSHIP_LISTEN": ":8443", "BOXSHIP_TLS_CERT": "/c.pem", "BOXSHIP_TLS_KEY": "/k.pem"}, "https://127.0.0.1:8443/api/health"},
		{"unparsable falls back", map[string]string{"BOXSHIP_LISTEN": "garbage"}, "http://127.0.0.1:8080/api/health"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := healthcheckURL(func(k string) string { return tc.env[k] })
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
