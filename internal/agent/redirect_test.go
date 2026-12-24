package agent

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

// Security review: a redirect from the configured https origin to a
// plain-http host elsewhere must not receive anything (no join token, no
// signature, no session). The agent does not follow redirects at all.
func TestAgentDoesNotFollowRedirects(t *testing.T) {
	var rogueHits atomic.Int64
	rogue := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rogueHits.Add(1)
		http.Error(w, "rogue", http.StatusTeapot)
	}))
	defer rogue.Close()
	legit := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, rogue.URL+r.URL.Path, http.StatusFound)
	}))
	defer legit.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: legit.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(envOf(map[string]string{"BOXSHIP_SERVER_URL": legit.URL, "BOXSHIP_SERVER_CA": ca, "BOXSHIP_JOIN_TOKEN": testToken}))
	if err != nil {
		t.Fatal(err)
	}
	hc, err := cfg.NewHTTPClient()
	if err != nil {
		t.Fatal(err)
	}

	// The tunnel dial with this client fails on the 302.
	k, _ := loadOrCreateKeyFile(filepath.Join(t.TempDir(), KeyFile))
	if _, _, err := tunnel.DialAgent(context.Background(), tunnel.AgentConfig{URL: cfg.ServerURL.String(), Key: k, JoinToken: testToken, HTTPClient: hc}); err == nil {
		t.Fatal("dial followed the redirect")
	}

	// The agent loop says why and retries; the rogue never sees a request.
	sock, _ := enginetest.Start(t)
	ts := &testServer{url: cfg.ServerURL}
	ta := newTestAgent(t, ts, testToken, sock, func(a *Agent) {
		a.Config = cfg
		a.DataDir = t.TempDir()
		a.DockerHost = "unix://" + sock
		a.HTTPClient = hc
	})
	ta.nextDelay(t)
	if n := rogueHits.Load(); n != 0 {
		t.Fatalf("rogue got %d requests", n)
	}
	if logs := ta.logs.String(); !strings.Contains(logs, "the agent does not follow redirects") || !strings.Contains(logs, "set BOXSHIP_SERVER_URL to the final address") {
		t.Fatalf("logs: %s", logs)
	}
}
