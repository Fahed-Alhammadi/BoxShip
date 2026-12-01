package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Agent is one agent process: it keeps a tunnel to the server open,
// reconnecting with backoff, and serves the server's streams.
type Agent struct {
	Config
	// Docker is the local engine, used for the agent's own container ID,
	// the host name and removing leftover volume helpers. Docker streams
	// from the server do not use it: they are piped to DockerHost as bytes.
	Docker docker.API
	Logger *slog.Logger
	// Level is set from the server's welcome (the agent has no log-level
	// env); nil means the level is not changed.
	Level *slog.LevelVar
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// StatusPath is the health-check status file; "" writes none.
	StatusPath string
	// HTTPClient dials the server; nil means Config.NewHTTPClient().
	HTTPClient *http.Client
	Tuning     tunnel.Tuning
	// Root is the file system SelfContainerID reads proc/self/mountinfo
	// from; nil means os.DirFS("/").
	Root fs.FS
	// Stacks runs the server's stack operations (/agent/v1/stacks/…); nil
	// means the local runner on StacksDir and DockerHost.
	Stacks stacks.Runner
	// NoStacks serves no stacks API, like an agent older than 0.4 (tests).
	NoStacks bool
	// HostProbe reads this host for the server's dashboards
	// (/agent/v1/host/…); nil means hostprobe.NewLocal on /host/proc with
	// the container's own /proc as the fallback.
	HostProbe hostprobe.Probe
	// NoHostProbe serves no host API, like an agent older than 0.5 (tests).
	NoHostProbe bool

	// sleep waits between attempts; tests replace it.
	sleep   func(ctx context.Context, d time.Duration) error
	backoff Backoff

	connected atomic.Bool
	hostID    atomic.Pointer[string]
	selfID    atomic.Pointer[string]  // the agent's own container, learned on each connect
	engines   atomic.Pointer[connSet] // the current session's engine connections
}

// errFatal marks errors no retry can fix (a broken key file, for example).
type errFatal struct{ err error }

func (e errFatal) Error() string { return e.err.Error() }
func (e errFatal) Unwrap() error { return e.err }

func (a *Agent) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Run connects to the server and serves it until ctx ends (then it returns
// nil). It returns an error only for problems a retry cannot fix: the agent
// was never enrolled and has no join token, or its key or state files are
// unusable.
func (a *Agent) Run(ctx context.Context) error {
	if a.Logger == nil {
		a.Logger = slog.Default()
	}
	if a.sleep == nil {
		a.sleep = sleepCtx
	}
	if a.Root == nil {
		a.Root = os.DirFS("/")
	}
	if a.Docker == nil {
		a.Docker = docker.Unavailable(errors.New("no docker client"))
	}
	network, addr, err := DockerAddr(a.DockerHost)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	st, err := LoadState(a.DataDir)
	if err != nil {
		return err
	}
	if _, err := Decide(a.JoinToken, st); err != nil {
		return err
	}
	if a.HTTPClient == nil {
		if a.HTTPClient, err = a.NewHTTPClient(); err != nil {
			return err
		}
	}
	// Whatever client is used, a redirect is never followed (it would hand
	// the join token and a signature to another address).
	hc := *a.HTTPClient
	hc.CheckRedirect = noRedirects
	a.HTTPClient = &hc

	started := a.now()
	var stacksAPI http.Handler
	var features []string
	if !a.NoStacks {
		if a.Stacks == nil {
			// Built once: it also removes registry login folders a crash
			// left in /tmp.
			a.Stacks = stacks.NewLocal(stacks.LocalConfig{
				Dir: a.StacksDir, DockerHost: a.DockerHost, API: a.Docker, Logger: a.Logger,
				SelfIDFunc: a.currentSelfID,
			})
		}
		stacksAPI = stacks.Handler(a.Stacks)
		features = append(features, stacks.FeatureStacks)
	}
	var hostAPI http.Handler
	if !a.NoHostProbe {
		if a.HostProbe == nil {
			a.HostProbe = hostprobe.NewLocal(hostprobe.LocalConfig{
				HostProc: hostprobe.HostProcPath, OwnProc: hostprobe.OwnProcPath,
			})
		}
		hostAPI = hostprobe.Handler(a.HostProbe)
		features = append(features, hostprobe.FeatureHost)
	}
	info := newInfoState(started, features)
	handleAPI, shutdownAPI := tunnel.ServeHTTP(apiHandler(info, stacksAPI, hostAPI))
	// Docker streams are handled per session (newSessionHandlers), so the
	// engine connections of a session are closed when it ends.
	newSessionHandlers := func() (map[tunnel.Kind]func(net.Conn), func()) {
		engines := newConnSet()
		a.engines.Store(engines)
		return map[tunnel.Kind]func(net.Conn){
			tunnel.KindDocker: dockerPipe(network, addr, a.Logger, engines),
			tunnel.KindAgent:  handleAPI,
		}, engines.closeAll
	}

	var wg sync.WaitGroup
	bg, stopBG := context.WithCancel(ctx)
	defer func() {
		stopBG()
		wg.Wait()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = shutdownAPI(sctx)
	}()
	wg.Go(func() { a.removeLeftoverHelpers(bg, started) })
	if a.StatusPath != "" {
		wg.Go(func() { a.statusLoop(bg) })
	}

	a.Logger.Info("boxship agent starting", "server", a.ServerURL.String(), "dockerHost", a.DockerHost)
	for {
		var sessionStart time.Time
		err := a.connectOnce(ctx, &st, newSessionHandlers, info, &sessionStart)
		if ctx.Err() != nil {
			return nil
		}
		var fe errFatal
		if errors.As(err, &fe) {
			return fe.err
		}
		if !sessionStart.IsZero() && a.now().Sub(sessionStart) >= stableSession {
			a.backoff.Reset()
		}
		kind, code := classify(err)
		delay := kind.slowDelay()
		if delay == 0 {
			delay = a.backoff.Next()
		}
		a.logRetry(kind, code, err, delay, st == nil || a.enrolling(st))
		if a.sleep(ctx, delay) != nil {
			return nil
		}
	}
}

// enrolling reports whether the next connect sends the join token.
func (a *Agent) enrolling(st *State) bool {
	d, err := Decide(a.JoinToken, st)
	return err == nil && d == Enrol
}

// connectOnce dials, handshakes and serves one session. sessionStart is set
// once the server accepted the agent.
func (a *Agent) connectOnce(ctx context.Context, st **State, newHandlers func() (map[tunnel.Kind]func(net.Conn), func()), info *infoState, sessionStart *time.Time) error {
	creds, err := loadCredentials(a.DataDir, a.JoinToken, *st)
	if err != nil {
		return errFatal{err}
	}
	hostname, selfID := a.identity(ctx)
	info.set(hostname, selfID)
	a.selfID.Store(&selfID)
	sess, wel, err := tunnel.DialAgent(ctx, tunnel.AgentConfig{
		URL:        a.ServerURL.String(),
		Key:        creds.key,
		JoinToken:  creds.joinToken,
		Hello:      tunnel.Hello{Hostname: hostname, SelfContainerID: selfID},
		HTTPClient: a.HTTPClient,
		Tuning:     a.Tuning,
		Logger:     a.Logger,
	})
	if err != nil {
		return redirectHint(err)
	}
	*sessionStart = a.now()
	if creds.joinToken != "" {
		ns, err := commitEnrolment(a.DataDir, creds, wel.HostID, a.now())
		if err != nil {
			// The token is spent: without the state a restart could not
			// reconnect. Say so loudly but keep this session.
			a.Logger.Error("enrolled, but saving the enrolment failed; the agent will need a new join token after a restart", "err", err)
		} else {
			*st = ns
			a.Logger.Info("enrolled with the server; BOXSHIP_JOIN_TOKEN is no longer needed and can be removed from .env", "hostId", wel.HostID)
		}
	}
	if a.Level != nil && wel.LogLevel != "" {
		var l slog.Level
		if err := l.UnmarshalText([]byte(wel.LogLevel)); err == nil {
			a.Level.Set(l)
		}
	}
	a.hostID.Store(&wel.HostID)
	a.connected.Store(true)
	defer a.connected.Store(false)
	a.Logger.Info("connected to BoxShip", "host", wel.HostName, "hostId", wel.HostID, "server", a.ServerURL.Host)
	if wel.Warning != "" {
		a.Logger.Warn("version difference with the server", "warning", wel.Warning)
	}
	handlers, closeEngines := newHandlers()
	// Serve does not wait for its handlers: close this session's engine
	// connections so no pipe (and no engine attach) outlives the session.
	defer closeEngines()
	return sess.Serve(ctx, handlers)
}

// identity is the host name and the agent's own container ID, from the
// local engine. The engine's name is the Docker host's name, which says
// more than the container's own host name (a random ID); os.Hostname is
// the fallback. Values the server would refuse are left empty.
func (a *Agent) identity(ctx context.Context) (hostname, selfID string) {
	ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if hi, err := a.Docker.Info(ictx); err == nil && validate.AgentHostname(hi.Name) {
		hostname = hi.Name
	} else if h, err := os.Hostname(); err == nil && validate.AgentHostname(h) {
		hostname = h
	}
	selfID = docker.SelfContainerID(ictx, a.Root, a.Docker)
	if !validate.SelfContainerID(selfID) {
		selfID = ""
	}
	return hostname, selfID
}

// currentSelfID is the agent's container ID from the last connect ("" when
// not in a container), for the stacks mount check.
func (a *Agent) currentSelfID(context.Context) string {
	if id := a.selfID.Load(); id != nil {
		return *id
	}
	return ""
}

// removeLeftoverHelpers removes volume-browser helpers a previous run (of
// the server, through this agent) left behind, like the server does at
// start for its own engine.
func (a *Agent) removeLeftoverHelpers(ctx context.Context, started time.Time) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	n, err := docker.RemoveLeftoverHelpers(ctx, a.Docker, started)
	if n > 0 {
		a.Logger.Info("removed leftover volume helper containers", "count", n)
	}
	if err != nil && ctx.Err() == nil {
		a.Logger.Debug("remove leftover volume helper containers", "err", err)
	}
}

// statusLoop writes the health-check status file now and every 15 s, and
// removes it when the agent stops.
func (a *Agent) statusLoop(ctx context.Context) {
	write := func() {
		s := Status{PID: os.Getpid(), UpdatedAt: a.now().UTC(), Connected: a.connected.Load()}
		if h := a.hostID.Load(); h != nil {
			s.HostID = *h
		}
		if err := writeStatus(a.StatusPath, s); err != nil {
			a.Logger.Warn("write health status", "err", err)
		}
	}
	write()
	t := time.NewTicker(statusEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = os.Remove(a.StatusPath)
			return
		case <-t.C:
			write()
		}
	}
}

// logRetry explains why the agent is not connected and when it retries.
// It never logs the join token or the key.
func (a *Agent) logRetry(kind retryKind, code tunnel.CloseCode, err error, delay time.Duration, enrolling bool) {
	args := []any{"code", int(code), "err", err.Error(), "retryIn", delay.Round(time.Millisecond).String()}
	switch kind {
	case retryRemoved:
		a.Logger.Error("this host was removed from BoxShip: add it again and put the new join token in BOXSHIP_JOIN_TOKEN, or remove this agent", args...)
	case retryRepaired:
		a.Logger.Error("a new join token was issued for this host (Re-pair): put it in BOXSHIP_JOIN_TOKEN and restart the agent", args...)
	case retryAuth:
		if enrolling {
			a.Logger.Error("join token rejected (wrong, expired or already used): create a new one in BoxShip and put it in BOXSHIP_JOIN_TOKEN", args...)
		} else {
			a.Logger.Error("the server did not accept this agent's key: Re-pair the host in BoxShip and put the new join token in BOXSHIP_JOIN_TOKEN", args...)
		}
	case retryVersion:
		a.Logger.Error("the server refused this agent's version: update the agent and the server to the same major version", args...)
	default:
		if code != 0 {
			a.Logger.Warn("disconnected from the server", args...)
		} else {
			a.Logger.Warn("not connected to the server", args...)
		}
	}
}
