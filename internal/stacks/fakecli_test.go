package stacks

import (
	"os"
	"testing"
)

// TestMain lets the test binary act as the fake docker CLI (testing.go).
func TestMain(m *testing.M) {
	FakeCLIMain()
	os.Exit(m.Run())
}

func TestFakeSub(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"compose", "version", "--short"}, "version"},
		{stdinArgs("/s", "web", "/tmp/x/stack.env", "up", "--detach"), "up"},
		{nameArgs("web", "down", "--volumes"), "down"},
		{[]string{"ps"}, ""},
	} {
		if got := fakeSub(c.args); got != c.want {
			t.Errorf("%v: %q", c.args, got)
		}
	}
}
