//go:build unix

package stacks

import (
	"errors"
	"os/exec"
	"syscall"
)

// inGroup starts cmd in its own process group, and makes cancelling it
// send SIGTERM to the whole group (compose and the plugins it started).
func inGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return signalGroup(cmd, syscall.SIGTERM) }
}

// killGroup sends SIGKILL to what is left of cmd's process group.
func killGroup(cmd *exec.Cmd) { _ = signalGroup(cmd, syscall.SIGKILL) }

// pidAlive reports whether a process with this PID exists (EPERM: it
// exists but belongs to another user).
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func signalGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd.Process == nil || cmd.Process.Pid <= 0 {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, sig)
}
