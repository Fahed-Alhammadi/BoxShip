// Package server implements the BoxShip HTTP API.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/mail"
	"github.com/fahed-alhammadi/boxship/internal/metrics"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/selfupdate"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

// maxConcurrentLogins caps simultaneous password verifications (argon2id is
// memory hungry).
const maxConcurrentLogins = 4

// maxConcurrentAccountChecks caps password checks on the account routes
// (signed-in users: change password, two-factor, delete account). A pool of
// its own, so anonymous sign-in traffic cannot starve signed-in users.
const maxConcurrentAccountChecks = 2

// verifyWait is how long a sign-in waits for a verification slot before it
// is refused with 503. A variable so tests can shorten it.
var verifyWait = 5 * time.Second

// Deps are the server's dependencies.
type Deps struct {
	Cfg      config.Config
	Store    *store.Store
	Sessions *auth.Sessions
	Limiter  *auth.LoginLimiter
	Hosts    hosts.Registry
	UI       http.Handler // serves non-/api paths; nil means 404
	Logger   *slog.Logger
	// Settings are the DB-backed server settings. nil: loaded from Store
	// (or defaults in memory when that fails).
	Settings *settings.Service
	// RegistryAuth returns the X-Registry-Auth value for pulling ref on a
	// host. nil (Milestone 2) means anonymous pulls.
	RegistryAuth RegistryAuthFunc

	// Milestone 3.

	// Secrets seals values at rest (TOTP secrets); nil in tests that do
	// not need it.
	Secrets *secret.Box
	// Hub holds the agent hosts and their tunnel sessions; nil in tests
	// that do not need agents (agent routes then answer 503).
	Hub *hosts.Hub
	// LocalHost is the local host's registry, renamed together with its
	// hosts row; nil in tests.
	LocalHost *hosts.Local
	// Now is the clock for join-token expiry and similar; nil means time.Now.
	Now func() time.Time

	// Milestone 4.

	// LocalStacks runs stacks on the local host (stacks.NewLocal); nil
	// means stacks are unavailable there (see stackRunner).
	LocalStacks stacks.Runner
	// RemoteStacks builds the stacks runner of a connected agent from its
	// agent HTTP client; nil means stacks.NewRemote. Tests replace it.
	RemoteStacks func(*http.Client) stacks.Runner

	// Milestone 5.

	// LocalProbe reads the local host's counters (hostprobe.NewLocal); nil
	// means host metrics are unavailable there (see hostProbe).
	LocalProbe hostprobe.Probe
	// RemoteProbe builds the probe of a connected agent from its agent HTTP
	// client; nil means hostprobe.NewRemote. Tests replace it.
	RemoteProbe func(*http.Client) hostprobe.Probe
	// Metrics is the metrics collector (history and live hub); nil in
	// tests that do not need it (metrics routes then answer without data).
	Metrics *metrics.Collector

	// Milestone 6. Each is nil in tests that do not need it (the routes
	// then answer 503).

	// Updates is the background digest checker.
	Updates *updates.Checker
	// Updater runs container and stack updates and rollbacks.
	Updater *updates.Updater
	// Jobs is the registry of update jobs.
	Jobs *updates.Jobs
	// SelfUpdate updates BoxShip itself (server and agents).
	SelfUpdate *selfupdate.Orchestrator

	// Email (1.5).

	// Mail sends BoxShip's emails through the relay in Settings → Email;
	// nil means the real SMTP sender. Tests use a fake.
	Mail mail.Sender
	// Background is the lifetime of the server's own loops (the offline
	// host watch, the engine event readers) and of the live streams; nil
	// means no loop is started (tests drive them by hand).
	Background context.Context
}

// now is the server's clock.
func (s *server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// RegistryAuthFunc resolves registry credentials for an image pull: the
// base64 X-Registry-Auth header value, or "" for anonymous.
type RegistryAuthFunc func(ctx context.Context, hostID, ref string) (string, error)

type server struct {
	Deps
	verifySem     chan struct{}   // sign-in password checks
	accountSem    chan struct{}   // account-route password checks (account.go)
	loginAttempts *attemptLimiter // sign-in attempts per client group (attempts.go)
	consoleSem    chan struct{}   // open consoles, at most maxConsoles (exec.go)
	live          *liveHub        // live events for open pages (live_updates.go)
	engines       *engineWatch    // the hosts' status and Docker events (engine_watch.go)

	consoleMu      sync.Mutex
	consolesByUser map[int64]int // open consoles per user, at most maxConsolesPerUser

	diskMu    sync.Mutex
	diskCache map[string]diskUsageEntry // per host, see host_handlers.go
	diskGen   map[string]uint64         // per host: raised when the disk use changed

	// formMu makes "compare with the stored values, then save" one step for
	// the forms that send a base (form_base.go).
	formMu sync.Mutex

	proxyWarn proxyWarner // middleware.go: X-Forwarded-For from untrusted peers

	// pending holds this server's sign-ins waiting for their second step
	// (login_2fa.go).
	pending *auth.Pending

	// Milestone 4 per-area state. Each type is declared (and its fields
	// added) in its area's own file; the zero value must be ready to use
	// (initialise lazily, e.g. with sync.Once or a mutex-guarded nil check).
	stackState    stackState    // stacks_service.go (B2): per-stack operation locks, …
	registryState registryState // registry_auth.go (B3): "credential unusable" log-once set, …
	templateState templateState // routes_templates.go (B4): the template catalogue and its cache, …

	// Milestone 5 per-area state, same rules.
	metricsState     metricsState     // metrics_handlers.go (B1)
	gpuState         gpuState         // gpu.go (B3): the per-host GPU info cache, …
	gpuReadingsState gpuReadingsState // gpu_readings.go: the per-host GPU readings cache

	// Email (1.5), same rules.
	emailState emailState // email.go: the cached settings and the background mail work
	hostWatch  hostWatch  // email_notify.go: since when each agent host is offline

	// Passkeys (1.5), same rules.
	passkeyState passkeyState // passkeys.go: sign-ins and registrations waiting for the authenticator
}

// publicPaths are the /api paths served without a session. Each checks
// its own credentials: login (password), the second sign-in step (pending
// challenge), the agent endpoint (join token or pinned key), the
// forgotten-password pair (a user name to mail a link to; the emailed token)
// and the passkey sign-in pair (a challenge; the authenticator's signature).
var publicPaths = []string{"/api/health", "/api/auth/login", "/api/auth/login/2fa", "/api/agent/connect",
	"/api/auth/forgot", "/api/auth/reset", "/api/auth/passkey/begin", "/api/auth/passkey/finish"}

// publicReadPaths are served without a session for GET and HEAD only:
// /auth/options tells the login page whether to offer "Forgot password?"
// and passkeys.
var publicReadPaths = []string{"/api/auth/options"}

// New builds the HTTP handler.
func New(d Deps) http.Handler {
	_, h := newServer(d)
	return h
}

// newServer builds the server and its HTTP handler (tests reach the
// server's helpers through the first result).
func newServer(d Deps) (*server, http.Handler) {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Settings == nil {
		svc, err := settings.New(context.Background(), d.Store, nil)
		if err != nil {
			d.Logger.Error("load server settings, using defaults", "err", err)
			svc, _ = settings.New(context.Background(), nil, nil)
		}
		d.Settings = svc
	}
	// Session length and login limits follow the settings unless the caller
	// wired them already.
	if d.Sessions != nil && d.Sessions.TTL == nil {
		d.Sessions.TTL = func() time.Duration { return d.Settings.Get().SessionTTL() }
	}
	if d.Sessions != nil && d.Sessions.MaxAge == nil {
		d.Sessions.MaxAge = func() time.Duration { return d.Settings.Get().SessionMaxAge() }
	}
	if d.Limiter != nil && d.Limiter.Limits == nil && d.Limiter.Max == 0 && d.Limiter.Window == 0 {
		d.Limiter.Limits = func() (int, time.Duration) {
			v := d.Settings.Get()
			return v.LoginMaxFailures, v.LoginWindow()
		}
	}
	s := &server{
		Deps:          d,
		verifySem:     make(chan struct{}, maxConcurrentLogins),
		accountSem:    make(chan struct{}, maxConcurrentAccountChecks),
		loginAttempts: newAttemptLimiter(loginAttemptBurst, loginAttemptInterval, loginAttemptClients),
		consoleSem:    make(chan struct{}, maxConsoles),
		pending:       &auth.Pending{Now: d.Now}, // nil Now: time.Now
	}
	s.loginAttempts.now = s.now
	s.live = newLiveHub()
	s.engines = newEngineWatch()
	s.live.onCount = s.engines.poke
	if d.Hub != nil {
		d.Hub.OnChange(s.engines.poke)
	}
	if d.Updates != nil {
		// Automatic updates follow the schedule only: Check now only checks.
		d.Updates.OnScheduledResult(s.onChecksForAuto)
	}
	s.watchUpdates()
	if d.Background != nil && d.Hub != nil {
		go s.watchHosts(d.Background)
	}
	if d.Background != nil && d.Hosts != nil {
		go s.watchEngines(d.Background)
	}

	r := chi.NewRouter()
	r.Use(securityHeaders)
	r.Route("/api", func(api chi.Router) {
		// The session middleware wraps the whole subrouter, including chi's
		// 404/405 handlers, so unauthenticated callers cannot probe which
		// routes exist. Only publicPaths skip it.
		api.Use(noStoreAnswers)
		api.Use(s.warnUntrustedProxy)
		api.Use(s.requireSessionExcept(publicPaths, publicReadPaths))
		api.Use(s.announceChanges) // live_routes.go
		api.NotFound(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusNotFound, "not found")
		})
		api.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		})
		api.Get("/health", s.handleHealth)
		api.Post("/auth/login", s.handleLogin)
		api.Post("/auth/logout", s.handleLogout)
		api.Get("/auth/me", s.handleMe)
		s.settingsRoutes(api)
		s.emailRoutes(api)         // email.go: /settings/email… (admin)
		s.passwordResetRoutes(api) // password_reset.go: /auth/options, /auth/forgot, /auth/reset (public)
		s.passkeyRoutes(api)       // passkeys.go: /auth/passkey/… (public), /account/passkeys…
		// Milestone 3 areas, each from its own file.
		s.agentRoutes(api)     // agent_connect.go: GET /agent/connect (public, own auth)
		s.hostAdminRoutes(api) // routes_hosts_admin.go: add, rename, re-pair, remove, access (admin)
		s.userRoutes(api)      // routes_users.go: /users… (admin)
		s.teamRoutes(api)      // routes_users.go: /teams… (admin)
		s.accountRoutes(api)   // routes_account.go: /account…, POST /auth/login/2fa (public)
		// Milestone 4 areas, each from its own file.
		s.registryRoutes(api) // routes_registries.go: /registries… (list for everyone, changes admin)
		s.templateRoutes(api) // routes_templates.go: /templates…, /hosts/{hostID}/templates/{id}/stack
		// Milestone 5 areas, each from its own file.
		if s.Hosts != nil {
			// Each area registers its routes from its own file.
			s.hostRoutes(api)          // host_handlers.go: hosts, overview, disk usage
			s.containerRoutes(api)     // container_handlers.go: list, actions, remove, logs
			s.containerLiveRoutes(api) // routes_containers_live.go: detail, top, rename, console, stats
			s.containerFormRoutes(api) // routes_containers_form.go: create, spec, recreate
			s.imageRoutes(api)         // routes_images.go
			s.networkRoutes(api)       // routes_networks.go
			s.volumeRoutes(api)        // routes_volumes.go
			s.eventRoutes(api)         // routes_events.go
			s.stackRoutes(api)         // routes_stacks.go: stacks, external stacks, adopt (Milestone 4)
			s.metricsRoutes(api)       // routes_metrics.go (B1): summary, history, live, delete (Milestone 5)
			s.gpuRoutes(api)           // routes_gpu.go (B3): /hosts/{hostID}/gpus (Milestone 5)
			s.updateRoutes(api)        // routes_updates.go: image updates, BoxShip updates, the live stream
		}
	})
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if s.UI == nil {
			http.NotFound(w, req)
			return
		}
		s.UI.ServeHTTP(w, req)
	})
	return s, r
}

// handleHealth is GET /api/health (public): {status: ok}, plus the version
// for a signed-in caller only (the restart screen after an update compares
// it), so the version is not told to anyone who can reach the port.
func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	body := map[string]string{"status": "ok"}
	if c, err := r.Cookie(sessionCookieName); err == nil && s.Sessions != nil && s.Sessions.Active(r.Context(), c.Value) {
		body["version"] = version.Version
	}
	writeJSON(w, http.StatusOK, body)
}

// settings returns the current server settings.
func (s *server) settings() settings.Server { return s.Settings.Get() }
