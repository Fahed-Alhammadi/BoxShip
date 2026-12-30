package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCheckStatusConnected(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.json")
	now := time.Now()
	// Started long before the status file, however young this test run is.
	b3FakeProc(t, os.Getpid(), now.Add(-time.Hour), time.Hour)
	if _, found := CheckStatusConnected(p, now); found {
		t.Fatal("missing file found")
	}
	cases := []struct {
		name string
		s    Status
		want bool
	}{
		{"fresh and connected", Status{PID: os.Getpid(), UpdatedAt: now.Add(-5 * time.Second), Connected: true}, true},
		{"fresh, not connected", Status{PID: os.Getpid(), UpdatedAt: now.Add(-5 * time.Second)}, false},
		{"stale but connected", Status{PID: os.Getpid(), UpdatedAt: now.Add(-2 * time.Minute), Connected: true}, false},
		{"dead pid, connected", Status{PID: 1 << 22, UpdatedAt: now, Connected: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := writeStatus(p, tc.s); err != nil {
				t.Fatal(err)
			}
			healthy, found := CheckStatusConnected(p, now)
			if !found || healthy != tc.want {
				t.Fatalf("healthy %v found %v, want %v", healthy, found, tc.want)
			}
		})
	}
	_ = os.WriteFile(p, []byte("{"), 0o644)
	if healthy, found := CheckStatusConnected(p, now); healthy || !found {
		t.Fatal("broken file healthy")
	}
}
