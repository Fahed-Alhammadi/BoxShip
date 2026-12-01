package stacks

// A fake `docker` CLI for tests of this package and others (server, e2e):
// the test binary itself, started through a symlink named "docker". It
// records its argv, environment, working directory, the DOCKER_CONFIG it
// was given and the stack files it was pointed at, then prints scripted
// output. Nothing in the server or agent uses it; it does not import
// "testing", so the binary stays free of it.
//
// Use: call FakeCLIMain first in TestMain, then NewFakeCLI(t) and pass its
// Path as LocalConfig.Docker.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// FakeStep scripts the fake CLI's answer to one compose subcommand.
type FakeStep struct {
	Lines      []string      `json:"lines,omitempty"`      // printed to stdout, one per line
	Stderr     []string      `json:"stderr,omitempty"`     // printed to stderr
	Exit       int           `json:"exit,omitempty"`       // exit status
	Sleep      time.Duration `json:"sleep,omitempty"`      // wait before exiting
	IgnoreTerm bool          `json:"ignoreTerm,omitempty"` // ignore SIGTERM (only SIGKILL ends it)
	Child      bool          `json:"child,omitempty"`      // start a `sleep` child in the same process group
	// WriteProject writes these files into --project-directory before
	// anything else, like a container with a `.:/app` mount would.
	WriteProject map[string]string `json:"writeProject,omitempty"`
}

// FakeCall is one recorded run of the fake CLI.
type FakeCall struct {
	Args          []string          `json:"args"`
	Env           []string          `json:"env"`
	Dir           string            `json:"dir"`
	Sub           string            `json:"sub"`           // the compose subcommand ("up", "pull", "version"…)
	DockerConfig  string            `json:"dockerConfig"`  // config.json in DOCKER_CONFIG
	ConfigDirMode os.FileMode       `json:"configDirMode"` // permissions of DOCKER_CONFIG
	Files         map[string]string `json:"files"`         // compose.yaml and .env of --project-directory (as on disk)
	Stdin         string            `json:"stdin"`         // what it read on stdin with --file -
	EnvFile       string            `json:"envFile"`       // the --env-file path
	EnvFileData   string            `json:"envFileData"`   // its content
	PID           int               `json:"pid"`
	ChildPID      int               `json:"childPid,omitempty"`
}

// FakeCLI is a fake docker CLI in its own folder.
type FakeCLI struct {
	Dir  string // script.json and calls/
	Path string // Dir/docker: pass it as LocalConfig.Docker
}

// FakeTB is the part of testing.TB NewFakeCLI needs.
type FakeTB interface {
	Helper()
	Fatalf(format string, args ...any)
	TempDir() string
}

// NewFakeCLI creates the fake's folder: a "docker" symlink to the running
// test binary.
func NewFakeCLI(t FakeTB) *FakeCLI {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("fake docker CLI: %v", err)
	}
	d := t.TempDir()
	f := &FakeCLI{Dir: d, Path: filepath.Join(d, "docker")}
	if err := os.Symlink(exe, f.Path); err != nil {
		t.Fatalf("fake docker CLI: %v", err)
	}
	if err := os.Mkdir(filepath.Join(d, "calls"), 0o700); err != nil {
		t.Fatalf("fake docker CLI: %v", err)
	}
	return f
}

// Script sets the answers per compose subcommand. Without a step, version
// prints "v2.40.3" and every other subcommand prints "fake <sub>" and
// succeeds.
func (f *FakeCLI) Script(steps map[string]FakeStep) error {
	b, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(f.Dir, "script.json"), b, 0o600)
}

// Calls returns the recorded runs in start order.
func (f *FakeCLI) Calls() []FakeCall {
	es, _ := os.ReadDir(filepath.Join(f.Dir, "calls"))
	names := make([]string, 0, len(es))
	for _, e := range es {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	var out []FakeCall
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(f.Dir, "calls", n))
		if err != nil {
			continue
		}
		var c FakeCall
		if json.Unmarshal(b, &c) == nil {
			out = append(out, c)
		}
	}
	return out
}

// FakeCLIMain runs the fake CLI and exits when the process was started as
// "docker" (through NewFakeCLI's symlink); otherwise it returns at once.
// Call it first in TestMain.
func FakeCLIMain() {
	if filepath.Base(os.Args[0]) != "docker" {
		return
	}
	os.Exit(fakeCLI(filepath.Dir(os.Args[0]), os.Args[1:]))
}

// fakeSub finds the compose subcommand: the first argument after
// "compose" that is not a flag or a flag's value.
func fakeSub(args []string) string {
	if len(args) == 0 || args[0] != "compose" {
		return ""
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") {
			if !strings.Contains(a, "=") && a != "--short" {
				i++ // every global flag used here takes a value
			}
			continue
		}
		return a
	}
	return ""
}

func fakeCLI(dir string, args []string) int {
	sub := fakeSub(args)
	var steps map[string]FakeStep
	if b, err := os.ReadFile(filepath.Join(dir, "script.json")); err == nil {
		_ = json.Unmarshal(b, &steps)
	}
	step, ok := steps[sub]
	if !ok {
		step = FakeStep{Lines: []string{"fake " + sub}}
		if sub == "version" {
			step = FakeStep{Lines: []string{"v2.40.3"}}
		}
	}
	if step.IgnoreTerm {
		signal.Ignore(syscall.SIGTERM)
	}
	wd, _ := os.Getwd()
	c := FakeCall{Args: args, Env: os.Environ(), Dir: wd, Sub: sub, PID: os.Getpid(), Files: map[string]string{}}
	if cd := os.Getenv("DOCKER_CONFIG"); cd != "" {
		if b, err := os.ReadFile(filepath.Join(cd, "config.json")); err == nil {
			c.DockerConfig = string(b)
		}
		if fi, err := os.Stat(cd); err == nil {
			c.ConfigDirMode = fi.Mode().Perm()
		}
	}
	for i := 0; i+1 < len(args); i++ {
		switch v := args[i+1]; args[i] {
		case "--project-directory":
			for f, data := range step.WriteProject {
				_ = os.WriteFile(filepath.Join(v, f), []byte(data), 0o600)
			}
			for _, f := range []string{ComposeFile, EnvFile} {
				if b, err := os.ReadFile(filepath.Join(v, f)); err == nil {
					c.Files[f] = string(b)
				}
			}
		case "--file":
			if v == "-" {
				b, _ := io.ReadAll(os.Stdin)
				c.Stdin = string(b)
			}
		case "--env-file":
			c.EnvFile = v
			if b, err := os.ReadFile(v); err == nil {
				c.EnvFileData = string(b)
			}
		}
	}
	if step.Child {
		cmd := exec.Command("sleep", "3600")
		if err := cmd.Start(); err == nil {
			c.ChildPID = cmd.Process.Pid
		}
	}
	b, _ := json.Marshal(c)
	name := fmt.Sprintf("%020d-%d", time.Now().UnixNano(), os.Getpid())
	tmp := filepath.Join(dir, "calls", name+".tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, filepath.Join(dir, "calls", name+".json"))
	}
	for _, l := range step.Lines {
		fmt.Fprintln(os.Stdout, l)
	}
	for _, l := range step.Stderr {
		fmt.Fprintln(os.Stderr, l)
	}
	if step.Sleep > 0 {
		time.Sleep(step.Sleep)
	}
	return step.Exit
}
