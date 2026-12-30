package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestCheckStatus(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.json")
	now := time.Now()
	// Started long before the status file, however young this test run is.
	b3FakeProc(t, os.Getpid(), now.Add(-time.Hour), time.Hour)
	if _, found := CheckStatus(p, now); found {
		t.Fatal("missing file found")
	}
	cases := []struct {
		name string
		s    Status
		want bool
	}{
		{"fresh", Status{PID: os.Getpid(), UpdatedAt: now.Add(-10 * time.Second)}, true},
		{"stale", Status{PID: os.Getpid(), UpdatedAt: now.Add(-61 * time.Second)}, false},
		{"future", Status{PID: os.Getpid(), UpdatedAt: now.Add(time.Hour)}, false},
		{"no pid", Status{UpdatedAt: now}, false},
		{"dead pid", Status{PID: 1 << 22, UpdatedAt: now}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := writeStatus(p, tc.s); err != nil {
				t.Fatal(err)
			}
			healthy, found := CheckStatus(p, now)
			if !found || healthy != tc.want {
				t.Fatalf("healthy %v found %v", healthy, found)
			}
		})
	}
	_ = os.WriteFile(p, []byte("{"), 0o644)
	if healthy, found := CheckStatus(p, now); healthy || !found {
		t.Fatal("broken file healthy")
	}
}

// The shipped compose files run the container with a read-only root file
// system; the agent's health check needs StatusFile's folder writable, so
// it must be a tmpfs there. Regression for the agent compose file.
func TestComposeKeepsStatusFileWritable(t *testing.T) {
	dir := filepath.Dir(StatusFile)
	tmpfs := regexp.MustCompile(`(?m)^\s*tmpfs:\s*\[([^\]]*)\]`)
	for _, f := range []string{"../../agent/docker-compose.yaml", "../../docker-compose.yaml"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`(?m)^\s*read_only:\s*true\b`).Match(b) {
			continue
		}
		m := tmpfs.FindSubmatch(b)
		if m == nil {
			t.Errorf("%s: read_only without a tmpfs for %s", f, dir)
			continue
		}
		found := false
		for _, p := range strings.Split(string(m[1]), ",") {
			if strings.TrimSpace(p) == dir {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: tmpfs %s does not include %s", f, m[1], dir)
		}
	}
}
