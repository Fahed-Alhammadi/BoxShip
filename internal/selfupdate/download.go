package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Version source (Decision 20): the digest check of BoxShip's own
// image reference, the same check as every other image (through the
// engine for ghcr.io; Docker Hub images through the checker's HEAD). When
// the registry's digest differs, the new image is pulled by digest in the
// background (Settings, default on; a pull by digest never moves the local
// tag) and its version label is read. No GitHub API, no other endpoint.

// checkTimeout bounds one Check (registry answer and download).
const checkTimeout = 15 * time.Minute

// offer is the newest BoxShip image found for the server's tag.
type offer struct {
	ref        string // the server's tag (normalised)
	current    string // the image ID the server ran when it was found
	digest     string // the registry's digest for the tag
	imageID    string // when downloaded
	version    string // its version label; "unknown" until downloaded
	source     string // its source label (when downloaded)
	downloaded bool
	offered    bool // newer than the running version (or not known yet)
}

// available is the offer as the API shows it.
func (f *offer) available() *AvailableVersion {
	return &AvailableVersion{
		Version: f.version, Digest: f.digest, Downloaded: f.downloaded, ImageID: f.imageID,
		ChangelogURL: changelogURL(f.source, f.version),
	}
}

// offerFor returns the offer that applies to the server as it runs now,
// or nil.
func (o *Orchestrator) offerFor(si selfInfo) *offer {
	o.mu.Lock()
	defer o.mu.Unlock()
	f := o.offer
	if f == nil || si.ref == nil || f.ref != si.ref.String() || f.current != si.imageID || !f.offered ||
		f.digest == si.digest {
		return nil
	}
	cp := *f
	return &cp
}

// onCheckResult receives the checker's results; for the local host it
// picks up the result of the server's own image.
func (o *Orchestrator) onCheckResult(hostID string, checks []updates.Check) {
	if hostID != hosts.LocalID {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
		defer cancel()
		si := o.self(ctx)
		if si.ref == nil || si.digest == "" {
			return
		}
		for _, c := range checks {
			if c.ImageRef != si.ref.String() || c.ImageID != si.imageID {
				continue
			}
			switch {
			case c.Status == updates.StatusCurrent:
				o.consider(ctx, si, si.digest, nil)
			case c.Status.HasUpdate() && validate.Digest(c.RemoteDigest):
				o.consider(ctx, si, c.RemoteDigest, nil)
			}
		}
	}()
}

// Check checks BoxShip's own image now (and downloads a newer one
// when that setting is on). A Check that runs already is waited for.
func (o *Orchestrator) Check(ctx context.Context) error {
	run, owner := o.beginCheck()
	if !owner {
		select {
		case <-run.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return o.runCheck(ctx, run)
}

// checkRun is one running Check. answered closes when the registry's
// answer is recorded (before any download) or the check failed; done
// closes when the whole check, download included, ended.
type checkRun struct {
	answered, done chan struct{}
	once           sync.Once
	err            error // why there is no answer; set before answered closes
}

// answer records the outcome of the question "is there a newer image?".
func (r *checkRun) answer(err error) {
	r.once.Do(func() {
		r.err = err
		close(r.answered)
	})
}

// Answered closes once the registry's answer is in Status, or the check failed.
func (r *checkRun) Answered() <-chan struct{} { return r.answered }

// Err is why the check gave no answer; valid after Answered closed.
func (r *checkRun) Err() error { return r.err }

// beginCheck registers a new check, or returns the one already running.
func (o *Orchestrator) beginCheck() (run *checkRun, owner bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.checking != nil {
		return o.checking, false
	}
	o.checking = &checkRun{answered: make(chan struct{}), done: make(chan struct{})}
	return o.checking, true
}

// StartCheck starts a check in the background (or joins the running one)
// and returns at once. The caller waits on Answered for the registry's
// answer; a download of the new image goes on after it. ctx bounds the
// whole check, so it must outlive the request that asked.
func (o *Orchestrator) StartCheck(ctx context.Context, finished func(error)) *checkRun {
	run, owner := o.beginCheck()
	if owner {
		go func() {
			err := o.runCheck(ctx, run)
			if finished != nil {
				finished(err)
			}
		}()
	}
	return run
}

func (o *Orchestrator) runCheck(ctx context.Context, run *checkRun) (err error) {
	defer func() {
		run.answer(err)
		o.mu.Lock()
		o.checking = nil
		o.mu.Unlock()
		close(run.done)
	}()

	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	si := o.self(ctx)
	if si.ref == nil || si.digest == "" || si.api == nil {
		if si.reason != "" {
			return errors.New(si.reason)
		}
		return errors.New("BoxShip's own image cannot be checked")
	}
	remote, err := o.remoteDigest(ctx, si)
	if err != nil {
		return err
	}
	o.consider(ctx, si, remote, func() { run.answer(nil) })
	return nil
}

// remoteDigest asks the registry for the digest of the server's tag:
// Docker Hub through the checker (HEAD from the server, unless the setting
// sends it through the engine), every other registry through the local
// engine.
func (o *Orchestrator) remoteDigest(ctx context.Context, si selfInfo) (string, error) {
	if reference.Domain(si.ref) == "docker.io" && !o.cfg.Settings().UpdatesHubThroughEngine {
		if o.cfg.Checker == nil {
			return "", errors.New("the image checker is not running")
		}
		if err := o.cfg.Checker.CheckHost(ctx, hosts.LocalID); err != nil && !errors.Is(err, updates.ErrTooSoon) {
			return "", fmt.Errorf("check Docker Hub: %w", err)
		}
		c, ok := o.cfg.Checker.Result(hosts.LocalID, si.ref.String(), si.imageID)
		switch {
		case !ok:
			return "", errors.New("no check result for BoxShip's own image yet")
		case c.Status == updates.StatusCurrent:
			return si.digest, nil
		case validate.Digest(c.RemoteDigest):
			return c.RemoteDigest, nil
		}
		return "", fmt.Errorf("checking BoxShip's own image failed: %s", c.Reason)
	}
	var auth string
	if o.cfg.RegistryAuth != nil {
		a, err := o.cfg.RegistryAuth(ctx, hosts.LocalID, si.ref.String())
		if err != nil {
			return "", fmt.Errorf("registry login: %w", err)
		}
		auth = a
	}
	info, err := si.api.DistributionInspect(ctx, si.ref.String(), docker.PullOptions{RegistryAuth: auth})
	if err != nil {
		return "", fmt.Errorf("ask the registry for %s: %w", si.ref.String(), err)
	}
	if !validate.Digest(info.Digest) {
		return "", errors.New("the registry answered an invalid digest")
	}
	return info.Digest, nil
}

// consider records the registry's digest remote for the server's tag:
// the same digest as the running image means up to date; another one is
// an offer, downloaded in the background when the setting is on.
func (o *Orchestrator) consider(ctx context.Context, si selfInfo, remote string, recorded func()) {
	if recorded == nil {
		recorded = func() {}
	}
	o.dlMu.Lock()
	defer o.dlMu.Unlock()
	o.mu.Lock()
	prev := o.offer
	if remote == si.digest {
		o.offer = nil
		clear(o.attempts)
		o.mu.Unlock()
		recorded()
		o.dropDownload(ctx, si, prev, "")
		return
	}
	if prev == nil || prev.digest != remote || prev.ref != si.ref.String() || prev.current != si.imageID {
		o.offer = &offer{ref: si.ref.String(), current: si.imageID, digest: remote,
			version: validate.UnknownVersion, offered: true}
	}
	a := o.attempts[remote]
	waiting := a != nil && o.cfg.Now().Before(a.nextAttempt)
	downloaded := o.offer.downloaded
	o.mu.Unlock()
	recorded()
	if downloaded || waiting || !o.cfg.Settings().SelfUpdateDownload {
		return
	}

	meta, err := o.fetch(ctx, nil, si.api, hosts.LocalID, si.ref, remote, si.meta.Labels[LabelImageSource])
	if err != nil {
		o.mu.Lock()
		a := o.failedDownload(remote, err)
		o.mu.Unlock()
		o.cfg.Logger.Warn("download the new BoxShip image", "digest", remote, "err", err,
			"failures", a.failures, "next_attempt", a.nextAttempt)
		return
	}
	o.mu.Lock()
	delete(o.attempts, remote)
	o.mu.Unlock()
	v, _ := validate.VersionLabel(meta.Labels[LabelImageVersion])
	if !o.isNewer(v) {
		o.cfg.Logger.Info("a BoxShip image that is not newer was found; not offered", "version", v, "digest", remote)
	} else if !validVersion(o.version()) {
		o.cfg.Logger.Warn("development build: offering BoxShip "+v+" without a version comparison", "digest", remote)
	}
	o.mu.Lock()
	if o.offer != nil && o.offer.digest == remote {
		o.offer.downloaded, o.offer.imageID, o.offer.version = true, meta.ID, v
		o.offer.source, o.offer.offered = meta.Labels[LabelImageSource], o.isNewer(v)
	}
	o.mu.Unlock()
	o.dropDownload(ctx, si, prev, remote)
}

// Background download retries: after a failed download of a digest the
// next try waits downloadRetryFirst, doubling with each failure up to
// downloadRetryMax. A check tries at most once; a success forgets the
// failures. Constants on purpose (no setting).
const (
	downloadRetryFirst = 5 * time.Minute
	downloadRetryMax   = 6 * time.Hour
)

// attempt is the failed background downloads of one digest.
type attempt struct {
	failures    int
	lastError   string
	nextAttempt time.Time
}

// downloadRetryWait is the wait after the given number of failures (≥ 1).
func downloadRetryWait(failures int) time.Duration {
	d := downloadRetryFirst
	for i := 1; i < failures && d < downloadRetryMax; i++ {
		d *= 2
	}
	return min(d, downloadRetryMax)
}

// failedDownload records a failed download of digest; o.mu is held.
func (o *Orchestrator) failedDownload(digest string, err error) attempt {
	a := o.attempts[digest]
	if a == nil {
		// Only the digests of the current offer matter: forget the others.
		for d := range o.attempts {
			if o.offer == nil || d != o.offer.digest {
				delete(o.attempts, d)
			}
		}
		a = &attempt{}
		o.attempts[digest] = a
	}
	a.failures++
	a.lastError = err.Error()
	a.nextAttempt = o.cfg.Now().Add(downloadRetryWait(a.failures))
	return *a
}

// downloadState is the failed background download of the offer's
// digest, or nil.
func (o *Orchestrator) downloadState(digest string) *DownloadState {
	o.mu.Lock()
	defer o.mu.Unlock()
	a := o.attempts[digest]
	if a == nil {
		return nil
	}
	return &DownloadState{State: DownloadFailed, Error: a.lastError, Failures: a.failures,
		NextAttempt: a.nextAttempt.UTC()}
}

// dropDownload removes the digest reference of an earlier downloaded but
// not installed image (prev) when a newer one (keep) arrived or the server
// is up to date. Only the "repo@digest" reference is removed: the engine
// refuses to remove an image a container uses or that has other tags.
func (o *Orchestrator) dropDownload(ctx context.Context, si selfInfo, prev *offer, keep string) {
	if prev == nil || !prev.downloaded || prev.digest == keep || prev.digest == si.digest ||
		prev.imageID == si.imageID || si.ref == nil {
		return
	}
	pinned := si.ref.Name() + "@" + prev.digest
	if _, err := si.api.RemoveImage(ctx, pinned, false); err != nil && !errors.Is(err, docker.ErrNotFound) {
		o.cfg.Logger.Info("remove an older downloaded BoxShip image", "image", pinned, "err", err)
	}
}

// AvailableVersion is the version of the newest BoxShip image on offer
// for the server, or "" when none is offered. It reads only memory (no
// engine call), for the dashboard summary; Status gives the full picture.
func (o *Orchestrator) AvailableVersion() string {
	if o == nil {
		return ""
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if f := o.offer; f != nil && f.offered {
		return f.version
	}
	return ""
}
