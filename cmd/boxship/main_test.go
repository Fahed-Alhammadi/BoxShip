package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunVersionPrintsVersion(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"version"}, &out, &errb); code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	if out.String() != "boxship dev\n" {
		t.Fatalf("stdout = %q", out.String())
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"nope"}, &out, &errb); code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
	if !strings.Contains(errb.String(), `unknown command "nope"`) {
		t.Fatalf("stderr = %q", errb.String())
	}
}

// TestRunDispatchAgentAndUsers checks that "agent" and "users" reach their
// subcommands. With an empty environment the agent fails on its config and
// "users" without a subcommand prints its usage, whether the subcommands
// are the Phase A stubs or the real ones.
func TestRunDispatchAgentAndUsers(t *testing.T) {
	old := getenv
	getenv = func(string) string { return "" }
	t.Cleanup(func() { getenv = old })

	var out, errb bytes.Buffer
	if code := run([]string{"agent"}, &out, &errb); code != 1 {
		t.Fatalf("agent: code = %d, want 1 (%s)", code, errb.String())
	}
	if !strings.HasPrefix(errb.String(), "agent: ") {
		t.Fatalf("agent stderr = %q", errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"users"}, &out, &errb); code != 2 {
		t.Fatalf("users: code = %d, want 2", code)
	}
	if !strings.Contains(errb.String(), "usage: boxship users") {
		t.Fatalf("users stderr = %q", errb.String())
	}
}
