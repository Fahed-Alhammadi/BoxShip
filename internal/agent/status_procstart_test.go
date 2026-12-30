package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// b3FakeProc writes a /proc with process pid started at start, on a host
// that had been up for uptime by then.
func b3FakeProc(t *testing.T, pid int, start time.Time, uptime time.Duration) {
	t.Helper()
	root := t.TempDir()
	boot := start.Add(-uptime).Unix()
	ticks := (start.Unix() - boot) * userHZ
	if err := os.MkdirAll(filepath.Join(root, strconv.Itoa(pid)), 0o755); err != nil {
		t.Fatal(err)
	}
	// Field 22 (starttime) is the 20th field after the command name, which
	// may contain spaces and parentheses.
	after := make([]string, 20)
	for i := range after {
		after[i] = "0"
	}
	after[0] = "S"
	after[19] = strconv.FormatInt(ticks, 10)
	stat := fmt.Sprintf("%d (BoxShip) x) %s 0 0\n", pid, strings.Join(after, " "))
	if err := os.WriteFile(filepath.Join(root, strconv.Itoa(pid), "stat"), []byte(stat), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stat"), []byte(fmt.Sprintf("cpu 1 2 3\nbtime %d\nprocesses 9\n", boot)), 0o644); err != nil {
		t.Fatal(err)
	}
	old := procRoot
	procRoot = root
	t.Cleanup(func() { procRoot = old })
}

// A fresh-looking status file written before the current process with
// that PID started (a reused PID, a shared /tmp) is not healthy.
func TestCheckStatusRefusesFileOlderThanProcess(t *testing.T) {
	now := time.Now()
	b3FakeProc(t, os.Getpid(), now.Add(-30*time.Second), 1000*time.Second)
	if got, ok := processStart(os.Getpid()); !ok || got.Unix() != now.Add(-30*time.Second).Unix() {
		t.Fatalf("start %v %v", got, ok)
	}
	p := filepath.Join(t.TempDir(), "s.json")
	for _, c := range []struct {
		age  time.Duration
		want bool
	}{{40 * time.Second, false}, {10 * time.Second, true}} {
		if err := writeStatus(p, Status{PID: os.Getpid(), UpdatedAt: now.Add(-c.age), Connected: true}); err != nil {
			t.Fatal(err)
		}
		if healthy, _ := CheckStatus(p, now); healthy != c.want {
			t.Errorf("age %s: healthy %v", c.age, healthy)
		}
		if healthy, _ := CheckStatusConnected(p, now); healthy != c.want {
			t.Errorf("age %s connected: healthy %v", c.age, healthy)
		}
	}
	// No /proc (not Linux): the check is skipped.
	procRoot = filepath.Join(t.TempDir(), "none")
	if _, ok := processStart(os.Getpid()); ok {
		t.Fatal("start without /proc")
	}
}

// A host that is up for years: the ticks since boot, counted in nanoseconds,
// do not fit into 64 bits after about 2.9 years.
func TestProcessStartAfterYearsOfUptime(t *testing.T) {
	start := time.Now().Add(-30 * time.Second)
	for _, years := range []time.Duration{2, 3, 6, 20} {
		b3FakeProc(t, os.Getpid(), start, years*365*24*time.Hour)
		if got, ok := processStart(os.Getpid()); !ok || got.Unix() != start.Unix() {
			t.Errorf("up for %d years: start %v %v, want %v", years, got, ok, start)
		}
	}
}
