package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Errors of a server update that is refused before a job starts (409 in
// the API).
var (
	// ErrNotSupported: BoxShip cannot update itself here (the reason
	// is in the message).
	ErrNotSupported = errors.New("updating BoxShip from here is not available")
	// ErrNotOffered: the digest is not the version on offer.
	ErrNotOffered = errors.New("this version is not offered (any more): check for updates again")
)

// officialSource is the source label of the official images: only then is
// a changelog link built.
const officialSource = "https://github.com/Fahed-Alhammadi/BoxShip"

// selfInfo is what the server knows about its own container.
type selfInfo struct {
	api     docker.API
	id      string                // the server's container ID
	name    string                // its name
	ref     reference.NamedTagged // the tag it runs (normalised)
	imageID string                // the image it runs
	meta    docker.ImageMeta      // that image
	digest  string                // the image's repo digest for ref's repository
	socket  string                // the host path of the Docker socket bind
	sockIn  string                // the socket's path inside the container
	reason  string                // why self-update is not available; "" = it is
}

// self inspects the server's own container. Every field it can learn is
// filled even when reason is set (agent updates need the image).
func (o *Orchestrator) self(ctx context.Context) selfInfo {
	var si selfInfo
	why := func(r string) {
		if si.reason == "" {
			si.reason = r
		}
	}
	h, api, err := o.cfg.Hosts.Get(ctx, hosts.LocalID)
	if err != nil {
		why("the local host is not available")
		return si
	}
	si.api = api
	if h.SelfContainerID == "" {
		why("BoxShip does not run in a container here (or its container could not be identified)")
		return si
	}
	d, err := api.InspectContainer(ctx, h.SelfContainerID)
	if err != nil {
		why("BoxShip's container could not be inspected")
		return si
	}
	si.id, si.name, si.imageID = d.Summary.ID, d.Summary.Name, d.Summary.ImageID

	if path, ok := strings.CutPrefix(o.cfg.DockerHost, "unix://"); !ok || path == "" {
		why("BoxShip reaches the Docker engine over TCP: the updater needs the engine's socket")
	} else {
		si.sockIn = path
		for _, m := range d.Summary.Mounts {
			if m.Type == "bind" && m.Destination == path && validate.AbsPath(m.Source) {
				si.socket = m.Source
			}
		}
		if si.socket == "" {
			why("the Docker socket is not mounted into BoxShip's container")
		}
	}

	ref, err := validate.UpdateRef(d.ImageRef)
	if err != nil {
		why("BoxShip was started from an image ID or a digest, not from a tag")
	} else {
		si.ref = ref
		if v := strings.TrimPrefix(ref.Tag(), "v"); validVersion(v) {
			why(fmt.Sprintf("pinned to %s; use :latest to update from here", ref.Tag()))
		}
	}
	if validate.FullImageID(si.imageID) {
		if m, err := api.ImageMeta(ctx, si.imageID); err == nil {
			si.meta = m
			if si.ref != nil {
				si.digest = repoDigest(m.RepoDigests, si.ref.Name())
			}
		}
	}
	switch {
	case si.meta.ID == "":
		why("BoxShip's image could not be inspected")
	case !IsBoxShipImage(si.meta.Labels):
		why("BoxShip does not run an official BoxShip image")
	case si.ref != nil && si.digest == "":
		why("BoxShip's image was built or loaded on this host (it has no registry digest)")
	}
	return si
}

// validVersion reports whether v is an X.Y.Z[-pre] version.
func validVersion(v string) bool {
	_, ok := validate.VersionLabel(v)
	return ok
}

// repoDigest returns the digest of the repo digest ("repo@sha256:…") for
// repository name, or "".
func repoDigest(digests []string, name string) string {
	for _, rd := range digests {
		named, err := reference.ParseNormalizedNamed(rd)
		if err != nil || named.Name() != name {
			continue
		}
		if c, ok := named.(reference.Canonical); ok && validate.Digest(c.Digest().String()) {
			return c.Digest().String()
		}
	}
	return ""
}

// changelogURL is the release page of version, for official images only.
func changelogURL(source, version string) string {
	if source != officialSource || !validVersion(version) {
		return ""
	}
	return officialSource + "/releases/tag/v" + version
}

// Status is GET /api/system/update.
func (o *Orchestrator) Status(ctx context.Context) SystemUpdate {
	si := o.self(ctx)
	out := SystemUpdate{
		Supported: si.reason == "", Reason: si.reason,
		Current: CurrentVersion{Version: o.version(), ImageID: si.imageID, Digest: si.digest},
		Agents:  o.agentRows(ctx, si),
	}
	if si.ref != nil {
		out.Current.ImageRef = si.ref.String()
	}
	if off := o.offerFor(si); off != nil {
		out.Available = off.available()
		if !off.downloaded {
			out.Download = o.downloadState(off.digest)
		}
	}
	out.LastJob = o.lastJob(ctx, updates.JobServer, "")
	return out
}

// CheckServerUpdate checks, without changing anything, that a server
// update to digest can start: the API answers 409 before a job starts
// when it cannot (ErrNotSupported, ErrNotOffered).
func (o *Orchestrator) CheckServerUpdate(ctx context.Context, digest string) error {
	if !validate.Digest(digest) {
		return fmt.Errorf("%w: invalid digest", ErrNotOffered)
	}
	si := o.self(ctx)
	if si.reason != "" {
		return fmt.Errorf("%w: %s", ErrNotSupported, si.reason)
	}
	if off := o.offerFor(si); off == nil || off.digest != digest {
		return ErrNotOffered
	}
	return nil
}

// UpdateServer starts a server self-update to digest: it pulls the image
// by digest (if not downloaded yet), checks it, backs the database up
// (unless ServerUpdateOptions.SkipBackup),
// keeps the current image as boxship-rollback:server, hands the job
// over and starts the updater helper on the local engine. The helper
// restarts BoxShip; Collect (in the new or restored server) finishes
// the job. Any failure before the hand-over finishes the job as failed
// with nothing changed.
func (o *Orchestrator) UpdateServer(ctx context.Context, j *updates.JobHandle, digest string) error {
	return o.UpdateServerWith(ctx, j, digest, ServerUpdateOptions{})
}

// ServerUpdateOptions are the admin's choices for one server update.
type ServerUpdateOptions struct {
	// SkipBackup leaves out the pre-update database backup. The image
	// rollback still works; only the copy of the data is missing.
	SkipBackup bool
}

// UpdateServerWith is UpdateServer with the admin's choices.
func (o *Orchestrator) UpdateServerWith(ctx context.Context, j *updates.JobHandle, digest string, opts ServerUpdateOptions) error {
	fail := func(err error) error {
		j.Log(updates.LevelError, "%s", err.Error())
		j.Finish(updates.JobFailed, err)
		return err
	}
	if err := o.CheckServerUpdate(ctx, digest); err != nil {
		return fail(err)
	}
	si := o.self(ctx)
	j.Log(updates.LevelInfo, "Updating BoxShip %s (%s) to %s", o.version(), si.ref.String(), digest)

	meta, err := o.fetch(ctx, j, si.api, hosts.LocalID, si.ref, digest, si.meta.Labels[LabelImageSource])
	if err != nil {
		return fail(err)
	}
	newVersion, ok := validate.VersionLabel(meta.Labels[LabelImageVersion])
	if !ok {
		return fail(errors.New("the new image has no valid version label"))
	}
	if !o.isNewer(newVersion) {
		return fail(fmt.Errorf("the new image is version %s, which is not newer than %s", newVersion, o.version()))
	}
	if meta.ID == si.imageID {
		return fail(errors.New("BoxShip already runs this image"))
	}
	j.Log(updates.LevelInfo, "The new image is version %s (%s)", newVersion, meta.ID)

	if opts.SkipBackup {
		j.Log(updates.LevelInfo, "No database backup: it was turned off for this update")
	} else {
		path, err := o.backup(ctx, newVersion)
		if err != nil {
			return fail(fmt.Errorf("the database backup failed, nothing was changed: %w", err))
		}
		j.Log(updates.LevelInfo, "Database backed up to %s", path)
	}

	args := Args{
		Kind: KindServer, Target: si.id, OldImage: si.imageID, NewImage: meta.ID, Ref: si.ref.String(),
		RollbackTag: validate.RollbackTag(KindServer, "", ""), Job: j.ID(), Timeout: o.helperTimeout(),
	}
	gid, err := o.cfg.SocketGID(si.sockIn)
	if err != nil {
		gid = 0 // root inside the helper still owns a root-owned socket
	}
	if err := args.Validate(); err != nil {
		return fail(fmt.Errorf("updater arguments: %w", err))
	}
	if err := CheckHelperInputs(si.imageID, si.socket, gid); err != nil {
		return fail(err)
	}
	if err := checkNoHelper(ctx, si.api, si.id); err != nil {
		return fail(err)
	}
	if err := si.api.TagImage(ctx, si.imageID, args.RollbackTag); err != nil {
		return fail(fmt.Errorf("keep the current image as %s: %w", args.RollbackTag, err))
	}
	j.Log(updates.LevelInfo, "The current image is kept as %s", args.RollbackTag)

	j.Log(updates.LevelInfo, "Starting the updater: BoxShip restarts now and is back in a moment")
	j.Finish(updates.JobHandedOver, nil)
	// The helper is created, recorded with the job, and only then
	// started: Collect trusts the recorded container only.
	hctx := context.WithoutCancel(ctx)
	id, _, err := si.api.CreateContainer(hctx, HelperRequest(args, si.imageID, si.socket, gid))
	if err != nil {
		err = fmt.Errorf("create the updater: %w", err)
		o.complete(j.ID(), updates.JobFailed, err.Error())
		return err
	}
	if err := o.saveHandOver(id, args); err != nil {
		_ = si.api.RemoveContainer(hctx, id, true, false)
		err = fmt.Errorf("record the update, nothing was changed: %w", err)
		o.complete(j.ID(), updates.JobFailed, err.Error())
		return err
	}
	if err := si.api.ContainerAction(hctx, id, docker.Start); err != nil {
		_ = si.api.RemoveContainer(hctx, id, true, false)
		o.dropHandOver(j.ID())
		err = fmt.Errorf("start the updater: %w", err)
		o.complete(j.ID(), updates.JobFailed, err.Error())
		return err
	}
	o.kickCollect()
	return nil
}

// startHelper creates and starts the updater helper and returns its ID;
// a helper that does not start is removed.
func (o *Orchestrator) startHelper(ctx context.Context, api docker.API, a Args, image, socket string, gid int) (string, error) {
	ctx = context.WithoutCancel(ctx)
	id, _, err := api.CreateContainer(ctx, HelperRequest(a, image, socket, gid))
	if err != nil {
		return "", fmt.Errorf("create the updater: %w", err)
	}
	if err := api.ContainerAction(ctx, id, docker.Start); err != nil {
		_ = api.RemoveContainer(ctx, id, true, false)
		return "", fmt.Errorf("start the updater: %w", err)
	}
	return id, nil
}

// checkNoHelper refuses when an updater helper already runs for target.
func checkNoHelper(ctx context.Context, api docker.API, target string) error {
	list, err := api.ListContainers(ctx, false)
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	for _, c := range list {
		if c.Labels[docker.HelperLabel] == HelperLabelValue && c.Labels[LabelTarget] == target {
			return errors.New("an updater is already working on this container")
		}
	}
	return nil
}

// complete finishes a handed-over job (detached from any request).
func (o *Orchestrator) complete(jobID string, status updates.JobStatus, errText string) {
	if o.cfg.Jobs == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := o.cfg.Jobs.Complete(ctx, jobID, status, errText); err != nil {
		o.cfg.Logger.Error("finish BoxShip update job", "job", jobID, "err", err)
	}
}

// reBackupPart is what a version may contribute to a backup file name.
var reBackupPart = regexp.MustCompile(`[^A-Za-z0-9.-]`)

// backup writes the pre-update database copy to DataDir/backups (the
// newest 3 are kept).
func (o *Orchestrator) backup(ctx context.Context, to string) (string, error) {
	dir, err := o.backupDir()
	if o.cfg.Store == nil || err != nil {
		return "", errors.New("no data folder")
	}
	clean := func(s string) string {
		s = reBackupPart.ReplaceAllString(s, "_")
		if len(s) > 40 {
			s = s[:40]
		}
		return s
	}
	name := fmt.Sprintf("backup-%s-to-%s-%s.db", clean(o.version()), clean(to), o.cfg.Now().UTC().Format("20060102T150405Z"))
	return o.cfg.Store.BackupTo(ctx, dir, name, 3)
}

// fetch makes sure repo@digest is on the host (pulling it when it is
// not), and checks it: it lists that repo digest, is a BoxShip image
// and has source as its source label.
func (o *Orchestrator) fetch(ctx context.Context, j *updates.JobHandle, api docker.API, hostID string,
	ref reference.NamedTagged, digest, source string) (docker.ImageMeta, error) {
	pinned := ref.Name() + "@" + digest
	meta, err := api.ImageMeta(ctx, pinned)
	if err != nil || repoDigest(meta.RepoDigests, ref.Name()) != digest {
		if j != nil {
			j.Log(updates.LevelInfo, "Pulling %s", pinned)
		}
		if err := o.pull(ctx, api, hostID, ref, pinned); err != nil {
			return docker.ImageMeta{}, err
		}
		if meta, err = api.ImageMeta(ctx, pinned); err != nil {
			return docker.ImageMeta{}, fmt.Errorf("the pulled image was not found: %w", err)
		}
	}
	switch {
	case repoDigest(meta.RepoDigests, ref.Name()) != digest:
		return docker.ImageMeta{}, errors.New("the pulled image does not carry the expected digest")
	case !validate.FullImageID(meta.ID):
		return docker.ImageMeta{}, errors.New("the pulled image has no valid ID")
	case !IsBoxShipImage(meta.Labels):
		return docker.ImageMeta{}, errors.New("the new image is not a BoxShip image")
	case meta.Labels[LabelImageSource] != source:
		return docker.ImageMeta{}, fmt.Errorf("the new image comes from another source (%q)", meta.Labels[LabelImageSource])
	}
	return meta, nil
}

// pull pulls pinned (repo@digest) on api and reads the progress stream to
// its end; an error message in the stream fails the pull.
func (o *Orchestrator) pull(ctx context.Context, api docker.API, hostID string, ref reference.Named, pinned string) error {
	var auth string
	if o.cfg.RegistryAuth != nil {
		a, err := o.cfg.RegistryAuth(ctx, hostID, ref.String())
		if err != nil {
			return fmt.Errorf("registry login: %w", err)
		}
		auth = a
	}
	rc, err := api.PullImage(ctx, pinned, docker.PullOptions{RegistryAuth: auth})
	if err != nil {
		return fmt.Errorf("pull %s: %w", pinned, err)
	}
	defer rc.Close()
	for p, err := range docker.DecodeProgress(io.LimitReader(rc, 64<<20)) {
		if err != nil {
			return fmt.Errorf("pull %s: %w", pinned, err)
		}
		if p.Error != "" {
			return fmt.Errorf("pull %s: %s", pinned, p.Error)
		}
	}
	return nil
}

// isNewer reports whether version v may be offered over the running
// version: newer, or any version when the server is a development build.
func (o *Orchestrator) isNewer(v string) bool {
	if !validVersion(v) {
		return false
	}
	if !validVersion(o.version()) {
		return true
	}
	c, ok := validate.CompareVersions(v, o.version())
	return ok && c > 0
}

// putRollback stores the rollback record of a successful BoxShip
// update (best effort) and returns the record it replaced, if any.
func (o *Orchestrator) putRollback(ctx context.Context, hostID, kind string, a Args, digest string) *store.RollbackRow {
	if o.cfg.Store == nil {
		return nil
	}
	row := store.RollbackRow{
		HostID: hostID, Kind: kind, Target: "boxship", ImageRef: a.Ref, OldImageID: a.OldImage,
		NewImageID: a.NewImage, NewDigest: digest, RollbackTag: a.RollbackTag, CreatedAt: o.cfg.Now().UTC(),
	}
	var prev *store.RollbackRow
	if p, err := o.cfg.Store.RollbackFor(ctx, hostID, kind, "boxship", ""); err == nil {
		prev = &p
	}
	_, err := o.cfg.Store.PutRollback(ctx, row)
	if err != nil {
		o.cfg.Logger.Error("save BoxShip rollback record", "host", hostID, "err", err)
	}
	return prev
}

// Tries of dropUnkept (variables for tests).
var (
	dropAttempts       = 3
	dropAttemptTimeout = time.Minute
	dropRetryWait      = 20 * time.Second
)

// dropUnkept removes the previous BoxShip image of a finished update at
// once when the previous image is not kept (Settings → Server), once the
// updater container (which runs from that image) is gone: the pin, the
// image itself (its repo digest alone would keep it) and the record. The
// image prev, the record the update replaced, kept goes too. When the
// image cannot go yet, the record stays and the hourly sweep tries again.
func (o *Orchestrator) dropUnkept(ctx context.Context, api docker.API, hostID, kind string, prev *store.RollbackRow) {
	if api == nil || o.cfg.Store == nil || o.cfg.Settings().UpdatesKeepRollback() > 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	rec, err := o.cfg.Store.RollbackFor(ctx, hostID, kind, "boxship", "")
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			o.cfg.Logger.Warn("read the BoxShip rollback record", "host", hostID, "err", err)
		}
		return
	}
	// The engine can be slow to let the image go right after the updater
	// container that ran from it was removed: a few tries, each bounded.
	for try := 1; ; try++ {
		actx, cancel := context.WithTimeout(ctx, dropAttemptTimeout)
		err = updates.DropRollback(actx, api, rec)
		cancel()
		if err == nil {
			break
		}
		if try == dropAttempts {
			o.cfg.Logger.Info("the previous BoxShip image stays for now; the hourly sweep tries again", "host", hostID, "image", rec.OldImageID, "err", err)
			return
		}
		time.Sleep(dropRetryWait)
	}
	ctx, cancel := context.WithTimeout(ctx, dropAttemptTimeout)
	defer cancel()
	if err := o.cfg.Store.DeleteRollback(ctx, rec.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		o.cfg.Logger.Warn("delete BoxShip rollback record", "host", hostID, "err", err)
	}
	if prev != nil && prev.OldImageID != rec.NewImageID {
		if err := updates.DropRollback(ctx, api, *prev); err != nil {
			o.cfg.Logger.Info("an earlier BoxShip image stays", "host", hostID, "image", prev.OldImageID, "err", err)
		}
	}
	o.cfg.Logger.Info("the previous BoxShip image is not kept and was removed", "host", hostID, "image", rec.OldImageID)
}
