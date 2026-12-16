package selfupdate

// The orchestrator runs BoxShip's own updates on the server: the
// version check of its own image and the background download
// (download.go), the server update (server.go), agent updates (agent.go)
// and the collection of the updater helpers' results (collect.go).

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

// Config configures the orchestrator. Every field added after Phase A is
// optional (its zero value works).
type Config struct {
	Store    *store.Store
	Hosts    hosts.Registry
	Hub      *hosts.Hub // agent hosts (nil in tests without agents)
	Checker  *updates.Checker
	Jobs     *updates.Jobs
	Settings func() settings.Server
	// DataDir is the server's data folder (BOXSHIP_DATA_DIR); pre-update
	// database backups go to DataDir/backups.
	DataDir string
	// DockerHost is the server's engine address (BOXSHIP_DOCKER_HOST): only a
	// unix:// socket can be handed to the updater helper.
	DockerHost string
	Logger     *slog.Logger
	Now        func() time.Time // nil: time.Now

	// RegistryAuth returns the X-Registry-Auth value for pulling ref on
	// hostID ("" = anonymous). nil: anonymous pulls (BoxShip's own
	// image is public).
	RegistryAuth func(ctx context.Context, hostID, ref string) (string, error)
	// Version is the running server's version; "" means version.Version.
	Version string
	// SocketGID returns the group of the server's Docker socket (a path
	// inside the server's container); nil stats it.
	SocketGID func(path string) (int, error)
}

// Orchestrator runs server and agent self-updates.
type Orchestrator struct {
	cfg Config

	// agentHTTP is the agent API client of a connected agent (the Hub's;
	// tests replace it).
	agentHTTP func(hostID string) (*http.Client, bool)

	mu       sync.Mutex
	offer    *offer              // the newest BoxShip image found for the server
	attempts map[string]*attempt // background download failures, by digest

	dlMu     sync.Mutex    // one check or download at a time
	checking *checkRun     // the running Check; nil when none
	kick     chan struct{} // asks Collect to look again soon
}

// New returns the orchestrator; Collect starts its background work.
func New(c Config) *Orchestrator {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Settings == nil {
		c.Settings = settings.Defaults
	}
	if c.SocketGID == nil {
		c.SocketGID = statGID
	}
	o := &Orchestrator{cfg: c, attempts: map[string]*attempt{}, kick: make(chan struct{}, 1)}
	if c.Hub != nil {
		o.agentHTTP = c.Hub.AgentHTTP
	}
	if c.Checker != nil {
		c.Checker.OnResult(o.onCheckResult)
	}
	return o
}

// version is the running server's version.
func (o *Orchestrator) version() string {
	if o.cfg.Version != "" {
		return o.cfg.Version
	}
	return version.Version
}

// helperTimeout is the new container's health wait (Settings), within the
// helper's bounds, in whole seconds.
func (o *Orchestrator) helperTimeout() time.Duration {
	d := o.cfg.Settings().SelfUpdateHealth().Truncate(time.Second)
	return min(max(d, MinTimeout), MaxTimeout)
}

// statGID is the group ID of the file at path.
func statGID(path string) (int, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Gid) > 1<<31-1 {
		return 0, os.ErrInvalid
	}
	return int(st.Gid), nil
}

// lastJob returns the newest job of kind (on hostID when not "").
func (o *Orchestrator) lastJob(ctx context.Context, kind updates.JobKind, hostID string) *updates.Job {
	if o.cfg.Jobs == nil {
		return nil
	}
	var jobs []updates.Job
	var err error
	if hostID != "" {
		jobs, err = o.cfg.Jobs.HostJobs(ctx, hostID, 20)
	} else {
		jobs, err = o.cfg.Jobs.RecentJobs(ctx, 1, kind)
	}
	if err != nil {
		return nil
	}
	for _, j := range jobs {
		if j.Kind == kind {
			return &j
		}
	}
	return nil
}
