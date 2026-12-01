package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// b3AgentStatus writes an agent status file with Connected set.
func b3AgentStatus(t *testing.T, updated time.Time, connected bool) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agent.json")
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "updatedAt": updated, "connected": connected})
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	old := agentStatusPath
	agentStatusPath = p
	t.Cleanup(func() { agentStatusPath = old })
}

func TestHealthcheckConnected(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer ok.Close()
	cases := []struct {
		name      string
		age       time.Duration // age of the status file
		connected bool
		args      []string
		want      int
	}{
		// "Fresh" files are written now: one older than this test process
		// would be refused as left by an earlier process (/proc on Linux).
		{"fresh connected, --connected", 0, true, []string{"--connected"}, 0},
		{"fresh disconnected, --connected", 0, false, []string{"--connected"}, 1},
		{"stale connected, --connected", 2 * time.Minute, true, []string{"--connected"}, 1},
		{"fresh disconnected, plain", 0, false, nil, 0},
		{"unknown flag", 0, true, []string{"--evil"}, 2},
		{"repeated flag", 0, true, []string{"--connected", "--connected"}, 2},
		{"extra argument", 0, true, []string{"--connected", "x"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b3AgentStatus(t, time.Now().Add(-tc.age), tc.connected)
			if code := runHealthcheckArgs(tc.args, "http://127.0.0.1:1/api/health"); code != tc.want {
				t.Fatalf("code = %d, want %d", code, tc.want)
			}
		})
	}
	// Server mode (no status file): --connected is accepted and ignored.
	if code := runHealthcheckArgs([]string{"--connected"}, ok.URL); code != 0 {
		t.Fatalf("server mode --connected: code = %d, want 0", code)
	}
}

func TestHealthcheckArgsFromOS(t *testing.T) {
	cases := []struct {
		osArgs []string
		want   []string
	}{
		{[]string{"boxship", "healthcheck"}, []string{}},
		{[]string{"boxship", "healthcheck", "--connected"}, []string{"--connected"}},
		{[]string{"x.test", "-test.run=X"}, nil},
		{[]string{"boxship"}, nil},
	}
	for _, c := range cases {
		got := healthcheckArgsOf(c.osArgs)
		if len(got) != len(c.want) || (len(got) > 0 && got[0] != c.want[0]) {
			t.Errorf("%v: %v, want %v", c.osArgs, got, c.want)
		}
	}
}
