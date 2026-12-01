//go:build !unix

package stacks

import "os/exec"

// inGroup: no process groups here; cancelling kills the process only.
func inGroup(*exec.Cmd) {}

func killGroup(*exec.Cmd) {}

// pidAlive: unknown here, so leftovers of other PIDs are kept.
func pidAlive(int) bool { return true }
