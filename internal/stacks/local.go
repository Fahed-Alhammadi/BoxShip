package stacks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// LocalConfig configures the local runner (the server for its own host,
// the agent for its host).
type LocalConfig struct {
	Dir        string // BOXSHIP_STACKS_DIR: absolute, clean; mounted at the same path on the host
	DockerHost string // BOXSHIP_DOCKER_HOST, passed to the CLI as DOCKER_HOST
	Docker     string // the docker CLI; "" = "docker" from PATH
	API        docker.API
	SelfID     string // the container BoxShip runs in, "" when not in one
	// SelfIDFunc, when set and SelfID is "", gives the container ID at the
	// time of the check (the agent learns it on each connect).
	SelfIDFunc func(context.Context) string
	Logger     *slog.Logger

	// TempDir holds the per-run DOCKER_CONFIG folders; "" = os.TempDir()
	// (the container's /tmp tmpfs).
	TempDir string
	// WaitDelay is how long a cancelled CLI gets between SIGTERM and
	// SIGKILL; 0 = 10 s.
	WaitDelay time.Duration
	// MaxProcs caps the compose processes running at once; 0 = 2.
	MaxProcs int
	// DefaultTimeout applies when a request has none; 0 = 15 min.
	DefaultTimeout time.Duration
}

// How long an Info answer is reused.
const (
	infoTTL         = 30 * time.Second
	infoTTLDisabled = 5 * time.Second
	infoTimeout     = 20 * time.Second // of the check itself
)

type local struct {
	cfg     LocalConfig
	dir     dir
	path    string // PATH for the CLI
	logger  *slog.Logger
	started time.Time

	mu   sync.Mutex
	busy map[string]bool

	procs chan struct{}

	infoMu sync.Mutex
	info   Info
	infoAt time.Time
}

// NewLocal returns the runner that writes stack files under c.Dir and runs
// the `docker compose` CLI. It removes the per-run registry login folders a
// crashed earlier process left behind.
func NewLocal(c LocalConfig) Runner {
	if c.Docker == "" {
		c.Docker = "docker"
	}
	if c.TempDir == "" {
		c.TempDir = os.TempDir()
	}
	if c.WaitDelay <= 0 {
		c.WaitDelay = 10 * time.Second
	}
	if c.MaxProcs <= 0 {
		c.MaxProcs = 2
	}
	if c.DefaultTimeout <= 0 {
		c.DefaultTimeout = 15 * time.Minute
	}
	if c.API == nil {
		c.API = docker.Unavailable(errors.New("no docker client"))
	}
	l := &local{
		cfg:     c,
		dir:     dir{path: c.Dir},
		path:    os.Getenv("PATH"),
		logger:  c.Logger,
		started: time.Now(),
		busy:    map[string]bool{},
		procs:   make(chan struct{}, c.MaxProcs),
	}
	if l.path == "" {
		l.path = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	if l.logger == nil {
		l.logger = slog.Default()
	}
	if n := sweepDockerConfigs(c.TempDir, l.started); n > 0 {
		l.logger.Info("removed leftover registry login folders of an earlier run", "count", n)
	}
	return l
}

// lock takes the stack's operation lock (one operation per stack).
func (l *local) lock(name string) (unlock func(), err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.busy[name] {
		return nil, ErrBusy
	}
	l.busy[name] = true
	return func() {
		l.mu.Lock()
		delete(l.busy, name)
		l.mu.Unlock()
	}, nil
}

// slot waits for one of the MaxProcs compose slots.
func (l *local) slot(ctx context.Context) (release func(), err error) {
	select {
	case l.procs <- struct{}{}:
		return func() { <-l.procs }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Info implements Runner. It is cached for 30 s (5 s while disabled).
func (l *local) Info(ctx context.Context) (Info, error) {
	l.infoMu.Lock()
	defer l.infoMu.Unlock()
	ttl := infoTTL
	if !l.info.Enabled {
		ttl = infoTTLDisabled
	}
	if !l.infoAt.IsZero() && time.Since(l.infoAt) < ttl {
		return l.info, nil
	}
	// The result is cached for everyone, so a caller going away must not
	// poison it: check detached from the request's cancellation.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), infoTimeout)
	defer cancel()
	l.info = l.check(cctx)
	l.infoAt = time.Now()
	return l.info, nil
}

// mountLine is the compose line that mounts the stacks folder.
func (l *local) mountLine() string {
	return fmt.Sprintf("- %s:%s", l.cfg.Dir, l.cfg.Dir)
}

func (l *local) check(ctx context.Context) Info {
	in := Info{Dir: l.cfg.Dir, StackHome: true}
	selfID := l.cfg.SelfID
	if selfID == "" && l.cfg.SelfIDFunc != nil {
		selfID = l.cfg.SelfIDFunc(ctx)
	}
	fix := fmt.Sprintf("add `%s` to the volumes of docker-compose.yaml (the same path on both sides) and run `docker compose up -d`", l.mountLine())
	fi, err := os.Stat(l.cfg.Dir)
	switch {
	case err != nil && selfID != "":
		in.Reason = fmt.Sprintf("The stacks folder %s is not mounted: %s.", l.cfg.Dir, fix)
		return in
	case err != nil:
		in.Reason = fmt.Sprintf("The stacks folder %s does not exist: create it.", l.cfg.Dir)
		return in
	case !fi.IsDir():
		in.Reason = fmt.Sprintf("The stacks folder %s is not a folder.", l.cfg.Dir)
		return in
	}
	if selfID != "" {
		if reason := l.checkMount(ctx, selfID, fix); reason != "" {
			in.Reason = reason
			return in
		}
	}
	if err := writable(l.cfg.Dir); err != nil {
		in.Reason = fmt.Sprintf("BoxShip cannot write to the stacks folder %s (it runs as user %d): restart its container so it can take the folder over, or give the folder to PUID:PGID on the host.", l.cfg.Dir, os.Getuid())
		return in
	}
	v, err := l.composeVersion(ctx)
	if err != nil {
		in.Reason = "docker compose is not available: " + err.Error()
		return in
	}
	in.Enabled, in.ComposeVersion = true, v
	return in
}

// checkMount checks that the stacks folder is a bind mount of the same
// path on the host (or inside one, such as /opt/boxship mounted as
// itself), so a compose file's relative paths mean the same to the engine.
func (l *local) checkMount(ctx context.Context, selfID, fix string) string {
	d, err := l.cfg.API.InspectContainer(ctx, selfID)
	if err != nil {
		return fmt.Sprintf("Cannot check the stacks folder mount: %v.", err)
	}
	var best *docker.MountPoint
	for i, m := range d.Summary.Mounts {
		if m.Destination == l.cfg.Dir || strings.HasPrefix(l.cfg.Dir, strings.TrimSuffix(m.Destination, "/")+"/") {
			if best == nil || len(m.Destination) > len(best.Destination) {
				best = &d.Summary.Mounts[i]
			}
		}
	}
	switch {
	case best == nil:
		return fmt.Sprintf("The stacks folder %s is not mounted: %s.", l.cfg.Dir, fix)
	case best.Type != "bind":
		return fmt.Sprintf("The stacks folder %s is a %s mount; it must be a folder of the host mounted at the same path: %s.", l.cfg.Dir, best.Type, fix)
	case best.Source != best.Destination:
		return fmt.Sprintf("The stacks folder %s is mounted from %s on the host; it must be the same path on both sides: change the line to `%s` and run `docker compose up -d`.", best.Destination, best.Source, fmt.Sprintf("- %s:%s", best.Destination, best.Destination))
	case !best.RW:
		return fmt.Sprintf("The stacks folder %s is mounted read-only: remove `:ro` from its line in docker-compose.yaml.", l.cfg.Dir)
	}
	return ""
}

func writable(d string) error {
	f, err := os.CreateTemp(d, ".boxship-write-check-")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

// composeVersion runs `docker compose version --short`.
func (l *local) composeVersion(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cfgDir, err := newDockerConfig(l.cfg.TempDir, nil)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(cfgDir)
	var lines []string
	err = cliRun{
		docker:    l.cfg.Docker,
		args:      []string{"compose", "version", "--short"},
		env:       cliEnv(l.path, cfgDir, l.cfg.DockerHost, ""),
		dir:       cfgDir,
		waitDelay: time.Second,
	}.run(ctx, LineWriterFunc(func(ln Line) error {
		if s := strings.TrimSpace(ln.Text); s != "" {
			lines = append(lines, s)
		}
		return nil
	}))
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return "", errors.New("the docker CLI is not installed")
	}
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", errors.New("no version in the answer")
	}
	return Truncate(strings.TrimPrefix(lines[len(lines)-1], "v"), 64), nil
}

// timeout is the request's timeout, defaulted and capped at MaxTimeout.
func (l *local) timeout(t time.Duration) time.Duration {
	switch {
	case t <= 0:
		return l.cfg.DefaultTimeout
	case t > MaxTimeout:
		return MaxTimeout
	}
	return t
}

// ready returns an *UnsupportedError when the host cannot run stacks.
func (l *local) ready(ctx context.Context) error {
	in, _ := l.Info(ctx)
	if !in.Enabled {
		return &UnsupportedError{in.Reason}
	}
	return nil
}

// Deploy implements Runner: write the files, [pull,] up.
func (l *local) Deploy(ctx context.Context, name string, r DeployRequest, out LineWriter) error {
	if !validate.StackName(name) {
		return errBadName
	}
	// Defence in depth: the server validated this file, but the runner (also
	// on agents) refuses anything compose could turn into code execution or a
	// file read (provider services, include, extends.file) by itself.
	if err := compose.CheckDeployable(r.Compose, r.Env); err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	unlock, err := l.lock(name)
	if err != nil {
		return err
	}
	defer unlock()
	if err := l.ready(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, l.timeout(r.Timeout))
	defer cancel()
	// For people looking at the host; compose itself never reads them
	// (cli.go says why).
	if err := l.dir.write(name, r.Compose, r.Env); err != nil {
		return err
	}
	subs := [][]string{{"up", "--detach", "--remove-orphans"}}
	if r.NoPull && !r.Pull {
		subs[0] = append(subs[0], "--pull", "never")
	}
	if r.Pull {
		subs = [][]string{{"pull"}, subs[0]}
	}
	return l.compose(ctx, name, &stackFiles{compose: r.Compose, env: r.Env}, r.Auths, subs, out)
}

// Act implements Runner: stop, start, restart or down on the project's
// containers, found by name. No file is read, so they also work once the
// stack's files are gone.
func (l *local) Act(ctx context.Context, name string, r ActRequest, out LineWriter) error {
	if !validate.StackName(name) {
		return errBadName
	}
	if !r.Action.Valid() {
		return fmt.Errorf("unknown stack action %q", r.Action)
	}
	unlock, err := l.lock(name)
	if err != nil {
		return err
	}
	defer unlock()
	if err := l.ready(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, l.timeout(r.Timeout))
	defer cancel()
	sub := []string{string(r.Action)}
	if r.Action == ActDown {
		sub = append(sub, "--remove-orphans")
		if r.Volumes {
			sub = append(sub, "--volumes")
		}
	}
	return l.compose(ctx, name, nil, nil, [][]string{sub}, out)
}

// RemoveFiles implements Runner.
func (l *local) RemoveFiles(_ context.Context, name string) ([]string, error) {
	if !validate.StackName(name) {
		return nil, errBadName
	}
	unlock, err := l.lock(name)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return l.dir.remove(name)
}

// stackFiles is a stack's compose.yaml and .env as the server sent them.
type stackFiles struct{ compose, env string }

// envFileName is the .env copy in the per-run folder.
const envFileName = "stack.env"

// compose runs each of subs in turn on stack name, with auths as the only
// registry logins in a per-run DOCKER_CONFIG that is removed afterwards,
// whatever happens. With files, compose gets the compose file on stdin and
// .env from the per-run folder; without, it finds the project by name. Its
// working directory is the per-run folder.
func (l *local) compose(ctx context.Context, name string, files *stackFiles, auths Auths, subs [][]string, out LineWriter) error {
	release, err := l.slot(ctx)
	if err != nil {
		return err
	}
	defer release()
	cfgDir, err := newDockerConfig(l.cfg.TempDir, auths)
	if err != nil {
		return err
	}
	defer os.RemoveAll(cfgDir)
	envFile := filepath.Join(cfgDir, envFileName)
	home := ""
	if files != nil {
		home = compose.EnvHome(files.env)
		if err := os.WriteFile(envFile, []byte(files.env), 0o600); err != nil {
			return fmt.Errorf("write the stack's .env: %w", err)
		}
	}
	// One relay for all runs: a writer that blocks delays the operation by
	// writerGrace at most, and out is written from one goroutine only.
	rl := newRelay(&safeWriter{w: out})
	defer rl.finish(writerGrace)
	for _, sub := range subs {
		run := cliRun{
			docker:    l.cfg.Docker,
			args:      nameArgs(name, sub...),
			env:       cliEnv(l.path, cfgDir, l.cfg.DockerHost, home),
			dir:       cfgDir,
			waitDelay: l.cfg.WaitDelay,
			relay:     rl,
		}
		if files != nil {
			run.args = stdinArgs(l.cfg.Dir, name, envFile, sub...)
			run.stdin = files.compose
		}
		start := time.Now()
		err := run.run(ctx, nil)
		exit := 0
		var ce *errCLI
		switch {
		case errors.As(err, &ce):
			exit = ce.exit
		case err != nil:
			exit = -1
		}
		l.logger.Info("docker compose", "stack", name, "command", sub[0], "duration", time.Since(start).Round(time.Millisecond).String(), "exit", exit)
		if err != nil {
			return describe(ctx, sub[0], err)
		}
	}
	return nil
}

// describe turns a run's error into the message the user sees.
func describe(ctx context.Context, sub string, err error) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("docker compose %s timed out and was stopped", sub)
	case errors.Is(ctx.Err(), context.Canceled):
		return fmt.Errorf("docker compose %s was cancelled", sub)
	}
	var ce *errCLI
	if errors.As(err, &ce) {
		msg := fmt.Sprintf("docker compose %s failed", sub)
		if ce.exit >= 0 {
			msg += fmt.Sprintf(" (exit status %d)", ce.exit)
		}
		if ce.last != "" {
			msg += ": " + ce.last
		}
		return errors.New(msg)
	}
	return fmt.Errorf("docker compose %s: %w", sub, err)
}
