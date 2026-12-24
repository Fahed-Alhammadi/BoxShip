package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

const (
	// pinStepPrefix starts the job step that tells the user about a pin.
	pinStepPrefix = "Kept the current image for a rollback as "
	// planStepPrefix starts a job step that carries one plan entry as JSON
	// (only while the job detail cannot hold the plan itself, see
	// planSetter).
	planStepPrefix = "Plan: "
	// maxPullSteps caps the job lines of one pull.
	maxPullSteps = 10
	// undoTimeout bounds each undo or record step; they run detached from
	// the job's deadline so a slow pull or deploy cannot leave the host
	// half updated.
	undoTimeout = 2 * time.Minute
	// verifyMargin is kept free after the pulls for the health wait and the
	// restore.
	verifyMargin = time.Minute
)

// Plan entry kinds.
const (
	planTag       = "tag"       // an image reference moved from Before to After
	planPin       = "pin"       // a rollback tag moved from Before to After
	planContainer = "container" // container Name (ID OldID) recreated from image Before to After
	planCreated   = "created"   // the recreated container exists: its ID is NewID
)

// planEntry is one change a job is about to make, saved before it makes
// it: a restart in the middle can undo it (Updater.recover), and the sweep
// finds the pins of jobs that never recorded them.
type planEntry struct {
	Kind       string `json:"kind"`
	Ref        string `json:"ref,omitempty"`    // tag and pin: the reference
	Before     string `json:"before,omitempty"` // image ID before ("" = the tag did not exist)
	After      string `json:"after,omitempty"`  // image ID after
	Name       string `json:"name,omitempty"`   // container: its name
	OldID      string `json:"oldId,omitempty"`  // container: the old container's ID
	WasRunning bool   `json:"wasRunning,omitempty"`
	// StartedAt is when the old container was last started, by the host's
	// clock: a different value later says someone started it since.
	StartedAt *time.Time `json:"startedAt,omitempty"`
	NewName   string     `json:"newName,omitempty"` // container: the new one's name, when an edit renames it
	NewID     string     `json:"newId,omitempty"`   // created: the new container's ID
	// Recovered marks a "done" that recovery wrote, not the update itself.
	Recovered bool `json:"recovered,omitempty"`
}

// planSetter is how a job keeps its plan as structured data in its saved
// detail. The job registry provides it (JobHandle.SetPlan: store raw as
// the detail's "plan" and save the job before returning); until it does,
// each entry is kept as a job step starting with planStepPrefix.
type planSetter interface {
	SetPlan(ctx context.Context, raw json.RawMessage) error
}

// planBook holds the plans of the running jobs (zero value ready).
type planBook struct {
	mu   sync.Mutex
	m    map[string][]planEntry
	open map[string]bool // jobs whose current update left something undone
	left map[string]bool // jobs with any such update
}

// addPlan saves e in j's plan before the change it describes is made.
func (u *Updater) addPlan(ctx context.Context, j *JobHandle, e planEntry) error {
	u.plans.mu.Lock()
	if u.plans.m == nil {
		u.plans.m = map[string][]planEntry{}
	}
	list := append(u.plans.m[j.ID()], e)
	u.plans.m[j.ID()] = list
	u.plans.mu.Unlock()
	if ps, ok := any(j).(planSetter); ok {
		raw, err := json.Marshal(list)
		if err != nil {
			return err
		}
		return ps.SetPlan(ctx, raw)
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	j.Log(LevelInfo, "%s%s", planStepPrefix, b)
	j.persist() // on disk before the change is made
	return nil
}

// dropPlan forgets a finished job's plan (memory only).
func (u *Updater) dropPlan(j *JobHandle) {
	u.plans.mu.Lock()
	delete(u.plans.m, j.ID())
	delete(u.plans.open, j.ID())
	delete(u.plans.left, j.ID())
	u.plans.mu.Unlock()
}

// leaveOpen says the current update of j left something it could not undo
// (or cannot be sure it undid): its plan is not marked done, and recovery
// looks at it again once the job has ended and the host answers.
func (u *Updater) leaveOpen(j *JobHandle) {
	u.plans.mu.Lock()
	defer u.plans.mu.Unlock()
	if u.plans.open == nil {
		u.plans.open, u.plans.left = map[string]bool{}, map[string]bool{}
	}
	u.plans.open[j.ID()], u.plans.left[j.ID()] = true, true
}

// isOpen reports whether j's current update was left open.
func (u *Updater) isOpen(j *JobHandle) bool {
	u.plans.mu.Lock()
	defer u.plans.mu.Unlock()
	return u.plans.open[j.ID()]
}

// leftOpen reports whether any update of j was left open.
func (u *Updater) leftOpen(j *JobHandle) bool {
	u.plans.mu.Lock()
	defer u.plans.mu.Unlock()
	return u.plans.left[j.ID()]
}

// planOf reads a saved job's plan: the detail's "plan", else the plan
// steps.
func planOf(rec store.JobRecord) []planEntry {
	var d struct {
		Plan  []planEntry `json:"plan"`
		Steps []Step      `json:"steps"`
	}
	if json.Unmarshal(rec.Detail, &d) != nil {
		return nil
	}
	if d.Plan != nil {
		return d.Plan
	}
	var out []planEntry
	for _, s := range d.Steps {
		raw, ok := strings.CutPrefix(s.Text, planStepPrefix)
		if !ok {
			continue
		}
		var e planEntry
		if json.Unmarshal([]byte(raw), &e) == nil && e.Kind != "" {
			out = append(out, e)
		}
	}
	return out
}

// detached is a context for an undo or record step: never cancelled with
// the job, bounded by d.
func detached(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), d)
}

// pullContext bounds the pulls so that reserve (the health wait and the
// restore) is left of ctx's deadline; at least half of what is left.
func pullContext(ctx context.Context, reserve time.Duration) (context.Context, context.CancelFunc) {
	dl, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	rem := time.Until(dl)
	b := rem - reserve
	if b < rem/2 {
		b = rem / 2
	}
	return context.WithTimeout(ctx, b)
}

// tagTarget is the image ID ref points to now ("" when the tag does not
// exist).
func tagTarget(ctx context.Context, api docker.API, ref string) (string, error) {
	m, err := api.ImageMeta(ctx, ref)
	if errors.Is(err, docker.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect %s: %w", ref, err)
	}
	return m.ID, nil
}

// errTagChanged is restoreTag's refusal: trying again would not help.
var errTagChanged = errors.New("it was changed meanwhile")

// restoreTag points ref back to before (removes it when before is ""),
// but only while it points to after: a tag changed by someone else since
// is left alone (an error says so).
func restoreTag(ctx context.Context, api docker.API, ref, before, after string) error {
	cur, err := tagTarget(ctx, api, ref)
	if err != nil {
		return err
	}
	switch {
	case cur == before:
		return nil
	case cur != after:
		return fmt.Errorf("%s points to %s now: %w; left as it is", ref, shortDigest(cur), errTagChanged)
	case before == "":
		return untag(ctx, api, ref)
	}
	return moveTag(ctx, api, before, ref)
}

// pin tags imageID with the rollback tag and tells the user.
func pin(ctx context.Context, j *JobHandle, api docker.API, imageID, tag string) error {
	if err := api.TagImage(ctx, imageID, tag); err != nil {
		return fmt.Errorf("keep the current image for a rollback: %w", err)
	}
	j.Log(LevelInfo, "%s%s", pinStepPrefix, tag)
	return nil
}

// planPinFor saves the plan of a pin of imageID as tag.
func (u *Updater) planPinFor(ctx context.Context, j *JobHandle, api docker.API, imageID, tag string) (planEntry, error) {
	before, err := tagTarget(ctx, api, tag)
	if err != nil {
		return planEntry{}, err
	}
	e := planEntry{Kind: planPin, Ref: tag, Before: before, After: imageID}
	return e, u.addPlan(ctx, j, e)
}

// unpin undoes a pin: the tag goes back to what it pinned before (an
// earlier rollback record's image) or is removed, only while it still
// points to the image this job pinned. Runs detached.
func (u *Updater) unpin(ctx context.Context, j *JobHandle, api docker.API, e planEntry, prev *store.RollbackRow) {
	ctx, cancel := detached(ctx, undoTimeout)
	defer cancel()
	err := restoreTag(ctx, api, e.Ref, e.Before, e.After)
	if err != nil && e.Before != "" && errors.Is(err, docker.ErrNotFound) {
		// The earlier record's image is gone: drop the useless record.
		if prev != nil && u.cfg.Store != nil {
			_ = u.cfg.Store.DeleteRollback(ctx, prev.ID)
		}
		err = restoreTag(ctx, api, e.Ref, "", e.After)
	}
	if err != nil {
		j.Log(LevelWarn, "Could not undo %s: %v", e.Ref, err)
		if !errors.Is(err, errTagChanged) {
			u.leaveOpen(j)
		}
	}
}

// untag removes tag without force (a missing tag is fine).
func untag(ctx context.Context, api docker.API, tag string) error {
	_, err := api.RemoveImage(ctx, tag, false)
	if errors.Is(err, docker.ErrNotFound) {
		return nil
	}
	return err
}

// errPinMoved: a recorded pin no longer names the record's image (another
// record or server took the tag); it is left alone.
var errPinMoved = errors.New("the rollback tag now names another image; it is left alone")

// untagRecorded removes a record's pin, only while it still names the
// record's old image.
func untagRecorded(ctx context.Context, api docker.API, r store.RollbackRow) error {
	cur, err := tagTarget(ctx, api, r.RollbackTag)
	if err != nil {
		return err
	}
	switch cur {
	case "":
		return nil
	case r.OldImageID:
		return untag(ctx, api, r.RollbackTag)
	}
	return errPinMoved
}

// dropTimeout bounds removing a previous image, so an engine call that
// never answers cannot hold the job (or the sweep) up.
const dropTimeout = time.Minute

// dropRecorded removes a record's pin (only while it still names the
// record's old image) and then the old image itself when nothing else
// names or uses it. Removing the pin alone leaves the image behind as
// "<none>": the engine keeps it for its "repo@sha256:…" digest of another
// repository. A tag of the user's (or another record's pin) keeps the
// image, and so does any container using it (no force).
func dropRecorded(ctx context.Context, api docker.API, r store.RollbackRow) error {
	ctx, cancel := context.WithTimeout(ctx, dropTimeout)
	defer cancel()
	if err := untagRecorded(ctx, api, r); err != nil {
		return err
	}
	return removeUnnamed(ctx, api, r.OldImageID)
}

// DropRollback removes a rollback record's pin and then its old image
// when nothing else names or uses it (see dropRecorded). For BoxShip's own
// updates when the previous image is not kept.
func DropRollback(ctx context.Context, api docker.API, r store.RollbackRow) error {
	return dropRecorded(ctx, api, r)
}

// dropEarlier removes the image prev kept, once the record that replaced
// it is saved: its pin moved on to the newer previous image, so nothing
// else would ever remove it. Images that row still names stay, and so does
// one that is tagged or used (ErrImageInUse).
func dropEarlier(ctx context.Context, api docker.API, prev *store.RollbackRow, row store.RollbackRow) error {
	if prev == nil || prev.OldImageID == row.OldImageID || prev.OldImageID == row.NewImageID {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, dropTimeout)
	defer cancel()
	return removeUnnamed(ctx, api, prev.OldImageID)
}

// DropEarlier is dropEarlier for BoxShip's own updates.
func DropEarlier(ctx context.Context, api docker.API, prev *store.RollbackRow, row store.RollbackRow) error {
	return dropEarlier(ctx, api, prev, row)
}

// ErrImageInUse: the old image is still used by a container; it stays.
var ErrImageInUse = errors.New("a container still uses it")

// removeUnnamed removes image id (without force) when no tag names it any
// more. A "repo@sha256:…" name is not a tag: an engine with the containerd
// image store lists one among the tags of an image pulled by digest, and
// it is what keeps the image after its last tag goes. Those names go
// first, then the image by ID (which also drops its digests). A missing
// image is fine; an image still tagged is left alone; a container using
// it keeps it (ErrImageInUse).
func removeUnnamed(ctx context.Context, api docker.API, id string) error {
	if id == "" {
		return nil
	}
	m, err := api.ImageMeta(ctx, id)
	switch {
	case errors.Is(err, docker.ErrNotFound):
		return nil
	case err != nil:
		return fmt.Errorf("inspect %s: %w", shortID(id), err)
	}
	var byDigest []string
	for _, t := range m.RepoTags {
		if !strings.Contains(t, "@") {
			return nil // a real tag keeps the image
		}
		byDigest = append(byDigest, t)
	}
	for _, ref := range byDigest {
		if err := removeImage(ctx, api, ref); err != nil {
			return err
		}
	}
	return removeImage(ctx, api, id)
}

// removeImage removes ref without force; a missing image is fine and a
// conflict means a container still uses it.
func removeImage(ctx context.Context, api docker.API, ref string) error {
	_, err := api.RemoveImage(ctx, ref, false)
	switch {
	case err == nil, errors.Is(err, docker.ErrNotFound):
		return nil
	case errors.Is(err, docker.ErrConflict):
		return ErrImageInUse
	}
	return err
}

// pullDigest pulls repo@digest, checks the pulled image carries that repo
// digest and returns its image ID. Pull progress is collapsed into a few
// job lines.
func pullDigest(ctx context.Context, j *JobHandle, api docker.API, repo reference.Named, digest, auth string) (string, error) {
	if !validate.Digest(digest) {
		return "", fmt.Errorf("invalid digest %q", digest)
	}
	ref := repo.Name() + "@" + digest
	j.Log(LevelInfo, "Pulling %s", ref)
	// A download may take as long as it needs while it moves; one that
	// sends nothing for pullStall is given up.
	outer := ctx
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	rc, err := api.PullImage(ctx, ref, docker.PullOptions{RegistryAuth: auth})
	if err != nil {
		return "", downloadError{fmt.Errorf("pull %s: %w", ref, err)}
	}
	defer rc.Close()
	stalled := time.AfterFunc(pullStall, func() {
		stop(errPullStalled)
		rc.Close()
	})
	defer stalled.Stop()
	pullErr := func(err error) error {
		switch {
		case errors.Is(context.Cause(ctx), errPullStalled):
			err = fmt.Errorf("pull %s: %w", ref, errPullStalled)
		case outer.Err() != nil && errors.Is(outer.Err(), context.DeadlineExceeded):
			err = fmt.Errorf("pull %s: the download did not finish within %s", ref, maxPull)
		default:
			err = fmt.Errorf("pull %s: %w", ref, err)
		}
		return downloadError{err}
	}
	steps, layers := 0, map[string]bool{}
	var dl pullMeter
	for p, err := range docker.DecodeProgress(rc) {
		if err != nil {
			return "", pullErr(err)
		}
		stalled.Reset(pullStall)
		if p.Error != "" {
			return "", downloadError{fmt.Errorf("pull %s: %s", ref, p.Error)}
		}
		switch {
		case p.ID != "" && p.Status != "":
			layers[p.ID] = true // per-layer progress: counted, not logged
			if dl.add(p) {
				j.StageProgress(dl.fraction(), dl.done, dl.total)
			}
		case p.Status != "" && steps < maxPullSteps-1:
			j.Log(LevelInfo, "%s", strings.TrimSpace(p.Status))
			steps++
		}
	}
	if err := ctx.Err(); err != nil {
		return "", pullErr(err)
	}
	stalled.Stop()
	stop(nil)
	ctx = outer
	if len(layers) > 0 {
		j.Log(LevelInfo, "Pull finished (%d layers)", len(layers))
	}
	meta, err := api.ImageMeta(ctx, ref)
	if err != nil {
		return "", fmt.Errorf("inspect the pulled image: %w", err)
	}
	if !hasRepoDigest(meta.RepoDigests, repo, digest) {
		return "", fmt.Errorf("the pulled image does not carry %s", ref)
	}
	if !validate.FullImageID(meta.ID) {
		return "", fmt.Errorf("the engine reported an invalid image ID for %s", ref)
	}
	return meta.ID, nil
}

// downloadError marks an update that failed while its image was being
// downloaded: nothing was changed and the new version was never run, so
// an automatic update tries it again at the next check instead of
// setting the version aside as one that does not work.
type downloadError struct{ error }

func (e downloadError) Unwrap() error { return e.error }

// errPullStalled ends a pull whose download stopped moving.
var errPullStalled = errors.New("the download stopped: nothing arrived for a long time; check the connection to the registry and update again")

// pullMeter turns the engine's per-layer pull messages into one fraction.
// Every layer counts the same (the engine names all layers first but
// tells a layer's size only when its download starts), so the fraction
// does not jump back when a large layer begins.
type pullMeter struct {
	layers      map[string]float64 // layer ID → 0-1 downloaded
	sizes       map[string][2]int64
	done, total int64 // bytes, over the layers whose size is known
}

// maxPullLayers bounds what a hostile progress stream can make us keep.
const maxPullLayers = 4096

// add records one per-layer message; false when nothing changed.
func (m *pullMeter) add(p docker.Progress) bool {
	if m.layers == nil {
		m.layers, m.sizes = map[string]float64{}, map[string][2]int64{}
	}
	old, known := m.layers[p.ID]
	if !known && len(m.layers) >= maxPullLayers {
		return false
	}
	f := old
	switch p.Status {
	case "Downloading":
		if p.Total > 0 && p.Current >= 0 {
			f = min(float64(p.Current)/float64(p.Total), 1)
			m.sizes[p.ID] = [2]int64{min(p.Current, p.Total), p.Total}
		}
	case "Download complete", "Verifying Checksum", "Extracting", "Pull complete", "Already exists":
		f = 1
		if sz, ok := m.sizes[p.ID]; ok {
			m.sizes[p.ID] = [2]int64{sz[1], sz[1]}
		}
	}
	if f < old {
		f = old
	}
	if known && f == old && p.Status != "Downloading" {
		return false
	}
	m.layers[p.ID] = f
	m.done, m.total = 0, 0
	for _, sz := range m.sizes {
		m.done += sz[0]
		m.total += sz[1]
	}
	return true
}

// fraction is the downloaded share of the image, 0-1.
func (m *pullMeter) fraction() float64 {
	if len(m.layers) == 0 {
		return 0
	}
	var sum float64
	for _, f := range m.layers {
		sum += f
	}
	return sum / float64(len(m.layers))
}

// hasRepoDigest reports whether one of an image's repo digests is
// repo@digest (engines list them in familiar form: "nginx@sha256:…").
func hasRepoDigest(repoDigests []string, repo reference.Named, digest string) bool {
	for _, rd := range repoDigests {
		named, err := reference.ParseNormalizedNamed(rd)
		if err != nil {
			continue
		}
		d, ok := named.(reference.Digested)
		if ok && named.Name() == repo.Name() && d.Digest().String() == digest {
			return true
		}
	}
	return false
}

// moveTag points ref at imageID and checks it took.
func moveTag(ctx context.Context, api docker.API, imageID, ref string) error {
	if err := api.TagImage(ctx, imageID, ref); err != nil {
		return fmt.Errorf("tag %s: %w", ref, err)
	}
	cur, err := tagTarget(ctx, api, ref)
	if err != nil {
		return err
	}
	if cur != imageID {
		return fmt.Errorf("%s points to %s, not to %s", ref, shortDigest(cur), shortDigest(imageID))
	}
	return nil
}

// updateRef parses the reference a container runs as an updatable tag.
// imageID is the container's image (a reference that is a prefix of it was
// an image ID).
func updateRef(ref, imageID string) (reference.NamedTagged, error) {
	hexID := strings.TrimPrefix(imageID, "sha256:")
	if ref == "" || (len(ref) >= 4 && strings.HasPrefix(hexID, strings.TrimPrefix(ref, "sha256:"))) {
		return nil, fmt.Errorf("%w: the container was started from an image ID", ErrNotCheckable)
	}
	named, err := validate.UpdateRef(ref)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotCheckable, err)
	}
	if reference.Domain(named) == "localhost" || reference.FamiliarName(named) == validate.RollbackRepo {
		return nil, fmt.Errorf("%w: a local image", ErrNotCheckable)
	}
	return named, nil
}
