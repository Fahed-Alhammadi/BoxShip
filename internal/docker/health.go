package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// WaitOptions tune WaitHealthy.
type WaitOptions struct {
	// Timeout bounds the whole wait (required; ≤ 0 means 60 s).
	Timeout time.Duration
	// Stable is how long a container without a health check (and without
	// Exec) must keep running; 0 means running once is enough.
	Stable time.Duration
	// Poll is the time between two looks (0 means 1 s).
	Poll time.Duration
	// Exec, when set, is the health check: the command (argv) is run in the
	// container with ExecRun at every poll and must exit 0 ExecOK times in
	// a row. The engine's own health status still fails the wait when it
	// turns unhealthy.
	Exec []string
	// ExecOK is the number of consecutive successful Exec runs needed
	// (0 means 1).
	ExecOK int
}

// UnhealthyError is a failed WaitHealthy: why the container is not healthy.
type UnhealthyError struct{ Reason string }

func (e *UnhealthyError) Error() string { return e.Reason }

// WaitHealthy returns nil when container id runs and is healthy: its
// engine health check reports "healthy"; or, without a health check, it
// has run for o.Stable without a restart; or, with o.Exec, the command
// exited 0 o.ExecOK times in a row. It fails at once (*UnhealthyError)
// when the container exits, restarts or turns unhealthy, and at o.Timeout.
// It returns ctx.Err() when ctx ends first.
func WaitHealthy(ctx context.Context, api API, id string, o WaitOptions) error {
	if o.Timeout <= 0 {
		o.Timeout = 60 * time.Second
	}
	if o.Poll <= 0 {
		o.Poll = time.Second
	}
	if o.ExecOK <= 0 {
		o.ExecOK = 1
	}
	deadline := time.NewTimer(o.Timeout)
	defer deadline.Stop()

	restarts := -1
	var runningSince time.Time
	okRuns := 0
	lastWhy := "it did not start"
	for {
		d, err := api.InspectContainer(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, ErrNotFound) {
				return &UnhealthyError{Reason: "the container is gone"}
			}
			return fmt.Errorf("inspect the container: %w", err)
		}
		st := d.State
		if st.Status == "" {
			st.Status = d.Summary.State
		}
		if restarts < 0 {
			restarts = st.RestartCount
		}
		switch {
		case st.Status == "exited" || st.Status == "dead" || st.Status == "removing":
			return &UnhealthyError{Reason: fmt.Sprintf("the container stopped (exit code %d)", st.ExitCode)}
		case st.Status == "restarting" || st.RestartCount > restarts:
			return &UnhealthyError{Reason: "the container keeps restarting"}
		case st.Health == "unhealthy":
			return &UnhealthyError{Reason: "the container's health check reports unhealthy"}
		}
		running := st.Status == "running"
		if running && runningSince.IsZero() {
			runningSince = time.Now()
		}
		switch {
		case !running:
			lastWhy = "it did not start (" + st.Status + ")"
		case len(o.Exec) > 0:
			code, err := api.ExecRun(ctx, id, o.Exec)
			switch {
			case err != nil && ctx.Err() != nil:
				return ctx.Err()
			case err != nil:
				okRuns = 0
				lastWhy = "its health command could not run: " + err.Error()
			case code != 0:
				okRuns = 0
				lastWhy = fmt.Sprintf("%s exited with code %d", strings.Join(o.Exec, " "), code)
			default:
				okRuns++
				if okRuns >= o.ExecOK {
					return nil
				}
			}
		case st.Health == "healthy":
			return nil
		case st.Health == "starting":
			lastWhy = "its health check still reports starting"
		default: // no health check
			if time.Since(runningSince) >= o.Stable {
				return nil
			}
			lastWhy = "it has not run long enough"
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return &UnhealthyError{Reason: fmt.Sprintf("the container was not healthy within %s: %s",
				o.Timeout.Round(time.Second), lastWhy)}
		case <-time.After(o.Poll):
		}
	}
}
