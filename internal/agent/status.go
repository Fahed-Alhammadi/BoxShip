package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// StatusFile is where a running agent reports that its loop is alive, for
// "boxship healthcheck" (the image HEALTHCHECK runs it in both modes).
const StatusFile = "/tmp/boxship-agent.json"

// Status timings: written every statusEvery, stale after statusStale.
const (
	statusEvery = 15 * time.Second
	statusStale = 60 * time.Second
)

// Status is the content of the status file. Connected is informational:
// the agent is healthy while its loop runs, even when the server is
// unreachable (the server's "online" badge is the connection signal).
type Status struct {
	PID       int       `json:"pid"`
	UpdatedAt time.Time `json:"updatedAt"`
	Connected bool      `json:"connected"`
	HostID    string    `json:"hostId,omitempty"`
}

// writeStatus writes the status file atomically (mode 0644: nothing secret).
func writeStatus(path string, s Status) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b, 0o644)
}

// CheckStatus is the agent-mode health check. found is false when there is
// no status file (server mode: use the HTTP check). Otherwise healthy means
// the file is fresh (updated less than 60 s ago) and its process is alive.
func CheckStatus(path string, now time.Time) (healthy, found bool) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, false
	}
	if err != nil {
		return false, true
	}
	var s Status
	if json.Unmarshal(b, &s) != nil || s.PID <= 0 {
		return false, true
	}
	if age := now.Sub(s.UpdatedAt); age < 0 || age >= statusStale {
		return false, true
	}
	// A status file left by an earlier process whose PID was reused (a
	// shared /tmp) was written before the current process started.
	if started, ok := processStart(s.PID); ok && s.UpdatedAt.Before(started.Add(-time.Second)) {
		return false, true
	}
	return processAlive(s.PID), true
}

// procRoot is where /proc is read; tests replace it.
var procRoot = "/proc"

// userHZ is the kernel's clock tick for /proc/<pid>/stat (USER_HZ, 100 on
// every Linux architecture BoxShip ships for).
const userHZ = 100

// processStart returns when process pid started, from /proc/<pid>/stat
// (field 22, ticks since boot) and the boot time in /proc/stat. ok is
// false without /proc (not Linux) or when either cannot be read.
func processStart(pid int) (time.Time, bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return time.Time{}, false
	}
	// The command name (field 2) is in parentheses and may contain
	// spaces: the fields after the last ")" start at field 3.
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return time.Time{}, false
	}
	fields := strings.Fields(string(b[i+1:]))
	if len(fields) < 20 {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil || ticks < 0 {
		return time.Time{}, false
	}
	st, err := os.ReadFile(filepath.Join(procRoot, "stat"))
	if err != nil {
		return time.Time{}, false
	}
	for _, line := range strings.Split(string(st), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			boot, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil || boot <= 0 {
				return time.Time{}, false
			}
			// Whole seconds first: all ticks as nanoseconds overflow on a
			// host that is up for about 2.9 years.
			return time.Unix(boot+ticks/userHZ, ticks%userHZ*int64(time.Second/userHZ)), true
		}
	}
	return time.Time{}, false
}

// CheckStatusConnected is `boxship healthcheck --connected` in agent
// mode (Milestone 6: the updater helper's health check of a new agent):
// healthy only when CheckStatus is healthy and the agent reports that it
// is connected to the server. found is as for CheckStatus.
func CheckStatusConnected(path string, now time.Time) (healthy, found bool) {
	healthy, found = CheckStatus(path, now)
	if !healthy {
		return false, found
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false, true
	}
	var s Status
	if json.Unmarshal(b, &s) != nil {
		return false, true
	}
	return s.Connected, true
}

// processAlive: signal 0 checks existence; EPERM means it exists but
// belongs to another user (the health check may run as root).
func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}
