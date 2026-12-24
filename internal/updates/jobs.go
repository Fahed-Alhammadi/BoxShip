package updates

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

// Job limits.
const (
	MaxSteps       = 300     // steps kept per job (the first ones and the newest)
	MaxStepText    = 1 << 10 // bytes per step
	MaxJobItems    = 500     // items per host-all / agents-all job
	KeepJobs       = 500     // jobs kept in the database
	headSteps      = 20      // steps always kept at the start
	saveEvery      = 5 * time.Second
	persistTimeout = 10 * time.Second
)

// Lock refusals (409 in the API).
var (
	// ErrHostBusy: the host already has a running job.
	ErrHostBusy = errors.New("an update is already running on this host")
	// ErrSelfUpdateBusy: a BoxShip update (server or all agents) runs
	// and blocks every other job.
	ErrSelfUpdateBusy = errors.New("a BoxShip update is running")
	// ErrUpdatesRunning: a BoxShip update cannot start while other
	// updates run.
	ErrUpdatesRunning = errors.New("other updates are running: try again when they end")
	// ErrRecovering: an interrupted update of the host is being undone.
	// (errors.Is ErrHostBusy).
	ErrRecovering error = recoveringError{}
	// ErrJobNotFound: no such job.
	ErrJobNotFound = errors.New("job not found")
)

type recoveringError struct{}

func (recoveringError) Error() string {
	return "BoxShip is finishing an interrupted update on this host: try again in a moment"
}
func (recoveringError) Is(target error) bool { return target == ErrHostBusy }

// JobsConfig configures NewJobs.
type JobsConfig struct {
	Store  *store.Store // nil: memory only (tests)
	Logger *slog.Logger
	Now    func() time.Time // nil: time.Now
	// SaveEvery is how often a running job with new steps is saved (0 means
	// 5 s). Tests shorten it.
	SaveEvery time.Duration
	// Keep is how many jobs the database keeps (0 means KeepJobs).
	Keep int
}

// Jobs is the registry of update jobs: one running job per host, BoxShip's
// own updates lock everything, and every job is saved at start, at
// the end and every SaveEvery while it runs.
type Jobs struct {
	cfg JobsConfig

	mu      sync.Mutex
	running map[string]*JobHandle // by job ID: running and handed-over jobs
	hosts   map[string]string     // host ID → running job ID
	edits   map[string]string     // running container edits: job ID → host ID
	// recovering: hosts whose running job recovers earlier changes right now.
	recovering map[string]bool
	global     string // the running global job's ID
	watch      []func(JobEvent)
}

// JobEvent says a job started or ended (Watch).
type JobEvent struct {
	Ended  bool
	ID     string
	Kind   JobKind
	HostID string
}

// Watch registers fn, called after a job is saved as started and after it
// ended. It must not block.
func (js *Jobs) Watch(fn func(JobEvent)) {
	js.mu.Lock()
	defer js.mu.Unlock()
	js.watch = append(js.watch, fn)
}

func (js *Jobs) tell(ev JobEvent) {
	js.mu.Lock()
	fns := append([]func(JobEvent){}, js.watch...)
	js.mu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// NewJobs returns a job registry. Call Init once at server start.
func NewJobs(c JobsConfig) *Jobs {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.SaveEvery <= 0 {
		c.SaveEvery = saveEvery
	}
	if c.Keep <= 0 {
		c.Keep = KeepJobs
	}
	return &Jobs{cfg: c, running: map[string]*JobHandle{}, hosts: map[string]string{}, edits: map[string]string{}, recovering: map[string]bool{}}
}

// Init runs at server start: jobs left 'running' by an earlier process
// become 'interrupted' ('handed-over' server jobs are left for the
// self-update collector), and only the newest jobs are kept.
func (js *Jobs) Init(ctx context.Context) error {
	if js.cfg.Store == nil {
		return nil
	}
	n, err := js.cfg.Store.InterruptRunningJobs(ctx, js.cfg.Now())
	if err != nil {
		return fmt.Errorf("interrupt update jobs: %w", err)
	}
	if n > 0 {
		js.cfg.Logger.Warn("update jobs interrupted by the last stop", "count", n)
	}
	return js.Prune(ctx)
}

// Prune keeps only the newest jobs, and those that still have something to
// recover (a host that has been offline since).
func (js *Jobs) Prune(ctx context.Context) error {
	if js.cfg.Store == nil {
		return nil
	}
	recs, err := js.cfg.Store.JobsToRecover(ctx, js.cfg.Now().Add(-recoverWithin))
	if err != nil {
		return fmt.Errorf("jobs to recover: %w", err)
	}
	var hold []string
	for _, rec := range recs {
		if needsRecovery(rec) {
			hold = append(hold, rec.ID)
		}
	}
	return js.cfg.Store.PruneJobs(ctx, js.cfg.Keep, hold...)
}

// Start registers and saves a new running job. hostID is required except
// for agents-all. It fails with ErrHostBusy, ErrSelfUpdateBusy or
// ErrUpdatesRunning when the locks are held.
func (js *Jobs) Start(ctx context.Context, kind JobKind, hostID, target string, userID int64) (*JobHandle, error) {
	return js.StartChecked(ctx, kind, hostID, target, userID, nil)
}

// StartChecked is Start with a check that runs once the locks are taken
// and before anything is saved: when check fails, the locks are released,
// no job is left behind and its error is returned. nil check: Start.
func (js *Jobs) StartChecked(ctx context.Context, kind JobKind, hostID, target string, userID int64, check func(ctx context.Context) error) (*JobHandle, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("unknown job kind %q", kind)
	}
	if hostID == "" && kind != JobAgentsAll {
		return nil, errors.New("a job needs a host")
	}
	js.mu.Lock()
	switch {
	case js.global != "":
		js.mu.Unlock()
		return nil, ErrSelfUpdateBusy
	case kind.Global() && len(js.hosts)+len(js.edits) > 0, kind == JobAgent && js.editsLocked(hostID):
		js.mu.Unlock()
		return nil, ErrUpdatesRunning
	case !kind.Global() && js.hosts[hostID] != "":
		recovering := strings.HasPrefix(js.hosts[hostID], recoveryLock)
		js.mu.Unlock()
		if recovering {
			return nil, ErrRecovering
		}
		return nil, ErrHostBusy
	}
	h := &JobHandle{js: js, done: make(chan struct{}), job: Job{
		ID: newJobID(), Kind: kind, HostID: hostID, Target: target, Status: JobRunning,
		Steps: []Step{}, StartedBy: userID, StartedAt: js.cfg.Now().UTC(),
	}}
	js.running[h.job.ID] = h
	if kind.Global() {
		js.global = h.job.ID
	} else {
		js.hosts[hostID] = h.job.ID
	}
	js.mu.Unlock()

	if check != nil {
		if err := check(ctx); err != nil {
			js.release(h)
			return nil, err
		}
	}
	if err := h.save(ctx); err != nil {
		js.release(h)
		return nil, err
	}
	go h.saveLoop()
	js.tell(JobEvent{ID: h.job.ID, Kind: kind, HostID: hostID})
	return h, nil
}

// editsLocked reports whether a container of hostID is being edited.
// Caller holds js.mu.
func (js *Jobs) editsLocked(hostID string) bool {
	for _, h := range js.edits {
		if h == hostID {
			return true
		}
	}
	return false
}

// startEdit registers and saves an edit of one container. Edits do not take
// the host's slot (several may run, also beside an update of something
// else), but a BoxShip update of the server or of the host's agent and the
// recovery of the host exclude them, both ways.
func (js *Jobs) startEdit(ctx context.Context, hostID, target string, userID int64) (*JobHandle, error) {
	js.mu.Lock()
	holder := js.hosts[hostID]
	agentUpdate := js.running[holder] != nil && js.running[holder].job.Kind == JobAgent
	switch {
	case js.global != "", agentUpdate:
		js.mu.Unlock()
		return nil, ErrSelfUpdateBusy
	case strings.HasPrefix(holder, recoveryLock), js.recovering[hostID]:
		js.mu.Unlock()
		return nil, ErrRecovering
	}
	h := &JobHandle{js: js, done: make(chan struct{}), job: Job{
		ID: newJobID(), Kind: JobEditContainer, HostID: hostID, Target: target, Status: JobRunning,
		Steps: []Step{}, StartedBy: userID, StartedAt: js.cfg.Now().UTC(),
	}}
	js.running[h.job.ID] = h
	js.edits[h.job.ID] = hostID
	js.mu.Unlock()
	if err := h.save(ctx); err != nil {
		js.release(h)
		return nil, err
	}
	return h, nil
}

// beginRecovery marks hostID while the job that holds its slot recovers what
// earlier changes left open there: no edit starts meanwhile (startEdit).
// false when an edit runs, whose half-done state must not be taken for an
// interrupted one.
func (js *Jobs) beginRecovery(hostID string) (end func(), ok bool) {
	js.mu.Lock()
	defer js.mu.Unlock()
	if js.editsLocked(hostID) || js.recovering[hostID] {
		return nil, false
	}
	js.recovering[hostID] = true
	return func() {
		js.mu.Lock()
		delete(js.recovering, hostID)
		js.mu.Unlock()
	}, true
}

// discard ends a job that has nothing to tell: its row is deleted.
func (js *Jobs) discard(h *JobHandle) {
	if js.cfg.Store != nil {
		h.saveMu.Lock()
		ctx, cancel := context.WithTimeout(context.Background(), persistTimeout)
		err := js.cfg.Store.DeleteJob(ctx, h.job.ID)
		cancel()
		h.saveMu.Unlock()
		if err != nil {
			js.cfg.Logger.Warn("delete finished edit", "job", h.job.ID, "err", err)
			h.finish(JobDone, nil, false) // kept, but nothing to recover
			return
		}
	}
	h.mu.Lock()
	ended := h.ended
	h.ended = true
	h.mu.Unlock()
	js.release(h)
	if !ended {
		close(h.done)
	}
}

// release drops h's locks.
func (js *Jobs) release(h *JobHandle) {
	js.mu.Lock()
	defer js.mu.Unlock()
	delete(js.running, h.job.ID)
	delete(js.edits, h.job.ID)
	if js.global == h.job.ID {
		js.global = ""
	}
	if js.hosts[h.job.HostID] == h.job.ID {
		delete(js.hosts, h.job.HostID)
	}
}

// Get returns a job: a running one from memory, others from the database.
func (js *Jobs) Get(ctx context.Context, id string) (Job, error) {
	js.mu.Lock()
	h := js.running[id]
	js.mu.Unlock()
	if h != nil {
		return h.Snapshot(), nil
	}
	if js.cfg.Store == nil {
		return Job{}, ErrJobNotFound
	}
	rec, err := js.cfg.Store.Job(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Job{}, ErrJobNotFound
	}
	if err != nil {
		return Job{}, err
	}
	return jobFromRecord(rec), nil
}

// HostJobs returns the newest jobs of a host, newest first (running jobs
// as they are now).
func (js *Jobs) HostJobs(ctx context.Context, hostID string, limit int) ([]Job, error) {
	if js.cfg.Store == nil {
		return js.memoryJobs(func(j Job) bool { return j.HostID == hostID }), nil
	}
	recs, err := js.cfg.Store.HostJobs(ctx, hostID, limit)
	if err != nil {
		return nil, err
	}
	return js.fromRecords(recs), nil
}

// RecentJobs returns the newest jobs of the given kinds (all when none).
func (js *Jobs) RecentJobs(ctx context.Context, limit int, kinds ...JobKind) ([]Job, error) {
	if js.cfg.Store == nil {
		return js.memoryJobs(func(j Job) bool {
			if len(kinds) == 0 {
				return true
			}
			for _, k := range kinds {
				if j.Kind == k {
					return true
				}
			}
			return false
		}), nil
	}
	ks := make([]string, len(kinds))
	for i, k := range kinds {
		ks[i] = string(k)
	}
	recs, err := js.cfg.Store.RecentJobs(ctx, limit, ks...)
	if err != nil {
		return nil, err
	}
	return js.fromRecords(recs), nil
}

func (js *Jobs) fromRecords(recs []store.JobRecord) []Job {
	out := make([]Job, 0, len(recs))
	for _, r := range recs {
		js.mu.Lock()
		h := js.running[r.ID]
		js.mu.Unlock()
		if h != nil {
			if h.job.Kind != JobEditContainer { // not an update: shown only when it went wrong
				out = append(out, h.Snapshot())
			}
			continue
		}
		out = append(out, jobFromRecord(r))
	}
	return out
}

func (js *Jobs) memoryJobs(keep func(Job) bool) []Job {
	js.mu.Lock()
	defer js.mu.Unlock()
	var out []Job
	for _, h := range js.running {
		if j := h.Snapshot(); keep(j) {
			out = append(out, j)
		}
	}
	return out
}

// Running returns the running job of a host (or the running global job),
// if any.
func (js *Jobs) Running(hostID string) (Job, bool) {
	js.mu.Lock()
	id := js.hosts[hostID]
	if id == "" {
		id = js.global
	}
	h := js.running[id]
	js.mu.Unlock()
	if h == nil {
		return Job{}, false
	}
	return h.Snapshot(), true
}

// Complete finishes a handed-over job (the self-update collector): the one
// in memory, or the saved one after a restart. Only a handed-over job can
// be completed this way.
func (js *Jobs) Complete(ctx context.Context, id string, status JobStatus, errText string) error {
	if !status.Final() {
		return fmt.Errorf("status %q does not end a job", status)
	}
	js.mu.Lock()
	h := js.running[id]
	js.mu.Unlock()
	if h != nil {
		h.mu.Lock()
		handed := h.job.Status == JobHandedOver
		h.mu.Unlock()
		if !handed {
			return fmt.Errorf("job %s is not handed over", id)
		}
		var err error
		if errText != "" {
			err = errors.New(errText)
		}
		h.finish(status, err, true)
		return nil
	}
	if js.cfg.Store == nil {
		return ErrJobNotFound
	}
	rec, err := js.cfg.Store.Job(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return ErrJobNotFound
	}
	if err != nil {
		return err
	}
	if rec.Status != string(JobHandedOver) {
		return fmt.Errorf("job %s is not handed over", id)
	}
	j := jobFromRecord(rec)
	now := js.cfg.Now().UTC()
	j.Status, j.Error, j.EndedAt = status, truncateText(errText), &now
	return js.cfg.Store.SaveJob(ctx, recordOf(j))
}

// HandedOverJobs returns the saved jobs in 'handed-over' (oldest first).
func (js *Jobs) HandedOverJobs(ctx context.Context) ([]Job, error) {
	if js.cfg.Store == nil {
		return js.memoryJobs(func(j Job) bool { return j.Status == JobHandedOver }), nil
	}
	recs, err := js.cfg.Store.JobsWithStatus(ctx, string(JobHandedOver))
	if err != nil {
		return nil, err
	}
	return js.fromRecords(recs), nil
}

// JobHandle is a running job. Its methods are safe for concurrent use.
type JobHandle struct {
	js   *Jobs
	done chan struct{}

	part, parts int // the stage's current part (Portion); guarded by mu

	// saveMu is held from taking a snapshot until it is saved, so an older
	// snapshot is never written over a newer one. Taken before mu, never
	// while holding it.
	saveMu sync.Mutex

	mu      sync.Mutex
	job     Job
	dropped int  // steps left out between the head and the tail
	dirty   bool // steps or items changed since the last save
	ended   bool
	onEnd   []func() // run once when the job ends, before it shows as ended
}

// OnEnd registers f to run when the job ends, before its final status is
// visible: locks a caller holds for the job (a stack's operation lock) are
// free by the time anyone sees the job done. f must be safe to call more
// than once if the caller also runs it itself (use sync.OnceFunc).
func (h *JobHandle) OnEnd(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onEnd = append(h.onEnd, f)
}

// ID is the job's ID.
func (h *JobHandle) ID() string { return h.job.ID }

// Done is closed when the job ends (Finish, or Complete after a hand-over).
func (h *JobHandle) Done() <-chan struct{} { return h.done }

// Snapshot returns a copy of the job as it is now.
func (h *JobHandle) Snapshot() Job {
	h.mu.Lock()
	defer h.mu.Unlock()
	j := h.job
	j.Steps = append([]Step(nil), h.job.Steps...)
	j.Items = append([]JobItem(nil), h.job.Items...)
	for i := range j.Items {
		j.Items[i].Services = append([]JobService(nil), j.Items[i].Services...)
	}
	j.Plan = append(json.RawMessage(nil), h.job.Plan...)
	if p := h.job.Progress; p != nil {
		c := *p
		if p.Percent != nil {
			n := *p.Percent
			c.Percent = &n
		}
		j.Progress = &c
	}
	return j
}

// Stage says the job is at stage step of steps, doing label. The
// stage's own progress starts unknown; Portion and StageProgress fill it.
func (h *JobHandle) Stage(step, steps int, label string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ended {
		return
	}
	h.job.Progress = &Progress{Step: step, Steps: steps, Label: truncateText(label)}
	h.part, h.parts = 0, 1
}

// Portion says the stage is at part i (0-based) of n equal parts, so a
// stage that downloads several images counts them all.
func (h *JobHandle) Portion(i, n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n < 1 || i < 0 || i >= n {
		return
	}
	h.part, h.parts = i, n
}

// StageProgress reports how much of the stage's current part is done:
// fraction 0-1, and the bytes downloaded so far when known. The shown
// percentage never goes back within a stage.
func (h *JobHandle) StageProgress(fraction float64, done, total int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.job.Progress
	if h.ended || p == nil {
		return
	}
	fraction = min(max(fraction, 0), 1)
	parts := max(h.parts, 1)
	pct := int((float64(h.part) + fraction) / float64(parts) * 100)
	if p.Percent != nil && pct < *p.Percent {
		pct = *p.Percent
	}
	p.Percent = &pct
	p.DoneBytes, p.TotalBytes = max(done, 0), max(total, 0)
}

// SetPlan stores raw as the job's undo plan and saves the job before
// returning, so the plan is on disk before the first change it describes.
func (h *JobHandle) SetPlan(ctx context.Context, raw json.RawMessage) error {
	h.mu.Lock()
	h.job.Plan = append(json.RawMessage(nil), raw...)
	h.mu.Unlock()
	return h.save(ctx)
}

// Log adds a step. The text is cut to MaxStepText bytes. Never pass a
// secret: stacks.Auth and docker.AuthConfig redact themselves when
// formatted, but a raw password string would not.
func (h *JobHandle) Log(level, format string, args ...any) {
	switch level {
	case LevelInfo, LevelWarn, LevelError:
	default:
		level = LevelInfo
	}
	text := truncateText(fmt.Sprintf(format, args...))
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ended {
		return
	}
	step := Step{At: h.js.cfg.Now().UTC(), Level: level, Text: text}
	if len(h.job.Steps) >= MaxSteps {
		// Keep the head, one marker (in place of the first dropped step),
		// and the newest steps.
		if h.dropped == 0 {
			h.dropped = 1
			h.job.Steps[headSteps] = Step{At: h.job.Steps[headSteps].At, Level: LevelInfo}
		}
		h.job.Steps = append(h.job.Steps[:headSteps+1], h.job.Steps[headSteps+2:]...)
		h.dropped++
		h.job.Steps[headSteps].Text = fmt.Sprintf("… %d lines left out", h.dropped)
	}
	h.job.Steps = append(h.job.Steps, step)
	h.dirty = true
}

// SetItems sets the items of a host-all or agents-all job (at most
// MaxJobItems); items without a status are pending.
func (h *JobHandle) SetItems(items []JobItem) {
	if len(items) > MaxJobItems {
		items = items[:MaxJobItems]
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.job.Items = append([]JobItem(nil), items...)
	for i := range h.job.Items {
		if h.job.Items[i].Status == "" {
			h.job.Items[i].Status = JobPending
		}
	}
	h.dirty = true
}

// SetItem updates item i's status and error.
func (h *JobHandle) SetItem(i int, status JobStatus, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i < 0 || i >= len(h.job.Items) {
		return
	}
	h.job.Items[i].Status = status
	h.job.Items[i].Error = ""
	if err != nil {
		h.job.Items[i].Error = truncateText(err.Error())
	}
	h.dirty = true
}

// SetItemImages records what item i changed: the image IDs before and
// after (containers) or its services (stacks).
func (h *JobHandle) SetItemImages(i int, previous, next string, services []JobService) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i < 0 || i >= len(h.job.Items) {
		return
	}
	it := &h.job.Items[i]
	it.PreviousImage, it.NewImage = previous, next
	it.Services = append([]JobService(nil), services...)
	h.dirty = true
}

// Finish ends the job with status (done, failed, rolled-back,
// interrupted) and err (shown as the job's error), saves it and releases
// its locks. Finish with JobHandedOver saves the job as handed over and
// keeps the locks until Complete. Only the first call counts, so a
// deferred Finish is a safe fallback.
func (h *JobHandle) Finish(status JobStatus, err error) {
	if status == JobHandedOver {
		h.mu.Lock()
		if h.ended || h.job.Status != JobRunning {
			h.mu.Unlock()
			return
		}
		h.job.Status = JobHandedOver
		h.dirty = false
		h.mu.Unlock()
		h.persist()
		return
	}
	if !status.Final() {
		status = JobFailed
	}
	h.mu.Lock()
	handed := h.job.Status == JobHandedOver
	h.mu.Unlock()
	if handed {
		return // only Complete ends a handed-over job
	}
	h.finish(status, err, false)
}

func (h *JobHandle) finish(status JobStatus, err error, fromHandOver bool) {
	h.mu.Lock()
	if h.ended || (h.job.Status == JobHandedOver) != fromHandOver {
		h.mu.Unlock()
		return
	}
	h.ended = true
	hooks := h.onEnd
	h.onEnd = nil
	h.mu.Unlock()
	// Free everything the job holds first (the caller's locks, then the
	// host and global slots), and only then show it as ended: whoever sees
	// the job done can start the next operation at once. Meanwhile Get
	// reads the saved record, which still says running.
	for _, f := range hooks {
		f()
	}
	h.js.release(h)
	h.mu.Lock()
	now := h.js.cfg.Now().UTC()
	h.job.Status, h.job.EndedAt = status, &now
	h.job.Progress = nil
	if err != nil {
		h.job.Error = truncateText(err.Error())
	}
	h.mu.Unlock()
	h.persist()
	close(h.done)
	h.js.tell(JobEvent{Ended: true, ID: h.job.ID, Kind: h.job.Kind, HostID: h.job.HostID})
}

// persist saves the job now, detached from any request.
func (h *JobHandle) persist() {
	h.saveMu.Lock() // before the timeout starts: another save may be waiting for the database
	defer h.saveMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), persistTimeout)
	defer cancel()
	if err := h.saveLocked(ctx); err != nil {
		h.js.cfg.Logger.Error("save update job", "job", h.job.ID, "err", err)
	}
}

// save writes the job to the database.
func (h *JobHandle) save(ctx context.Context) error {
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	return h.saveLocked(ctx)
}

// saveLocked is save for a caller that holds saveMu.
func (h *JobHandle) saveLocked(ctx context.Context) error {
	if h.js.cfg.Store == nil {
		return nil
	}
	return h.js.cfg.Store.SaveJob(ctx, recordOf(h.Snapshot()))
}

// saveLoop saves the running job every SaveEvery while it has changes.
func (h *JobHandle) saveLoop() {
	t := time.NewTicker(h.js.cfg.SaveEvery)
	defer t.Stop()
	for {
		select {
		case <-h.done:
			return
		case <-t.C:
		}
		h.mu.Lock()
		dirty := h.dirty && !h.ended && h.job.Status == JobRunning
		h.dirty = false
		h.mu.Unlock()
		if dirty {
			h.persist()
		}
	}
}

// jobDetail is the JSON stored in update_jobs.detail.
type jobDetail struct {
	Steps []Step          `json:"steps"`
	Items []JobItem       `json:"items,omitempty"`
	Plan  json.RawMessage `json:"plan,omitempty"`
}

func recordOf(j Job) store.JobRecord {
	d := jobDetail{Steps: j.Steps, Items: j.Items, Plan: j.Plan}
	if d.Steps == nil {
		d.Steps = []Step{}
	}
	b, _ := json.Marshal(d)
	// The step and item caps keep this far below store.MaxJobDetail; if a
	// job still exceeds it, keep the newest steps.
	for len(b) > store.MaxJobDetail && len(d.Steps) > 1 {
		d.Steps = d.Steps[len(d.Steps)/2:]
		b, _ = json.Marshal(d)
	}
	rec := store.JobRecord{
		ID: j.ID, Kind: string(j.Kind), HostID: j.HostID, Target: j.Target, Status: string(j.Status),
		Error: j.Error, Detail: b, StartedAt: j.StartedAt, EndedAt: j.EndedAt,
	}
	if j.StartedBy != 0 {
		by := j.StartedBy
		rec.StartedBy = &by
	}
	return rec
}

func jobFromRecord(r store.JobRecord) Job {
	j := Job{ID: r.ID, Kind: JobKind(r.Kind), HostID: r.HostID, Target: r.Target, Status: JobStatus(r.Status),
		Error: r.Error, StartedAt: r.StartedAt, EndedAt: r.EndedAt, Steps: []Step{}}
	if r.StartedBy != nil {
		j.StartedBy = *r.StartedBy
	}
	var d jobDetail
	if json.Unmarshal(r.Detail, &d) == nil {
		if d.Steps != nil {
			j.Steps = d.Steps
		}
		j.Items = d.Items
		j.Plan = d.Plan
	}
	return j
}

// truncateText cuts s to MaxStepText bytes on a rune boundary.
func truncateText(s string) string {
	if len(s) <= MaxStepText {
		return s
	}
	s = s[:MaxStepText]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return strings.TrimRight(s, "\x00")
}

func newJobID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}
