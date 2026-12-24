package updates

// Recovery of changes that were cut off: an update, a rollback or a
// container edit whose server stopped, or whose host's connection dropped,
// before it could finish or undo what it had begun.
//
// Every such change saves a plan first (pin.go). A plan that began and was
// never marked done is "open": Recover looks at what the host really has and
// puts back what is safe to put back. It never undoes a newer change, and
// when it cannot tell whose change it sees it leaves things alone and says
// so in the job. What it did (or how to finish by hand) is added to the
// job, once.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

const (
	// recoverWithin: jobs older than this are not recovered.
	recoverWithin = 30 * 24 * time.Hour
	// recoverEvery is how often Run tries again while something is left to
	// recover (a host that is offline or busy).
	recoverEvery = 30 * time.Second
	// recoverHostTimeout bounds one pass over one host.
	recoverHostTimeout = 2 * time.Minute
	// recoveryPrefix starts the steps recovery adds to a job.
	recoveryPrefix = "Recovery: "

	// An engine finishes stopping a container although BoxShip is gone, and
	// lists it as running meanwhile. A container that should have been
	// stopped is believed to run only once its stop would be over.
	defaultStopTimeout = 10 * time.Second
	stopMargin         = 15 * time.Second
	maxStopGrace       = 10 * time.Minute
)

// recreateMarkerName is the part docker.Recreate inserts into the old
// container's name while it works ("<name>-bs-old-<8hex>").
const recreateMarkerName = "-bs-old-"

// Plan markers: an update (or rollback) writes planBegin before its first
// change and planDone once it has finished or undone its changes itself.
const (
	planBegin = "begin"
	planDone  = "done"
)

// Holders of a host's job slot that are not jobs.
const (
	maintenanceLock = "maintenance-"
	recoveryLock    = "recovery-"
)

// beginPlan marks the start of one update's changes in j's plan; the
// returned func marks its end (call it when the update has finished or
// undone everything itself; a crash never calls it). After leaveOpen the
// end is not marked, and recovery looks at the update.
func (u *Updater) beginPlan(ctx context.Context, j *JobHandle) (func(), error) {
	u.plans.mu.Lock()
	delete(u.plans.open, j.ID())
	u.plans.mu.Unlock()
	if err := u.addPlan(ctx, j, planEntry{Kind: planBegin}); err != nil {
		return func() {}, err
	}
	return func() {
		if u.isOpen(j) {
			return
		}
		dctx, cancel := detached(ctx, undoTimeout)
		defer cancel()
		if err := u.addPlan(dctx, j, planEntry{Kind: planDone}); err != nil {
			u.cfg.Logger.Warn("update plan: mark done", "job", j.ID(), "err", err)
		}
	}, nil
}

// lockHost takes a host's job lock for maintenance (sweep, forget) or
// recovery without a job, so no update can start on the host meanwhile.
// false when a job (or a global one) runs, or a container of the host is
// being edited.
func (u *Updater) lockHost(hostID, holder string) (release func(), ok bool) {
	js := u.cfg.Jobs
	if js == nil {
		return func() {}, true
	}
	js.mu.Lock()
	defer js.mu.Unlock()
	if js.global != "" || js.hosts[hostID] != "" || (holder == recoveryLock && js.editsLocked(hostID)) {
		return nil, false
	}
	key := holder + newJobID()
	js.hosts[hostID] = key
	return func() {
		js.mu.Lock()
		if js.hosts[hostID] == key {
			delete(js.hosts, hostID)
		}
		js.mu.Unlock()
	}, true
}

// recoverState remembers whether anything may be left to recover, so an
// idle server does not read its jobs every 30 seconds.
type recoverState struct {
	mu   sync.Mutex
	gen  int  // grows whenever a job leaves something open
	idle bool // the last pass left nothing (false until the first one)
}

func (r *recoverState) poke() {
	r.mu.Lock()
	r.gen++
	r.idle = false
	r.mu.Unlock()
}

func (r *recoverState) isIdle() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.idle
}

func (r *recoverState) begin() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gen
}

func (r *recoverState) end(gen int, clean bool) {
	r.mu.Lock()
	r.idle = clean && r.gen == gen
	r.mu.Unlock()
}

// segment is one update of a plan: its entries, without the markers.
type segment struct {
	entries   []planEntry
	end       int  // where a done marker belongs in the plan
	done      bool // the update finished or undid its changes itself
	recovered bool // recovery handled it
}

// segmentsOf splits a plan into its updates (an Update all has several,
// one after the other).
func segmentsOf(plan []planEntry) []segment {
	var out []segment
	for i, e := range plan {
		if e.Kind == planBegin {
			out = append(out, segment{end: i + 1})
			continue
		}
		if len(out) == 0 {
			continue
		}
		s := &out[len(out)-1]
		if e.Kind == planDone {
			s.recovered = e.Recovered
			s.done = !e.Recovered
			continue
		}
		s.entries = append(s.entries, e)
		s.end = i + 1
	}
	return out
}

// needsRecovery reports whether an ended job has an open update.
func needsRecovery(rec store.JobRecord) bool {
	switch JobKind(rec.Kind) {
	case JobContainer, JobRollbackContainer, JobStack, JobRollbackStack, JobHostAll, JobEditContainer:
	default:
		return false
	}
	switch JobStatus(rec.Status) {
	case JobInterrupted, JobFailed, JobRolledBack:
	default:
		return false
	}
	if rec.HostID == "" {
		return false
	}
	open, handled := false, false
	for _, s := range segmentsOf(planOf(rec)) {
		open = open || (!s.done && !s.recovered && len(s.entries) > 0)
		handled = handled || s.recovered
	}
	// Up to 1.21 recovery only added its steps and left the plan open.
	return open && (handled || !hasRecoveryStep(rec))
}

// hasRecoveryStep reports whether recovery wrote a step to a job.
func hasRecoveryStep(rec store.JobRecord) bool {
	var d struct {
		Steps []Step `json:"steps"`
	}
	_ = json.Unmarshal(rec.Detail, &d)
	for _, s := range d.Steps {
		if strings.HasPrefix(s.Text, recoveryPrefix) {
			return true
		}
	}
	return false
}

// Recover handles every ended job with an open update whose host is online
// and free: a container that was stopped or replaced by a new version that
// does not run gets its previous state back, tags and pins go back to what
// the plan saw, and the job says what was done, or how to finish by hand.
// Each update is handled once. Hosts that are offline or busy are left for
// the next pass (Run tries again every 30 seconds while there is one).
func (u *Updater) Recover(ctx context.Context) error {
	if u.cfg.Store == nil || u.cfg.Hosts == nil {
		return nil
	}
	gen := u.recovery.begin()
	recs, err := u.cfg.Store.JobsToRecover(ctx, u.cfg.Now().Add(-recoverWithin))
	if err != nil {
		return err
	}
	since := map[string]time.Time{} // host → its oldest job to recover
	for _, rec := range recs {
		if _, ok := since[rec.HostID]; !ok && needsRecovery(rec) {
			since[rec.HostID] = rec.StartedAt
		}
	}
	var (
		mu    sync.Mutex
		errs  []error
		clean = true
		wg    sync.WaitGroup
	)
	for hostID, from := range since {
		wg.Go(func() { // one host that does not answer holds back no other
			left, err := true, error(nil)
			if release, ok := u.lockHost(hostID, recoveryLock); ok {
				var wait time.Duration
				wait, err = u.recoverHost(ctx, hostID, from)
				left = wait > 0 || err != nil
				release()
			}
			mu.Lock()
			defer mu.Unlock()
			clean = clean && !left
			if err != nil && !errors.Is(err, ErrHostOffline) {
				errs = append(errs, err)
			}
		})
	}
	wg.Wait()
	u.recovery.end(gen, clean)
	return errors.Join(errs...)
}

// recoverFirst finishes what is open on a host before a new change starts
// there: the caller's job holds the host's lock. It waits for an engine that
// may still be stopping container (ID or name, "" = never waits). While a
// container of the host is being edited nothing is recovered. Problems are
// only logged: the new change looks at the host itself.
func (u *Updater) recoverFirst(ctx context.Context, hostID, container string) {
	if u.cfg.Store == nil || u.recovery.isIdle() {
		return
	}
	from := u.cfg.Now().Add(-recoverWithin)
	for {
		recs, err := u.cfg.Store.JobsToRecover(ctx, from)
		if err != nil {
			u.cfg.Logger.Warn("recover before an update", "host", hostID, "err", err)
			return
		}
		var oldest *time.Time
		mine := false
		for _, rec := range recs {
			if rec.HostID != hostID || !needsRecovery(rec) {
				continue
			}
			if oldest == nil {
				oldest = &rec.StartedAt
			}
			for _, e := range planOf(rec) {
				mine = mine || (e.Kind == planContainer && container != "" && (e.Name == container || e.OldID == container))
			}
		}
		if oldest == nil {
			return
		}
		end := func() {}
		if js := u.cfg.Jobs; js != nil {
			var ok bool
			if end, ok = js.beginRecovery(hostID); !ok {
				return // a container is being edited: the next pass does it
			}
		}
		wait, err := u.recoverHost(ctx, hostID, *oldest)
		end()
		if err != nil {
			u.cfg.Logger.Warn("recover before an update", "host", hostID, "err", err)
			return
		}
		if wait <= 0 || !mine {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// coverage is what newer updates touched: recovery leaves it alone.
type coverage struct {
	refs       map[string]bool // tags and pins
	containers map[string]bool // names
}

func (c *coverage) add(entries []planEntry) {
	for _, e := range entries {
		switch e.Kind {
		case planTag, planPin:
			c.refs[e.Ref] = true
		case planContainer:
			c.containers[e.Name] = true
			if e.NewName != "" {
				c.containers[e.NewName] = true
			}
		}
	}
}

// recoverHost handles the open updates of one host, the newest first (an
// older one may have been built upon). The caller holds the host's lock.
// wait > 0: something cannot be decided for that long yet.
func (u *Updater) recoverHost(ctx context.Context, hostID string, from time.Time) (wait time.Duration, err error) {
	ctx, cancel := context.WithTimeout(ctx, recoverHostTimeout)
	defer cancel()
	_, api, err := u.host(ctx, hostID)
	if errors.Is(err, hosts.ErrUnknownHost) {
		return 0, ErrHostOffline
	}
	if err != nil {
		return 0, err
	}
	recs, err := u.cfg.Store.HostJobsSince(ctx, hostID, from)
	if err != nil {
		return 0, err
	}
	newer := &coverage{refs: map[string]bool{}, containers: map[string]bool{}}
	for _, rec := range recs {
		todo := needsRecovery(rec)
		segs := segmentsOf(planOf(rec))
		var handled []segment
		var notes []string
		changed := false
		for i := len(segs) - 1; i >= 0; i-- {
			s := segs[i]
			if s.done {
				newer.add(s.entries)
				continue
			}
			if !todo || s.recovered || len(s.entries) == 0 {
				continue
			}
			var r recovery
			r, err = u.recoverSegment(ctx, api, rec, s.entries, newer)
			if err != nil || r.wait > 0 {
				wait = r.wait
				break
			}
			handled = append(handled, s)
			notes = append(notes, r.notes...)
			changed = changed || !r.fine
		}
		if len(handled) > 0 {
			if serr := u.saveRecovery(ctx, rec, handled, notes, changed); serr != nil {
				return 0, errors.Join(err, serr)
			}
		}
		if err != nil || wait > 0 {
			return wait, err
		}
	}
	return 0, nil
}

// recovery is what became of one open update.
type recovery struct {
	notes []string
	fine  bool          // nothing had been changed and nothing had to be
	wait  time.Duration // undecided: look again after this
}

// isUp reports whether a container state means it runs.
func isUp(state string) bool {
	return state == "running" || state == "paused" || state == "restarting"
}

// unanswered reports whether err came from a host that does not answer (any
// more): the update stays open and is tried again. Any other error is the
// engine's answer, and goes into the job.
func unanswered(ctx context.Context, api docker.API) bool {
	if ctx.Err() != nil {
		return true
	}
	_, err := api.Ping(ctx)
	return err != nil
}

// recoverSegment undoes (or explains) one open update. An error means the
// host stopped answering; nothing is recorded then and the next pass
// starts again from what it finds.
func (u *Updater) recoverSegment(ctx context.Context, api docker.API, rec store.JobRecord, plan []planEntry, newer *coverage) (recovery, error) {
	var ce *planEntry
	var tags, pins []planEntry
	newID := ""
	for i := range plan {
		switch plan[i].Kind {
		case planContainer:
			ce = &plan[i]
		case planCreated:
			newID = plan[i].NewID
		case planTag:
			tags = append(tags, plan[i])
		case planPin:
			pins = append(pins, plan[i])
		}
	}
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return recovery{}, fmt.Errorf("list containers: %w", err)
	}
	undoTags := func(r recovery) (recovery, error) {
		notes, err := u.recoverTags(ctx, api, rec.HostID, tags, pins, list, newer)
		r.notes = append(r.notes, notes...)
		r.fine = r.fine && len(notes) == 0
		return r, err
	}

	if ce == nil {
		r := recovery{notes: []string{"no container had been replaced by BoxShip yet"}}
		if r, err = undoTags(r); err != nil {
			return r, err
		}
		if kind := JobKind(rec.Kind); len(tags) > 0 && (kind == JobStack || kind == JobRollbackStack || kind == JobHostAll) {
			r.notes = append(r.notes, "deploy the stack again to be sure that every service runs the image its tag names")
		}
		return r, nil
	}

	what := "update"
	if JobKind(rec.Kind) == JobEditContainer {
		what = "edit"
	}
	name := ce.Name // the new container's name
	if ce.NewName != "" {
		name = ce.NewName
	}
	// old: the previous container, moved aside. same: the previous container,
	// not moved. cur: another one under the new name.
	var old, same, cur *docker.ContainerSummary
	for i := range list {
		c := &list[i]
		switch {
		case c.ID == ce.OldID && strings.HasPrefix(c.Name, ce.Name+recreateMarkerName):
			old = c
		case c.ID == ce.OldID:
			same = c
		case c.Name == name:
			cur = c
		}
	}
	for i := range list { // an edit renames, and someone took the old name
		if c := &list[i]; c.Name == ce.Name && c != same && name != ce.Name {
			cur, name = c, ce.Name
		}
	}
	keptAs := ""
	if old != nil {
		keptAs = old.Name
	}
	goBack := fmt.Sprintf("docker rename %s %s && docker start %s", keptAs, ce.Name, ce.Name)
	if cur != nil {
		goBack = fmt.Sprintf("docker rm -f %s && %s", name, goBack)
	}
	if len(tags) > 0 && ce.Before != "" {
		goBack += fmt.Sprintf(" && docker tag %s %s", ce.Before, tags[len(tags)-1].Ref)
	}

	switch {
	case newer.containers[ce.Name]:
		r := recovery{notes: []string{fmt.Sprintf("a later change of %s has finished: nothing was undone", ce.Name)}}
		if old != nil {
			r.notes = append(r.notes, fmt.Sprintf("the container from before is still there, stopped, as %s. To remove it: docker rm %s", keptAs, keptAs))
		}
		return r, nil

	case old != nil && cur != nil && isUp(cur.State) && !(cur.ID == newID && cur.State == "restarting"):
		// Something runs under the name: the user decides.
		return recovery{notes: []string{fmt.Sprintf("the %s of %s stopped before it was finished, and a container runs as %s; the previous container is kept stopped as %s. "+
			"To keep what runs now: docker rm %s. To go back: %s", what, ce.Name, name, keptAs, keptAs, goBack)}}, nil

	case old != nil:
		if cur != nil {
			// Only the container this update made is removed: known by its ID,
			// or never started and made from the update's image.
			ours := cur.ID == newID || (newID == "" && cur.State == "created" && (ce.After == "" || cur.ImageID == ce.After))
			if !ours {
				return recovery{notes: []string{fmt.Sprintf("another container is named %s now, so nothing was changed; the previous one is kept stopped as %s. To go back: %s",
					name, keptAs, goBack)}}, nil
			}
			// Without force: one that was started in the meantime stays.
			if err := api.RemoveContainer(ctx, cur.ID, cur.State == "restarting", false); err != nil && !errors.Is(err, docker.ErrNotFound) {
				if unanswered(ctx, api) {
					return recovery{}, fmt.Errorf("remove the new container: %w", err)
				}
				return recovery{notes: []string{fmt.Sprintf("the new container %s could not be removed (%v); the previous one is kept as %s. To go back: %s",
					name, err, keptAs, goBack)}}, nil
			}
			list = withoutContainer(list, cur.ID)
		}
		if err := api.RenameContainer(ctx, old.ID, ce.Name); err != nil {
			if unanswered(ctx, api) {
				return recovery{}, fmt.Errorf("rename the previous container back: %w", err)
			}
			return recovery{notes: []string{fmt.Sprintf("the previous container is kept as %s and could not be renamed back (%v): docker rename %s %s && docker start %s",
				keptAs, err, keptAs, ce.Name, ce.Name)}}, nil
		}
		r := recovery{notes: []string{fmt.Sprintf("the previous container %s was restored", ce.Name)}}
		if ce.WasRunning && !isUp(old.State) {
			note, err := startAgain(ctx, api, old.ID, ce.Name)
			if err != nil {
				return recovery{}, err
			}
			if note != "" {
				r.notes = append(r.notes, note)
			}
		}
		return undoTags(r)

	case same != nil && !ce.WasRunning:
		return undoTags(recovery{fine: true, notes: []string{fmt.Sprintf("%s had not been replaced yet", ce.Name)}})

	case same != nil && isUp(same.State):
		if wait := u.stopGrace(ctx, api, rec, same.ID); wait > 0 {
			return recovery{wait: wait}, nil
		}
		return undoTags(recovery{fine: true, notes: []string{fmt.Sprintf("%s had not been replaced yet and is running", ce.Name)}})

	case same != nil:
		d, err := api.InspectContainer(ctx, same.ID)
		if err != nil && !errors.Is(err, docker.ErrNotFound) {
			return recovery{}, fmt.Errorf("inspect %s: %w", ce.Name, err)
		}
		if err == nil && ce.StartedAt != nil && !d.State.StartedAt.Equal(*ce.StartedAt) &&
			rec.EndedAt != nil && d.State.StartedAt.After(*rec.EndedAt) {
			return undoTags(recovery{notes: []string{fmt.Sprintf("%s had not been replaced yet. It was started and stopped again since, so it was left stopped", ce.Name)}})
		}
		note, err := startAgain(ctx, api, same.ID, ce.Name)
		if err != nil {
			return recovery{}, err
		}
		if note == "" {
			note = fmt.Sprintf("%s had been stopped but not replaced; it was started again", ce.Name)
		}
		return undoTags(recovery{notes: []string{note}})

	case cur != nil && (cur.ID == newID || (ce.After != "" && cur.ImageID == ce.After)):
		note := fmt.Sprintf("the %s of %s had finished", what, ce.Name)
		if what == "update" {
			if r := u.rollbackFor(ctx, rec.HostID, store.RollbackContainer, ce.Name, ""); r == nil || r.NewImageID != ce.After {
				note += "; no rollback is kept for it"
			}
		}
		return recovery{notes: []string{note}}, nil
	}
	note := fmt.Sprintf("the state of %s is unclear, so nothing was changed: check it", ce.Name)
	if len(tags) > 0 && ce.Before != "" {
		ref := tags[len(tags)-1].Ref
		note += fmt.Sprintf(", and point %s back to %s if needed (docker tag %s %s)", ref, ce.Before, ce.Before, ref)
	}
	return recovery{notes: []string{note}}, nil
}

// withoutContainer returns list without container id.
func withoutContainer(list []docker.ContainerSummary, id string) []docker.ContainerSummary {
	out := make([]docker.ContainerSummary, 0, len(list))
	for _, c := range list {
		if c.ID != id {
			out = append(out, c)
		}
	}
	return out
}

// startAgain starts a container recovery put back. The note is the engine's
// refusal; the error says the host stopped answering.
func startAgain(ctx context.Context, api docker.API, id, name string) (note string, err error) {
	if err := api.ContainerAction(ctx, id, docker.Start); err != nil {
		if unanswered(ctx, api) {
			return "", fmt.Errorf("start %s: %w", name, err)
		}
		return fmt.Sprintf("the previous container %s did not start: %v. To try again: docker start %s", name, err, name), nil
	}
	return "", nil
}

// stopGrace is how much longer the engine may be busy stopping container id
// for a job that has ended: its stop timeout counts from the job's end at
// the latest.
func (u *Updater) stopGrace(ctx context.Context, api docker.API, rec store.JobRecord, id string) time.Duration {
	if rec.EndedAt == nil {
		return 0
	}
	limit := defaultStopTimeout
	if req, err := api.CreateRequestOf(ctx, id); err == nil && req.Config != nil && req.Config.StopTimeout != nil {
		limit = time.Duration(*req.Config.StopTimeout) * time.Second
		if limit < 0 { // -1: the engine waits for ever
			limit = maxStopGrace
		}
	}
	// A job's end is stored in whole seconds.
	return min(limit+stopMargin, maxStopGrace) - u.cfg.Now().Sub(*rec.EndedAt)
}

// recoverTags puts an update's tags and pins back, except what a newer
// update moved and what is in use: when a container already runs the new
// image from the tag (the update got that far, or someone deployed it
// since), moving the tag back would make a later deploy go back unasked.
func (u *Updater) recoverTags(ctx context.Context, api docker.API, hostID string, tags, pins []planEntry, list []docker.ContainerSummary, newer *coverage) ([]string, error) {
	var notes []string
	left := false
	for i := len(tags) - 1; i >= 0; i-- {
		e := tags[i]
		if e.Before == e.After {
			continue
		}
		if newer.refs[e.Ref] {
			notes = append(notes, fmt.Sprintf("a later update used %s: it was left as it is", e.Ref))
			continue
		}
		cur, err := tagTarget(ctx, api, e.Ref)
		if err != nil && unanswered(ctx, api) {
			return nil, err
		}
		if err == nil && cur == e.Before {
			continue // never moved, or back already
		}
		if user := usesImage(list, e); user != "" {
			left = true
			note := fmt.Sprintf("%s already uses the image %s was moved to: the tag was left as it is", user, e.Ref)
			if e.Before != "" {
				note += fmt.Sprintf(". To go back: docker tag %s %s, then recreate it", e.Before, e.Ref)
			}
			notes = append(notes, note)
			continue
		}
		if err := restoreTag(ctx, api, e.Ref, e.Before, e.After); err != nil {
			if !errors.Is(err, errTagChanged) && unanswered(ctx, api) {
				return nil, fmt.Errorf("put %s back: %w", e.Ref, err)
			}
			notes = append(notes, fmt.Sprintf("%s could not be put back: %v", e.Ref, err))
			continue
		}
		notes = append(notes, fmt.Sprintf("%s was put back", e.Ref))
	}
	if left {
		return notes, nil // the pins keep the image to go back to
	}
	recorded := map[string]string{} // rollback tag → the image its record keeps
	if rs, err := u.cfg.Store.Rollbacks(ctx, hostID); err == nil {
		for _, r := range rs {
			recorded[r.RollbackTag] = r.OldImageID
		}
	}
	for i := len(pins) - 1; i >= 0; i-- {
		e := pins[i]
		if newer.refs[e.Ref] || recorded[e.Ref] == e.After {
			continue
		}
		if err := restoreTag(ctx, api, e.Ref, e.Before, e.After); err != nil && !errors.Is(err, errTagChanged) && unanswered(ctx, api) {
			return nil, fmt.Errorf("put %s back: %w", e.Ref, err)
		}
	}
	return notes, nil
}

// usesImage returns the name of a container that uses the image a tag was
// moved to, from that tag ("" when none does).
func usesImage(list []docker.ContainerSummary, tag planEntry) string {
	for _, c := range list {
		if c.ImageID == tag.After && NormalizeRef(c.Image) == tag.Ref {
			return c.Name
		}
	}
	return ""
}

// saveRecovery marks the handled updates of a job as done and adds the
// notes to its steps, and to its error unless nothing had been changed.
func (u *Updater) saveRecovery(ctx context.Context, rec store.JobRecord, handled []segment, notes []string, changed bool) error {
	var d map[string]json.RawMessage
	if json.Unmarshal(rec.Detail, &d) != nil || d == nil {
		d = map[string]json.RawMessage{}
	}
	if _, ok := d["plan"]; ok {
		plan := planOf(rec)
		for _, s := range handled { // the last one first: the earlier positions stay valid
			plan = append(plan[:s.end:s.end], append([]planEntry{{Kind: planDone, Recovered: true}}, plan[s.end:]...)...)
		}
		raw, err := json.Marshal(plan)
		if err != nil {
			return err
		}
		d["plan"] = raw
	}
	var steps []Step
	_ = json.Unmarshal(d["steps"], &steps)
	at := u.cfg.Now().UTC()
	for _, n := range notes {
		steps = append(steps, Step{At: at, Level: LevelWarn, Text: truncateText(recoveryPrefix + n)})
	}
	for {
		raw, err := json.Marshal(steps)
		if err != nil {
			return err
		}
		d["steps"] = raw
		if rec.Detail, err = json.Marshal(d); err != nil {
			return err
		}
		if len(rec.Detail) <= store.MaxJobDetail || len(steps) <= len(notes) {
			break
		}
		steps = steps[min(len(steps)/2+1, len(steps)-len(notes)):] // keep the newest
	}
	interrupted := JobStatus(rec.Status) == JobInterrupted
	if changed || interrupted {
		msg := "looked at again when the host answered: "
		if interrupted {
			msg = "the server stopped during the update; "
			if JobKind(rec.Kind) == JobEditContainer {
				msg = "the server stopped during the edit; "
			}
		}
		msg += strings.Join(notes, "; ")
		if rec.Error != "" {
			msg = rec.Error + "; " + msg
		}
		rec.Error = truncateText(msg)
	}
	if err := u.cfg.Store.SaveJob(ctx, rec); err != nil {
		return err
	}
	u.cfg.Logger.Info("recovered an unfinished update", "job", rec.ID, "host", rec.HostID, "target", rec.Target, "result", strings.Join(notes, "; "))
	if u.cfg.Jobs != nil {
		u.cfg.Jobs.tell(JobEvent{Ended: true, ID: rec.ID, Kind: JobKind(rec.Kind), HostID: rec.HostID})
	}
	return nil
}
