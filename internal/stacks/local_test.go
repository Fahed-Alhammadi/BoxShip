package stacks

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// b1Env is a local runner on temp folders with the fake CLI.
type b1Env struct {
	cli    *FakeCLI
	stacks string
	tmp    string
	logs   *b1LogBuf
	r      Runner
}

type b1LogBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *b1LogBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *b1LogBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func b1NewEnv(t *testing.T, mutate func(*LocalConfig)) *b1Env {
	t.Helper()
	e := &b1Env{cli: NewFakeCLI(t), stacks: t.TempDir(), tmp: t.TempDir(), logs: &b1LogBuf{}}
	c := LocalConfig{
		Dir: e.stacks, DockerHost: "unix:///var/run/docker.sock", Docker: e.cli.Path,
		API: &dockertest.FakeAPI{}, TempDir: e.tmp, WaitDelay: 300 * time.Millisecond,
		Logger: slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	if mutate != nil {
		mutate(&c)
	}
	e.r = NewLocal(c)
	return e
}

func (e *b1Env) script(t *testing.T, steps map[string]FakeStep) {
	t.Helper()
	if err := e.cli.Script(steps); err != nil {
		t.Fatal(err)
	}
}

// opCalls are the recorded runs other than `compose version`.
func (e *b1Env) opCalls() []FakeCall {
	return slices.DeleteFunc(e.cli.Calls(), func(c FakeCall) bool { return c.Sub == "version" })
}

func (e *b1Env) assertNoConfigLeft(t *testing.T) {
	t.Helper()
	es, _ := os.ReadDir(e.tmp)
	for _, x := range es {
		if strings.HasPrefix(x.Name(), configPrefix) {
			t.Errorf("per-run DOCKER_CONFIG left: %s", x.Name())
		}
	}
}

type b1Lines struct {
	mu    sync.Mutex
	lines []Line
}

func (b *b1Lines) WriteLine(l Line) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, l)
	return nil
}

func (b *b1Lines) texts() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, l := range b.lines {
		out = append(out, l.Text)
	}
	return out
}

func b1WaitCalls(t *testing.T, e *b1Env, sub string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c := 0
		for _, x := range e.cli.Calls() {
			if x.Sub == sub {
				c++
			}
		}
		if c >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("fake CLI never ran %q %d times", sub, n)
}

func TestLocalDeployArgvEnvAndLogins(t *testing.T) {
	t.Setenv("BOXSHIP_JOIN_TOKEN", "bsj_must-not-leak")
	t.Setenv("BOXSHIP_ADMIN_PASSWORD", "admin-must-not-leak")
	e := b1NewEnv(t, nil)
	e.script(t, map[string]FakeStep{"up": {Lines: []string{"Container web-app-1  Started"}}})
	var out b1Lines
	req := DeployRequest{
		Compose: "services:\n  app:\n    image: ghcr.io/me/app\n", Env: "TOKEN=hunter2\n", Pull: true,
		Auths: Auths{"docker.io": {Username: "hubuser", Password: "hubpass"}, "ghcr.io": {Username: "gh", Password: "ghp_x"}},
	}
	if err := e.r.Deploy(context.Background(), "web", req, &out); err != nil {
		t.Fatal(err)
	}
	calls := e.opCalls()
	if len(calls) != 2 {
		t.Fatalf("calls %+v", calls)
	}
	d := filepath.Join(e.stacks, "web")
	b1EnvFile := func(c FakeCall) string {
		for _, kv := range c.Env {
			if v, ok := strings.CutPrefix(kv, "DOCKER_CONFIG="); ok {
				return filepath.Join(v, envFileName)
			}
		}
		return ""
	}
	base := func(c FakeCall) []string {
		return []string{"compose", "--ansi", "never", "--progress", "plain", "--project-name", "web",
			"--project-directory", d, "--file", "-", "--env-file", b1EnvFile(c)}
	}
	if want := append(base(calls[0]), "pull"); !slices.Equal(calls[0].Args, want) {
		t.Errorf("pull argv\n got %q\nwant %q", calls[0].Args, want)
	}
	if want := append(base(calls[1]), "up", "--detach", "--remove-orphans"); !slices.Equal(calls[1].Args, want) {
		t.Errorf("up argv\n got %q\nwant %q", calls[1].Args, want)
	}
	for _, c := range calls {
		if c.Stdin != req.Compose || c.EnvFileData != req.Env {
			t.Errorf("stdin %q env file %q", c.Stdin, c.EnvFileData)
		}
		env := slices.Sorted(slices.Values(c.Env))
		var keys []string
		for _, kv := range env {
			keys = append(keys, strings.SplitN(kv, "=", 2)[0])
		}
		if !slices.Equal(keys, []string{"DOCKER_CLI_HINTS", "DOCKER_CONFIG", "DOCKER_HOST", "PATH"}) {
			t.Errorf("env keys %v", keys)
		}
		cfgDir := ""
		for _, kv := range c.Env {
			if v, ok := strings.CutPrefix(kv, "DOCKER_CONFIG="); ok {
				cfgDir = v
			}
		}
		if !slices.Contains(c.Env, "DOCKER_HOST=unix:///var/run/docker.sock") ||
			!slices.Contains(c.Env, "DOCKER_CLI_HINTS=false") || filepath.Dir(cfgDir) != e.tmp {
			t.Errorf("env %v", c.Env)
		}
		if strings.Contains(strings.Join(c.Env, "\n"), "leak") {
			t.Error("the process's secrets reached the CLI")
		}
		if c.ConfigDirMode != 0o700 {
			t.Errorf("DOCKER_CONFIG mode %v", c.ConfigDirMode)
		}
		var cfg struct {
			Auths map[string]struct{ Auth string } `json:"auths"`
		}
		if err := json.Unmarshal([]byte(c.DockerConfig), &cfg); err != nil {
			t.Fatalf("config.json %q: %v", c.DockerConfig, err)
		}
		if len(cfg.Auths) != 2 ||
			cfg.Auths["https://index.docker.io/v1/"].Auth != base64.StdEncoding.EncodeToString([]byte("hubuser:hubpass")) ||
			cfg.Auths["ghcr.io"].Auth != base64.StdEncoding.EncodeToString([]byte("gh:ghp_x")) {
			t.Errorf("config.json %s", c.DockerConfig)
		}
		// The reference copies are written; the working directory is the
		// per-run folder.
		if c.Files["compose.yaml"] != req.Compose || c.Files[".env"] != req.Env || filepath.Base(c.Dir) != filepath.Base(filepath.Dir(b1EnvFile(c))) {
			t.Errorf("files %v dir %s", c.Files, c.Dir)
		}
	}
	if !slices.Contains(out.texts(), "Container web-app-1  Started") || !slices.Contains(out.texts(), "fake pull") {
		t.Errorf("output %v", out.texts())
	}
	for _, l := range out.lines {
		if l.Type != LineOutput {
			t.Errorf("runner wrote a %q line", l.Type)
		}
	}
	e.assertNoConfigLeft(t)
	logs := e.logs.String()
	for _, secret := range []string{"hubpass", "ghp_x", "hunter2", base64.StdEncoding.EncodeToString([]byte("hubuser:hubpass")), "config.json"} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs contain %q: %s", secret, logs)
		}
	}
	if !strings.Contains(logs, `"stack":"web"`) || !strings.Contains(logs, `"command":"up"`) || !strings.Contains(logs, `"exit":0`) {
		t.Errorf("logs %s", logs)
	}
}

// "~" and ${HOME}: compose gets the HOME of the stack's .env, the same on
// every deploy, and nothing runs when there is none.
func TestLocalDeployHome(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	c := "services:\n  app:\n    image: nginx\n    volumes:\n      - ~/config:/config\n"
	for range 2 {
		if err := e.r.Deploy(context.Background(), "web", DeployRequest{Compose: c, Env: "HOME=/home/user\n"}, Discard); err != nil {
			t.Fatal(err)
		}
	}
	calls := e.opCalls()
	if len(calls) != 2 {
		t.Fatalf("%d calls", len(calls))
	}
	for _, call := range calls {
		if !slices.Contains(call.Env, "HOME=/home/user") {
			t.Errorf("env %v", call.Env)
		}
		if slices.Contains(call.Env, "DOCKER_CONFIG=/home/user") {
			t.Errorf("DOCKER_CONFIG must stay the run's own folder: %v", call.Env)
		}
	}
	err := e.r.Deploy(context.Background(), "web", DeployRequest{Compose: c}, Discard)
	if err == nil || !strings.Contains(err.Error(), "compose.yaml line 5") || !strings.Contains(err.Error(), "HOME=/home/you") {
		t.Errorf("without HOME: %v", err)
	}
	if n := len(e.opCalls()); n != 2 {
		t.Errorf("compose ran although the stack was refused (%d calls)", n)
	}
}

// A page closed during the check must not tell everyone that the host
// cannot run stacks.
func TestLocalInfoCallerGone(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if in, err := e.r.Info(ctx); err != nil || !in.Enabled {
		t.Fatalf("info %+v %v", in, err)
	}
	if err := e.r.Deploy(context.Background(), "web", DeployRequest{Compose: testCompose}, Discard); err != nil {
		t.Fatal(err)
	}
}

func TestLocalActArgv(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	ctx := context.Background()
	if err := e.r.Deploy(ctx, "web", DeployRequest{Compose: testCompose, Env: ""}, Discard); err != nil {
		t.Fatal(err)
	}
	base := []string{"compose", "--ansi", "never", "--progress", "plain", "--project-name", "web"}
	for _, c := range []struct {
		req  ActRequest
		want []string
	}{
		{ActRequest{Action: ActStop}, append(slices.Clone(base), "stop")},
		{ActRequest{Action: ActStart}, append(slices.Clone(base), "start")},
		{ActRequest{Action: ActRestart}, append(slices.Clone(base), "restart")},
		{ActRequest{Action: ActDown}, append(slices.Clone(base), "down", "--remove-orphans")},
		{ActRequest{Action: ActDown, Volumes: true}, append(slices.Clone(base), "down", "--remove-orphans", "--volumes")},
	} {
		if err := e.r.Act(ctx, "web", c.req, Discard); err != nil {
			t.Fatal(err)
		}
		calls := e.opCalls()
		got := calls[len(calls)-1]
		if !slices.Equal(got.Args, c.want) || got.Stdin != "" {
			t.Errorf("%+v\n got %q\nwant %q", c.req, got.Args, c.want)
		}
	}
	if err := e.r.Act(ctx, "web", ActRequest{Action: "kill"}, Discard); err == nil {
		t.Error("unknown action accepted")
	}
	// Without files: the same, by project name.
	if _, err := e.r.RemoveFiles(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if err := e.r.Act(ctx, "web", ActRequest{Action: ActStop}, Discard); err != nil {
		t.Fatal(err)
	}
	calls := e.opCalls()
	if got := calls[len(calls)-1]; !slices.Equal(got.Args, append(slices.Clone(base), "stop")) {
		t.Errorf("stop without files: %q", got.Args)
	}
	e.assertNoConfigLeft(t)
}

func TestLocalFailureReportsExitAndLastLine(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	e.script(t, map[string]FakeStep{"up": {Lines: []string{"pulling"}, Stderr: []string{"Error: no such image: nope", ""}, Exit: 17}})
	err := e.r.Deploy(context.Background(), "web", DeployRequest{Compose: testCompose}, Discard)
	if err == nil || !strings.Contains(err.Error(), "exit status 17") || !strings.Contains(err.Error(), "no such image: nope") {
		t.Fatalf("err %v", err)
	}
	e.assertNoConfigLeft(t)
	if !strings.Contains(e.logs.String(), `"exit":17`) {
		t.Errorf("logs %s", e.logs.String())
	}
}

func b1ProcessGone(pid int) bool {
	err := syscall.Kill(pid, 0)
	return errors.Is(err, syscall.ESRCH)
}

func TestLocalTimeoutKillsGroup(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	e.script(t, map[string]FakeStep{"up": {IgnoreTerm: true, Child: true, Sleep: time.Hour}})
	start := time.Now()
	err := e.r.Deploy(context.Background(), "web", DeployRequest{Compose: testCompose, Timeout: 500 * time.Millisecond}, Discard)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Fatalf("took %v", d)
	}
	calls := e.opCalls()
	if len(calls) != 1 || calls[0].ChildPID == 0 {
		t.Fatalf("calls %+v", calls)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !(b1ProcessGone(calls[0].PID) && b1ProcessGone(calls[0].ChildPID)) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(calls[0].ChildPID, syscall.SIGKILL)
			t.Fatal("compose or its child survived the timeout")
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.assertNoConfigLeft(t)
}

func TestLocalCancel(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	e.script(t, map[string]FakeStep{"up": {Sleep: time.Hour}})
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- e.r.Deploy(ctx, "web", DeployRequest{Compose: testCompose}, Discard) }()
	b1WaitCalls(t, e, "up", 1)
	cancel()
	select {
	case err := <-errc:
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("err %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not stop the deploy")
	}
	e.assertNoConfigLeft(t)
}

func TestLocalSweepsLeftoverConfigs(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	// A PID that has exited.
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	deadPID := dead.Process.Pid
	self, parent := strconv.Itoa(os.Getpid()), strconv.Itoa(os.Getppid())
	mk := func(name string, mtime time.Time) string {
		d := filepath.Join(tmp, name)
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(d, "config.json"), []byte("{}"), 0o600)
		_ = os.Chtimes(d, mtime, mtime)
		return d
	}
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	gone := []string{
		mk(configPrefix+"legacy", past),                       // no PID, old
		mk(configPrefix+strconv.Itoa(deadPID)+"-abc", future), // dead owner, however new
		mk(configPrefix+self+"-old", past),                    // own PID (repeats after a restart), old
	}
	kept := []string{
		mk(configPrefix+"running", future),    // no PID, new
		mk(configPrefix+parent+"-live", past), // another live process, however old
		mk(configPrefix+self+"-new", future),  // own PID, new
		mk("unrelated", past),
	}
	NewLocal(LocalConfig{Dir: t.TempDir(), TempDir: tmp, Logger: slog.New(slog.DiscardHandler)})
	for _, d := range gone {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("leftover %s not removed", filepath.Base(d))
		}
	}
	for _, d := range kept {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s removed", filepath.Base(d))
		}
	}
	// New folders carry this process's PID.
	d, err := newDockerConfig(tmp, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(d)
	if pid, ok := ownerPID(filepath.Base(d)); !ok || pid != os.Getpid() {
		t.Errorf("folder %s", filepath.Base(d))
	}
}

func TestLocalLongLinesCut(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	long := strings.Repeat("é", MaxLineText) // 2 bytes each
	e.script(t, map[string]FakeStep{"up": {Lines: []string{long, "after"}}})
	var out b1Lines
	if err := e.r.Deploy(context.Background(), "web", DeployRequest{Compose: testCompose}, &out); err != nil {
		t.Fatal(err)
	}
	texts := out.texts()
	if len(texts) != 2 || len(texts[0]) > MaxLineText || len(texts[0]) < MaxLineText-1 || texts[1] != "after" {
		t.Fatalf("lines %d %v", len(texts), len(texts[0]))
	}
	if !strings.HasPrefix(long, texts[0]) {
		t.Error("cut line is not a prefix")
	}
}

func TestLocalBusy(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	e.script(t, map[string]FakeStep{"up": {Sleep: 1500 * time.Millisecond}})
	ctx := context.Background()
	errc := make(chan error, 1)
	go func() { errc <- e.r.Deploy(ctx, "web", DeployRequest{Compose: testCompose}, Discard) }()
	b1WaitCalls(t, e, "up", 1)
	if err := e.r.Deploy(ctx, "web", DeployRequest{Compose: testCompose}, Discard); !errors.Is(err, ErrBusy) {
		t.Errorf("second deploy: %v", err)
	}
	if err := e.r.Act(ctx, "web", ActRequest{Action: ActStop}, Discard); !errors.Is(err, ErrBusy) {
		t.Errorf("act: %v", err)
	}
	if _, err := e.r.RemoveFiles(ctx, "web"); !errors.Is(err, ErrBusy) {
		t.Errorf("remove: %v", err)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if err := e.r.Act(ctx, "web", ActRequest{Action: ActStop}, Discard); err != nil {
		t.Errorf("after: %v", err)
	}
}

func TestLocalProcessCap(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, func(c *LocalConfig) { c.MaxProcs = 2 })
	e.script(t, map[string]FakeStep{"up": {Sleep: 1500 * time.Millisecond}})
	ctx := context.Background()
	var wg sync.WaitGroup
	for _, n := range []string{"a", "b", "c"} {
		wg.Go(func() {
			if err := e.r.Deploy(ctx, n, DeployRequest{Compose: testCompose}, Discard); err != nil {
				t.Error(err)
			}
		})
	}
	b1WaitCalls(t, e, "up", 2)
	time.Sleep(300 * time.Millisecond)
	if n := len(e.opCalls()); n != 2 {
		t.Errorf("%d compose processes at once, want 2", n)
	}
	// A waiting operation gives up with its context.
	cctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if err := e.r.Deploy(cctx, "d", DeployRequest{Compose: testCompose}, Discard); err == nil {
		t.Error("waiting deploy ignored its context")
	}
	wg.Wait()
	if n := len(e.opCalls()); n != 3 {
		t.Errorf("%d runs", n)
	}
}

func TestLocalWriterErrorDoesNotStop(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	failing := LineWriterFunc(func(Line) error { return errors.New("browser gone") })
	if err := e.r.Deploy(context.Background(), "web", DeployRequest{Compose: testCompose, Pull: true}, failing); err != nil {
		t.Fatal(err)
	}
	if n := len(e.opCalls()); n != 2 {
		t.Fatalf("%d runs, want pull and up", n)
	}
}

func TestLocalBadNameAndAuth(t *testing.T) {
	t.Parallel()
	e := b1NewEnv(t, nil)
	ctx := context.Background()
	if err := e.r.Deploy(ctx, "../x", DeployRequest{}, Discard); !errors.Is(err, errBadName) {
		t.Error(err)
	}
	if err := e.r.Act(ctx, "A", ActRequest{Action: ActStop}, Discard); !errors.Is(err, errBadName) {
		t.Error(err)
	}
	if _, err := e.r.RemoveFiles(ctx, "a/b"); !errors.Is(err, errBadName) {
		t.Error(err)
	}
	err := e.r.Deploy(ctx, "web", DeployRequest{Compose: testCompose, Auths: Auths{"bad\nkey": {Username: "u", Password: "p"}}}, Discard)
	if err == nil || len(e.opCalls()) != 0 {
		t.Errorf("bad registry key: %v", err)
	}
	e.assertNoConfigLeft(t)
}

func TestLocalInfo(t *testing.T) {
	t.Parallel()
	const self = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	withSelf := func(mounts ...docker.MountPoint) func(*LocalConfig) {
		return func(c *LocalConfig) {
			api := &dockertest.FakeAPI{}
			api.AddContainer(dockertest.Container{ID: self, Name: "boxship", Mounts: mounts})
			c.API, c.SelfID = api, self
		}
	}
	t.Run("enabled outside a container", func(t *testing.T) {
		e := b1NewEnv(t, nil)
		in, err := e.r.Info(context.Background())
		if err != nil || !in.Enabled || in.ComposeVersion != "2.40.3" || in.Dir != e.stacks || in.Reason != "" {
			t.Fatalf("%+v %v", in, err)
		}
		e.assertNoConfigLeft(t)
		// Cached: the CLI is not asked again.
		_, _ = e.r.Info(context.Background())
		if n := len(e.cli.Calls()); n != 1 {
			t.Errorf("%d version calls", n)
		}
	})
	t.Run("enabled with the same-path mount", func(t *testing.T) {
		var e *b1Env
		e = b1NewEnv(t, func(c *LocalConfig) {
			withSelf(docker.MountPoint{Type: "bind", Source: c.Dir, Destination: c.Dir, RW: true})(c)
		})
		if in, _ := e.r.Info(context.Background()); !in.Enabled {
			t.Fatalf("%+v", in)
		}
	})
	t.Run("enabled inside a same-path parent mount", func(t *testing.T) {
		e := b1NewEnv(t, func(c *LocalConfig) {
			p := filepath.Dir(c.Dir)
			withSelf(docker.MountPoint{Type: "bind", Source: p, Destination: p, RW: true})(c)
		})
		if in, _ := e.r.Info(context.Background()); !in.Enabled {
			t.Fatalf("%+v", in)
		}
	})
	t.Run("self ID learned later", func(t *testing.T) {
		e := b1NewEnv(t, func(c *LocalConfig) {
			withSelf()(c)
			c.SelfID = ""
			c.SelfIDFunc = func(context.Context) string { return self }
		})
		if in, _ := e.r.Info(context.Background()); in.Enabled || !strings.Contains(in.Reason, "is not mounted") {
			t.Fatalf("%+v", in)
		}
	})

	cases := []struct {
		name   string
		mutate func(*LocalConfig)
		want   []string
	}{
		{"no folder outside a container", func(c *LocalConfig) { c.Dir = filepath.Join(c.Dir, "missing") }, []string{"does not exist"}},
		{"no folder in a container", func(c *LocalConfig) {
			withSelf()(c)
			c.Dir = filepath.Join(c.Dir, "missing")
		}, []string{"is not mounted", "- " + "%DIR%:%DIR%", "docker compose up -d"}},
		{"not mounted", func(c *LocalConfig) { withSelf()(c) }, []string{"is not mounted", "%DIR%:%DIR%"}},
		{"other host path", func(c *LocalConfig) {
			withSelf(docker.MountPoint{Type: "bind", Source: "/srv/elsewhere", Destination: c.Dir, RW: true})(c)
		}, []string{"mounted from /srv/elsewhere", "same path"}},
		{"volume", func(c *LocalConfig) {
			withSelf(docker.MountPoint{Type: "volume", Name: "stacks", Source: "/var/lib/docker/volumes/stacks/_data", Destination: c.Dir, RW: true})(c)
		}, []string{"volume mount"}},
		{"read-only mount", func(c *LocalConfig) {
			withSelf(docker.MountPoint{Type: "bind", Source: c.Dir, Destination: c.Dir})(c)
		}, []string{"read-only"}},
		{"no compose", func(c *LocalConfig) { c.Docker = filepath.Join(c.Dir, "no-docker-here") }, []string{"docker compose is not available"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var dirUsed string
			e := b1NewEnv(t, func(lc *LocalConfig) {
				c.mutate(lc)
				dirUsed = lc.Dir
			})
			in, err := e.r.Info(context.Background())
			if err != nil || in.Enabled {
				t.Fatalf("%+v %v", in, err)
			}
			for _, w := range c.want {
				if w = strings.ReplaceAll(w, "%DIR%", dirUsed); !strings.Contains(in.Reason, w) {
					t.Errorf("reason %q lacks %q", in.Reason, w)
				}
			}
			// Operations refuse with the reason.
			err = e.r.Deploy(context.Background(), "web", DeployRequest{Compose: testCompose}, Discard)
			if !errors.Is(err, ErrUnavailable) || err.Error() != in.Reason {
				t.Errorf("deploy: %v", err)
			}
		})
	}
	t.Run("compose fails", func(t *testing.T) {
		e := b1NewEnv(t, nil)
		e.script(t, map[string]FakeStep{"version": {Stderr: []string{"docker: 'compose' is not a docker command."}, Exit: 1}})
		in, _ := e.r.Info(context.Background())
		if in.Enabled || !strings.Contains(in.Reason, "'compose' is not a docker command") {
			t.Fatalf("%+v", in)
		}
	})
	t.Run("read-only folder", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root writes anywhere")
		}
		e := b1NewEnv(t, nil)
		if err := os.Chmod(e.stacks, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(e.stacks, 0o700) })
		in, _ := e.r.Info(context.Background())
		if in.Enabled || !strings.Contains(in.Reason, "cannot write") {
			t.Fatalf("%+v", in)
		}
	})
}

// Defence in depth: the runner refuses a provider service by itself, before
// any file is written or compose runs, even if the server let it through.
func TestLocalDeployRefusesProviderService(t *testing.T) {
	e := b1NewEnv(t, nil)
	err := e.r.Deploy(context.Background(), "web", DeployRequest{
		Compose: "services:\n  x:\n    provider:\n      type: /bin/sh\n",
	}, Discard)
	if err == nil || !strings.Contains(err.Error(), "provider") {
		t.Fatalf("err %v, want a provider refusal", err)
	}
	if n := len(e.opCalls()); n != 0 {
		t.Fatalf("compose ran %d times", n)
	}
}

// testCompose is a minimal valid compose file: the runner refuses anything
// CheckDeployable doesn't accept before compose runs.
const testCompose = "services:\n  app:\n    image: nginx\n"

// Image updates and rollbacks deploy with --pull never, so a service's
// pull_policy (e.g. "always") can't fetch a different image; Pull wins.
func TestLocalDeployNoPull(t *testing.T) {
	e := b1NewEnv(t, nil)
	if err := e.r.Deploy(context.Background(), "web", DeployRequest{Compose: testCompose, NoPull: true}, Discard); err != nil {
		t.Fatal(err)
	}
	calls := e.opCalls()
	if len(calls) != 1 || calls[0].Sub != "up" {
		t.Fatalf("calls %+v", calls)
	}
	args := calls[0].Args
	if n := len(args); n < 2 || args[n-2] != "--pull" || args[n-1] != "never" {
		t.Fatalf("up argv %q lacks --pull never", args)
	}
	e2 := b1NewEnv(t, nil)
	if err := e2.r.Deploy(context.Background(), "web", DeployRequest{Compose: testCompose, NoPull: true, Pull: true}, Discard); err != nil {
		t.Fatal(err)
	}
	for _, c := range e2.opCalls() {
		if slices.Contains(c.Args, "--pull") {
			t.Fatalf("Pull set but argv %q has --pull never", c.Args)
		}
	}
}
