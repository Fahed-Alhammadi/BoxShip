package updates

// The update and rollback engine (Milestone 6, area B2): container updates
// (apply_container.go), stack updates (apply_stack.go), update all
// (apply_all.go), manual rollbacks (rollback.go), the rollback pins
// (pin.go) and their retention sweep (sweep.go).
//
// Convention for every job method here and in selfupdate: the method owns
// the job's end. It calls j.Finish with the right status (done, failed,
// rolled-back) and also returns the error; the HTTP handler only starts the
// job, runs the method in a goroutine (context.WithoutCancel) and defers
// j.Finish(JobFailed, …) as a fallback, which is a no-op once finished.
//
// Statuses: "failed" means nothing was changed (or the change could not be
// undone, which the error says); "rolled-back" means the new image did not
// work and what ran before runs again (same container ID for a
// container).

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// UpdaterConfig configures the update engine.
type UpdaterConfig struct {
	Store    *store.Store
	Hosts    hosts.Registry
	Jobs     *Jobs
	Checker  *Checker
	Settings func() settings.Server
	Logger   *slog.Logger
	Now      func() time.Time // nil: time.Now

	// HealthPoll is the time between two looks at an updated container
	// (0 means 1 s). Tests shorten it.
	HealthPoll time.Duration
	// Ignore hides "update available" for (host, image reference, digest)
	// after a manual rollback. nil: the store's Ignore method (the check
	// store, area B1) when it has one; otherwise nothing is ignored.
	Ignore func(ctx context.Context, hostID, ref, digest string, by int64) error
	// SweepEvery is the time between two rollback sweeps (0 means 1 h).
	SweepEvery time.Duration
	// RecoverEvery is the time between two tries while an unfinished update
	// is left to recover (0 means 30 s).
	RecoverEvery time.Duration
}

// Updater updates and rolls back containers and stacks.
type Updater struct {
	cfg UpdaterConfig
	// results replaces the checker's Result (tests).
	results func(hostID, ref, imageID string) (Check, bool)
	// plans holds the plans of the running jobs (pin.go).
	plans planBook
	// recovery says whether anything may be left to recover (recover.go).
	recovery recoverState
}

// result is the checker's latest result for (host, ref, image ID).
func (u *Updater) result(hostID, ref, imageID string) (Check, bool) {
	if u.results != nil {
		return u.results(hostID, ref, imageID)
	}
	if u.cfg.Checker == nil {
		return Check{}, false
	}
	return u.cfg.Checker.Result(hostID, ref, imageID)
}

// NewUpdater returns the update engine; Run starts its rollback sweep.
func NewUpdater(c UpdaterConfig) *Updater {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Settings == nil {
		c.Settings = settings.Defaults
	}
	if c.HealthPoll <= 0 {
		c.HealthPoll = time.Second
	}
	if c.SweepEvery <= 0 {
		c.SweepEvery = time.Hour
	}
	if c.RecoverEvery <= 0 {
		c.RecoverEvery = recoverEvery
	}
	return &Updater{cfg: c}
}

// Run recovers unfinished updates (Recover), sweeps expired rollback images
// (Sweep) and trims the job history, at start and every hour until ctx
// ends. While something is left to recover (a host that is offline, busy or
// still stopping a container) it tries again every RecoverEvery.
func (u *Updater) Run(ctx context.Context) {
	hourly := time.NewTicker(u.cfg.SweepEvery)
	defer hourly.Stop()
	retry := time.NewTicker(u.cfg.RecoverEvery)
	defer retry.Stop()
	recoverNow := func() {
		if err := u.Recover(ctx); err != nil && ctx.Err() == nil {
			u.cfg.Logger.Warn("recover unfinished updates", "err", err)
		}
	}
	for {
		recoverNow()
		if err := u.Sweep(ctx); err != nil && ctx.Err() == nil {
			u.cfg.Logger.Warn("rollback sweep", "err", err)
		}
		if u.cfg.Jobs != nil {
			if err := u.cfg.Jobs.Prune(ctx); err != nil && ctx.Err() == nil {
				u.cfg.Logger.Warn("trim the update history", "err", err)
			}
		}
		for again := false; !again; {
			select {
			case <-ctx.Done():
				return
			case <-hourly.C:
				again = true
			case <-retry.C:
				if !u.recovery.isIdle() {
					recoverNow()
				}
			}
		}
	}
}

// ContainerRequest is one container update.
type ContainerRequest struct {
	HostID    string
	Container string // ID or name
	Digest    string // the digest the user confirmed
	Force     bool   // recreate even when other containers depend on it
	User      store.User
	// RegistryAuth returns the X-Registry-Auth value for pulling ref as
	// User on HostID ("" = anonymous).
	RegistryAuth func(ctx context.Context, ref string) (string, error)
}

// StackRequest is one stack update.
type StackRequest struct {
	HostID   string
	Stack    string
	Services map[string]string // service → digest; empty = every service with an update
	User     store.User
	// RegistryAuth as in ContainerRequest.
	RegistryAuth func(ctx context.Context, ref string) (string, error)
}

// RedeployFunc deploys a managed stack again, writing compose output to
// out. It must never pull, whatever the compose file's pull_policy says:
// the update has already put the exact images in place, and a pull would
// replace them (the server's redeployNoPull, under the stack lock).
//
// An error that is ErrDeployRefused says the deploy never started: no
// container was touched, and deploying again would be refused too.
type RedeployFunc func(ctx context.Context, out stacks.LineWriter) error

// ErrDeployRefused marks a RedeployFunc error (errors.Is).
var ErrDeployRefused = errors.New("the deploy was refused before it started")

// Refusals of the engine. The API maps them to status codes; the text is
// shown to the user.
var (
	// ErrProtected: BoxShip's own container (409).
	ErrProtected = errors.New("this is BoxShip's own container: update it in Settings → BoxShip updates")
	// ErrManagedStack: the container belongs to a BoxShip stack (409).
	ErrManagedStack = errors.New("this container belongs to a BoxShip stack: update the stack instead")
	// ErrNotCheckable: the container's image cannot be updated (409).
	ErrNotCheckable = errors.New("this image cannot be updated")
	// ErrDigestChanged: the digest is neither the last check's nor the
	// registry's current one (409).
	ErrDigestChanged = errors.New("the registry no longer offers this image: check again and confirm the new one")
	// ErrNoRollback: no previous image is kept (404).
	ErrNoRollback = errors.New("no previous image is kept for a rollback")
	// ErrImageGone: the kept previous image was removed (410).
	ErrImageGone = errors.New("the previous image is gone")
	// ErrNothingToUpdate: no selected service has an update (409).
	ErrNothingToUpdate = errors.New("no update is available")
	// ErrUnknownService: a requested stack service does not run (400).
	ErrUnknownService = errors.New("unknown service")
	// ErrHostOffline: the host is not reachable (503).
	ErrHostOffline = errors.New("the host is not reachable")
	// ErrChangedSinceUpdate: the container (or stack service) no longer
	// runs what the update installed, so a rollback would undo someone
	// else's change (409).
	ErrChangedSinceUpdate = errors.New("the container was changed since the update: forget the rollback")
	// ErrContainerBusy: another change of the container runs (409).
	ErrContainerBusy = errors.New("this container is being changed: try again when that ends")
)

// settings returns the current server settings.
func (u *Updater) settings() settings.Server { return u.cfg.Settings() }

// jobTimeout bounds the part of an update after its download (deploy
// time plus health wait), and a rollback, which downloads nothing.
func (u *Updater) jobTimeout() time.Duration {
	s := u.settings()
	return s.StackDeployTimeout() + s.UpdatesHealth()
}

// maxPull is the longest an update's downloads may take together. It is
// only a backstop: a large image on a slow link takes as long as it
// takes, and a download that stops moving ends after pullStall.
const maxPull = 12 * time.Hour

// pullStall ends a pull that sent no progress for this long (a variable
// for tests).
var pullStall = 10 * time.Minute

// updateTimeout bounds one update that downloads images: the downloads,
// then the deploy and the health wait.
func (u *Updater) updateTimeout() time.Duration { return maxPull + u.jobTimeout() }

// waitOptions are the health wait of an updated container.
func (u *Updater) waitOptions() docker.WaitOptions {
	s := u.settings()
	return docker.WaitOptions{Timeout: s.UpdatesHealth(), Stable: s.UpdatesStable(), Poll: u.cfg.HealthPoll}
}

// host resolves an online host.
func (u *Updater) host(ctx context.Context, hostID string) (hosts.Host, docker.API, error) {
	if u.cfg.Hosts == nil {
		return hosts.Host{}, nil, hosts.ErrUnknownHost
	}
	h, api, err := u.cfg.Hosts.Get(ctx, hostID)
	if err != nil {
		return h, nil, err
	}
	if h.Status != hosts.Online || api == nil {
		return h, nil, ErrHostOffline
	}
	return h, api, nil
}

// isProtected reports whether container id is one of BoxShip's own
// containers on h (or an updater/volume helper of it).
func isProtected(h hosts.Host, d docker.ContainerDetails) bool {
	if h.IsProtected(d.Summary.ID) || (h.SelfContainerID != "" && h.SelfContainerID == d.Summary.ID) {
		return true
	}
	return d.Summary.Labels[docker.HelperLabel] != ""
}

// ownProject reports whether compose project p is the project of one of
// h's protected containers.
func ownProject(h hosts.Host, list []docker.ContainerSummary, p string) bool {
	if p == "" {
		return false
	}
	for _, c := range list {
		if c.ComposeProject == p && (h.IsProtected(c.ID) || (h.SelfContainerID != "" && c.ID == h.SelfContainerID)) {
			return true
		}
	}
	return false
}

// managedStack reports whether project is a BoxShip stack on hostID.
func (u *Updater) managedStack(ctx context.Context, hostID, project string) (bool, error) {
	if project == "" || u.cfg.Store == nil {
		return false, nil
	}
	_, err := u.cfg.Store.StackByName(ctx, hostID, project)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// finish ends j with status and err and returns err.
func (u *Updater) finish(j *JobHandle, status JobStatus, err error) error {
	defer u.dropPlan(j)
	if err != nil && status == JobDone {
		status = JobFailed
	}
	if err != nil {
		j.Log(LevelError, "%s", err)
	}
	left := u.leftOpen(j)
	j.Finish(status, err)
	if left {
		u.recovery.poke() // only now: recovery reads ended jobs
	}
	return err
}

// ignore hides the update to digest for (host, ref) after a rollback.
func (u *Updater) ignore(ctx context.Context, j *JobHandle, hostID, ref, digest string, by int64) {
	fn := u.cfg.Ignore
	if fn == nil {
		if ig, ok := any(u.cfg.Store).(interface {
			Ignore(ctx context.Context, hostID, ref, digest string, by int64) error
		}); ok && u.cfg.Store != nil {
			fn = ig.Ignore
		}
	}
	if fn == nil || digest == "" {
		return
	}
	if err := fn(ctx, hostID, ref, digest, by); err != nil {
		j.Log(LevelWarn, "Could not hide the update to %s: %v", shortDigest(digest), err)
		return
	}
	j.Log(LevelInfo, "The update to %s is hidden for %s (Show again undoes it)", shortDigest(digest), ref)
}

// refreshChecks asks the checker to check the host again after a job
// changed what runs there (best effort: at most once a minute).
func (u *Updater) refreshChecks(hostID string) {
	if u.cfg.Checker == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if u.cfg.Checker.refreshLater(hostID) {
			return // the check that runs now looks again at its end
		}
		err := u.cfg.Checker.CheckHost(ctx, hostID)
		if errors.Is(err, ErrTooSoon) {
			// A Check now usually came just before the update: the host
			// check is limited to once a minute, so refresh each image the
			// host uses one by one (CheckRef is not limited). This gives the
			// new image ID its row and the "Roll back" offer at once.
			err = nil
			seen := map[string]bool{}
			for _, c := range u.cfg.Checker.Checks(hostID) {
				if seen[c.ImageRef] {
					continue
				}
				seen[c.ImageRef] = true
				if _, rerr := u.cfg.Checker.CheckRef(ctx, hostID, c.ImageRef); rerr != nil && err == nil {
					err = rerr
				}
			}
		}
		if err != nil && !errors.Is(err, ErrNotBuilt) {
			u.cfg.Logger.Debug("check after update", "host", hostID, "err", err)
		}
	}()
}

// shortDigest is "sha256:" and the first 12 hex digits.
func shortDigest(d string) string {
	if len(d) > 19 {
		return d[:19]
	}
	return d
}

// jobUser is the ID of the user who started j.
func jobUser(j *JobHandle) int64 { return j.Snapshot().StartedBy }
