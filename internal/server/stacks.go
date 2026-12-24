package server

// BoxShip stacks on a host (Milestone 4, area B2): list, validate,
// create, read, save, and the operations deploy, stop, start, restart and
// remove. The compose file and .env live in the database; the host's
// stacks runner (s.stackRunner) writes them and runs `docker compose`.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// runnerInfoTimeout bounds asking a host whether it can run stacks.
const runnerInfoTimeout = 10 * time.Second

// maxLastError is how much of a failed deploy's output is stored.
const maxLastError = 4 << 10

// ExternalStackJSON is a compose project on the host without a stack
// record.
type ExternalStackJSON struct {
	Project        string   `json:"project"`
	Status         string   `json:"status"`
	ContainerCount int      `json:"containerCount"`
	RunningCount   int      `json:"runningCount"`
	Services       []string `json:"services"`
	WorkingDir     string   `json:"workingDir"`
	Protected      bool     `json:"protected"` // BoxShip's own project
}

type stacksListJSON struct {
	Runner   stacks.Info         `json:"runner"`
	Stacks   []StackSummaryJSON  `json:"stacks"`
	External []ExternalStackJSON `json:"external"`
}

// runnerInfo asks h's runner whether it can run stacks; a transport error
// (or an agent without stacks) becomes a disabled Info with the reason.
func (s *server) runnerInfo(ctx context.Context, h hosts.Host) (stacks.Runner, stacks.Info) {
	runner := s.stackRunner(h)
	ctx, cancel := context.WithTimeout(ctx, runnerInfoTimeout)
	defer cancel()
	info, err := runner.Info(ctx)
	if err != nil {
		return runner, stacks.Info{Enabled: false, Reason: err.Error()}
	}
	if info.Enabled {
		s.rememberStackDir(h.ID, info.Dir)
	}
	return runner, info
}

// hostContainers lists every container of an online host; nil for others.
func hostContainers(ctx context.Context, h hosts.Host, api docker.API) ([]docker.ContainerSummary, error) {
	if h.Status != hosts.Online || api == nil {
		return nil, nil
	}
	return api.ListContainers(ctx, true)
}

func externalJSON(project string, cs []docker.ContainerSummary, protected bool) ExternalStackJSON {
	status, running := stackStatus(cs)
	svcs := map[string]bool{}
	var services []string
	wd := ""
	for _, c := range cs {
		if svc := c.Labels[stacks.LabelService]; svc != "" && !svcs[svc] {
			svcs[svc] = true
			services = append(services, svc)
		}
		if wd == "" {
			wd = c.Labels[stacks.LabelWorkingDir]
		}
	}
	if services == nil {
		services = []string{}
	}
	sort.Strings(services)
	return ExternalStackJSON{
		Project: project, Status: status, ContainerCount: len(cs), RunningCount: running,
		Services: services, WorkingDir: wd, Protected: protected,
	}
}

func (s *server) handleStackList(w http.ResponseWriter, r *http.Request) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	_, info := s.runnerInfo(ctx, h)
	rows, err := s.Store.ListStacks(ctx, h.ID)
	if err != nil {
		s.writeStackError(w, err)
		return
	}
	list, err := hostContainers(ctx, h, api)
	if err != nil {
		writeDockerError(w, err, "host")
		return
	}
	projects := byProject(list)
	own := ownProjects(h, list)
	out := stacksListJSON{Runner: info, Stacks: []StackSummaryJSON{}, External: []ExternalStackJSON{}}
	managed := map[string]bool{}
	for _, row := range rows {
		managed[row.Name] = true
		env, err := s.openStackEnv(row)
		if err != nil {
			s.Logger.Warn("stack env unreadable", "stack", row.Name, "host", h.ID, "err", err)
		}
		out.Stacks = append(out.Stacks, s.stackSummary(row, env, projects[row.Name], nil))
	}
	var names []string
	for p := range projects {
		if !managed[p] {
			names = append(names, p)
		}
	}
	sort.Strings(names)
	for _, p := range names {
		out.External = append(out.External, externalJSON(p, projects[p], own[p]))
	}
	writeJSON(w, http.StatusOK, out)
}

// stackBodyLimit caps a request carrying both files (each is checked
// against the setting afterwards).
func (s *server) stackBodyLimit() int64 { return 2*s.settings().StackFileLimitBytes() + 16<<10 }

func (s *server) handleStackValidate(w http.ResponseWriter, r *http.Request) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var body struct {
		Name    string `json:"name"`
		Compose string `json:"compose"`
		Env     string `json:"env"`
	}
	if !decodeJSON(w, r, s.stackBodyLimit(), &body) {
		return
	}
	// Invalid input is an answer, not a refusal: the editor shows it.
	if err := s.checkStackTexts(body.Compose, body.Env); err != nil {
		writeJSON(w, http.StatusOK, compose.Result{
			Errors: []compose.Issue{{Message: err.Error()}}, Warnings: []compose.Issue{}, Services: []string{}, Images: []string{},
		})
		return
	}
	name := body.Name
	if !validate.StackName(name) {
		name = "stack"
	}
	res := s.validateStack(r.Context(), h.ID, name, body.Compose, body.Env)
	s.stackGPUWarnings(r.Context(), h, api, body.Compose, &res)
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleStackCreate(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var body struct {
		Name    string `json:"name"`
		Compose string `json:"compose"`
		Env     string `json:"env"`
		Adopt   bool   `json:"adopt"`
	}
	if !decodeJSON(w, r, s.stackBodyLimit(), &body) {
		return
	}
	u, _ := currentUser(r.Context())
	in := StackInput{Name: body.Name, Compose: body.Compose, Env: body.Env, Adopt: body.Adopt}
	if body.Adopt {
		// BoxShip's own project is refused by createStack, adopt or not.
		in.SourceKind = SourceAdopted
	}
	st, err := s.createStack(r.Context(), u, h.ID, in)
	if err != nil {
		s.writeStackError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, st)
}

// stackRow resolves {name} to the host's stack record; on failure the
// answer is written.
func (s *server) stackRow(w http.ResponseWriter, r *http.Request, h hosts.Host) (store.StackRow, bool) {
	name, err := urlParam(r, "name")
	if err != nil || !validate.StackName(name) {
		writeError(w, http.StatusNotFound, "stack not found")
		return store.StackRow{}, false
	}
	row, err := s.Store.StackByName(r.Context(), h.ID, name)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "stack not found")
		return store.StackRow{}, false
	}
	if err != nil {
		s.writeStackError(w, err)
		return store.StackRow{}, false
	}
	return row, true
}

func (s *server) handleStackGet(w http.ResponseWriter, r *http.Request) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	row, ok := s.stackRow(w, r, h)
	if !ok {
		return
	}
	env, err := s.openStackEnv(row)
	if err != nil {
		s.writeStackError(w, err)
		return
	}
	list, err := hostContainers(r.Context(), h, api)
	if err != nil {
		writeDockerError(w, err, "host")
		return
	}
	writeJSON(w, http.StatusOK, s.stackJSON(r.Context(), row, env, byProject(list)[row.Name], nil))
}

func (s *server) handleStackUpdate(w http.ResponseWriter, r *http.Request) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	row, ok := s.stackRow(w, r, h)
	if !ok {
		return
	}
	var body struct {
		Compose   string    `json:"compose"`
		Env       string    `json:"env"`
		UpdatedAt time.Time `json:"updatedAt"`
	}
	if !decodeJSON(w, r, s.stackBodyLimit(), &body) {
		return
	}
	if err := s.checkStackTexts(body.Compose, body.Env); err != nil {
		s.writeStackError(w, err)
		return
	}
	res := s.validateStack(r.Context(), h.ID, row.Name, body.Compose, body.Env)
	if len(res.Errors) > 0 {
		s.writeStackError(w, &StackError{Status: http.StatusBadRequest, Message: stackInvalidMessage, Issues: res.Errors})
		return
	}
	seal, err := s.sealStackEnv(body.Env)
	if err != nil {
		s.writeStackError(w, err)
		return
	}
	u, _ := currentUser(r.Context())
	uid := u.ID
	upd := row
	upd.Compose, upd.UpdatedBy, upd.UpdatedAt = body.Compose, &uid, s.now().UTC()
	if !upd.UpdatedAt.After(row.UpdatedAt) {
		upd.UpdatedAt = row.UpdatedAt.Add(time.Microsecond)
	}
	switch err := s.Store.UpdateStack(r.Context(), upd, body.UpdatedAt, seal); {
	case errors.Is(err, store.ErrStale):
		writeError(w, http.StatusConflict, stackStaleMessage)
		return
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "stack not found")
		return
	case err != nil:
		s.writeStackError(w, err)
		return
	}
	row, err = s.Store.StackByName(r.Context(), h.ID, row.Name)
	if err != nil {
		s.writeStackError(w, err)
		return
	}
	list, _ := hostContainers(r.Context(), h, api)
	writeJSON(w, http.StatusOK, s.stackJSON(r.Context(), row, body.Env, byProject(list)[row.Name], res.Services))
}

// stackStream relays an operation's lines to the browser as NDJSON while it
// listens. Once the browser is gone, lines are dropped (the operation goes
// on). The end of a deploy's output is kept by redeployStack (tailWriter).
type stackStream struct {
	mu      sync.Mutex
	w       http.ResponseWriter
	rc      *http.ResponseController
	enc     *json.Encoder
	client  context.Context
	started bool
	gone    bool
}

var errBrowserGone = errors.New("the browser stopped listening")

func newStackStream(w http.ResponseWriter, r *http.Request) *stackStream {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return &stackStream{w: w, rc: http.NewResponseController(w), enc: enc, client: r.Context()}
}

// WriteLine implements stacks.LineWriter.
func (st *stackStream) WriteLine(l stacks.Line) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.gone || st.client.Err() != nil {
		st.gone = true
		return errBrowserGone
	}
	if !st.started {
		hd := st.w.Header()
		hd.Set("Content-Type", "application/x-ndjson")
		hd.Set("Cache-Control", "no-store")
		hd.Set("X-Accel-Buffering", "no")
		st.w.WriteHeader(http.StatusOK)
		st.started = true
	}
	if err := st.enc.Encode(l); err != nil {
		st.gone = true
		return err
	}
	if err := st.rc.Flush(); err != nil {
		st.gone = true
		return err
	}
	return nil
}

// stackOp is the common start of every stack operation: host, record,
// operation lock and an enabled runner. On failure the answer is written
// and ok is false; otherwise release must be called.
type stackOp struct {
	h       hosts.Host
	api     docker.API
	row     store.StackRow
	runner  stacks.Runner
	info    stacks.Info
	release func()
	own     bool // the name is BoxShip's own project on this host (removal only)
}

func (s *server) startStackOp(w http.ResponseWriter, r *http.Request, needRunner, allowOwn bool) (op stackOp, ok bool) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return op, false
	}
	row, ok := s.stackRow(w, r, h)
	if !ok {
		return op, false
	}
	release, ok := s.lockStack(h.ID, row.Name)
	if !ok {
		writeError(w, http.StatusConflict, stackBusyMessage)
		return op, false
	}
	runner, info := s.runnerInfo(r.Context(), h)
	if needRunner && !info.Enabled {
		release()
		if h.Status != hosts.Online {
			msg := h.Error
			if msg == "" {
				msg = "the host is not reachable"
			}
			writeError(w, http.StatusServiceUnavailable, msg)
			return op, false
		}
		writeError(w, http.StatusConflict, info.Reason)
		return op, false
	}
	// BoxShip's own project, checked again now: the stack may have been
	// created while the host was offline.
	own := false
	if h.Status == hosts.Online && api != nil {
		list, err := api.ListContainers(r.Context(), true)
		if err != nil {
			release()
			writeDockerError(w, err, "host")
			return op, false
		}
		own = ownProjects(h, list)[row.Name]
		if own && !allowOwn {
			release()
			writeError(w, http.StatusConflict, stackOwnProjectMessage)
			return op, false
		}
	}
	return stackOp{h: h, api: api, row: row, runner: runner, info: info, release: release, own: own}, true
}

// detached is the context of an operation: it outlives the browser and
// ends after the deploy timeout.
func (s *server) detached(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), s.settings().StackDeployTimeout())
}

// decodeOptionalJSON is decodeJSON that accepts an empty body.
func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, max int64, v any) bool {
	if r.ContentLength == 0 {
		return true
	}
	if r.ContentLength < 0 {
		// Unknown length: peek for an empty body.
		var one [1]byte
		n, err := io.ReadFull(r.Body, one[:])
		if n == 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			return true
		}
		r.Body = io.NopCloser(io.MultiReader(strings.NewReader(string(one[:n])), r.Body))
	}
	return decodeJSON(w, r, max, v)
}

func (s *server) handleStackDeploy(w http.ResponseWriter, r *http.Request) {
	op, ok := s.startStackOp(w, r, true, false)
	if !ok {
		return
	}
	defer op.release()
	var body struct {
		Pull bool `json:"pull"`
	}
	if !decodeOptionalJSON(w, r, maxSmallBody, &body) {
		return
	}
	u, _ := currentUser(r.Context())
	stream := newStackStream(w, r)
	err := s.redeployStack(r.Context(), op, u, body.Pull, stream)
	var pe *stackPrepareError
	if errors.As(err, &pe) {
		s.writeStackError(w, pe.err)
		return
	}
	_ = stream.WriteLine(stacks.Finish(err))
}

// stackPrepareError is a refusal of redeployStack before the deploy
// started (nothing ran and nothing was recorded): its err is a *StackError
// to answer as is.
type stackPrepareError struct{ err error }

func (e *stackPrepareError) Error() string { return e.err.Error() }
func (e *stackPrepareError) Unwrap() error { return e.err }

// Is tells the update engine that no container was touched.
func (e *stackPrepareError) Is(target error) bool { return target == updates.ErrDeployRefused }

// checkStack opens the .env of op's saved stack and validates its files as
// they are now: a stack deployed by an earlier version may be refused
// today. Refusals are *stackPrepareError.
func (s *server) checkStack(ctx context.Context, op stackOp) (env string, res compose.Result, err error) {
	env, err = s.openStackEnv(op.row)
	if err != nil {
		return "", res, &stackPrepareError{err}
	}
	res = s.validateStack(ctx, op.h.ID, op.row.Name, op.row.Compose, env)
	if len(res.Errors) > 0 {
		return "", res, &stackPrepareError{&StackError{Status: http.StatusBadRequest, Message: stackInvalidMessage + ": " + res.Errors[0].Text(), Issues: res.Errors}}
	}
	if !op.info.StackHome && compose.UsesHome(op.row.Compose, env) {
		return "", res, &stackPrepareError{&StackError{Status: http.StatusConflict, Message: stacks.ErrOldHome.Error()}}
	}
	return env, res, nil
}

// redeployStack deploys op's saved stack again as u: it opens the .env,
// validates the compose file, picks u's registry logins and runs the
// deploy (pull first when pull), writing compose output to out. The deploy
// runs detached from ctx's cancellation and ends after the deploy timeout;
// it is recorded (RecordDeploy) with the stored error or the new content
// hash. A refusal before the deploy starts is a *stackPrepareError (its
// Unwrap is the *StackError to answer); otherwise the deploy's own error
// is returned. The caller holds the stack lock (startStackOp, or
// tryLockStack for image updates, Milestone 6).
func (s *server) redeployStack(ctx context.Context, op stackOp, u store.User, pull bool, out stacks.LineWriter) error {
	return s.redeployStackMode(ctx, op, u, pull, false, out)
}

// redeployStackNoPull is redeployStack for image updates and rollbacks: the
// exact images are already tagged, so compose runs with --pull never and a
// service's pull_policy can't fetch something else.
func (s *server) redeployStackNoPull(ctx context.Context, op stackOp, u store.User, out stacks.LineWriter) error {
	return s.redeployStackMode(ctx, op, u, false, true, out)
}

func (s *server) redeployStackMode(ctx context.Context, op stackOp, u store.User, pull, noPull bool, out stacks.LineWriter) error {
	env, res, err := s.checkStack(ctx, op)
	if err != nil {
		return err
	}
	auths, err := s.credentialsFor(ctx, u, res.Images)
	if err != nil {
		s.Logger.Error("stack registry logins", "stack", op.row.Name, "host", op.h.ID, "err", err)
		return &stackPrepareError{&StackError{Status: http.StatusInternalServerError, Message: "cannot prepare the registry logins for this deploy"}}
	}
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.settings().StackDeployTimeout())
	defer cancel()
	tail := &tailWriter{out: out}
	timeout := s.settings().StackDeployTimeout()
	start := time.Now()
	err = op.runner.Deploy(dctx, op.row.Name, stacks.DeployRequest{
		Compose: op.row.Compose, Env: env, Auths: auths, Pull: pull, NoPull: noPull, Timeout: timeout,
	}, tail)
	if err == nil {
		err = dctx.Err()
	}
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer rcancel()
	if err != nil {
		if rerr := s.Store.RecordDeploy(rctx, op.row.ID, nil, s.now().UTC(), tail.lastError(err)); rerr != nil {
			s.Logger.Error("record stack deploy", "stack", op.row.Name, "err", rerr)
		}
	} else if rerr := s.Store.RecordDeploy(rctx, op.row.ID, stacks.ContentHash(op.row.Compose, env), s.now().UTC(), ""); rerr != nil {
		s.Logger.Error("record stack deploy", "stack", op.row.Name, "err", rerr)
	}
	s.Logger.Info("stack deploy", "stack", op.row.Name, "host", op.h.ID, "pull", pull,
		"registries", auths, "duration", time.Since(start).Round(time.Millisecond), "ok", err == nil)
	return err
}

// tryLockStack takes a stack's operation lock (the one every stack
// operation holds) for work that is not an HTTP stack operation: image
// updates of a stack (Milestone 6). false when another operation holds it;
// otherwise call the returned release when done.
func (s *server) tryLockStack(hostID, name string) (release func(), ok bool) {
	return s.lockStack(hostID, name)
}

// tailWriter passes lines on and keeps the end of the output for the
// stored error of a failed deploy (at most maxLastError bytes).
type tailWriter struct {
	out     stacks.LineWriter
	mu      sync.Mutex
	tail    []string
	tailLen int
}

// WriteLine implements stacks.LineWriter.
func (t *tailWriter) WriteLine(l stacks.Line) error {
	if l.Type == stacks.LineOutput {
		t.mu.Lock()
		t.tail = append(t.tail, l.Text)
		t.tailLen += len(l.Text) + 1
		for t.tailLen > maxLastError && len(t.tail) > 1 {
			t.tailLen -= len(t.tail[0]) + 1
			t.tail = t.tail[1:]
		}
		t.mu.Unlock()
	}
	return t.out.WriteLine(l)
}

// lastError is the text stored for a failed deploy: the error, then the
// end of the output, at most maxLastError bytes (the end is kept).
func (t *tailWriter) lastError(err error) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	text := err.Error()
	if len(t.tail) > 0 {
		text += "\n" + strings.Join(t.tail, "\n")
	}
	if len(text) > maxLastError {
		text = strings.ToValidUTF8(text[len(text)-maxLastError:], "")
	}
	return text
}

// handleStackAct runs stop, start or restart.
func (s *server) handleStackAct(action stacks.Action) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		op, ok := s.startStackOp(w, r, true, false)
		if !ok {
			return
		}
		defer op.release()
		ctx, cancel := s.detached(r)
		defer cancel()
		stream := newStackStream(w, r)
		err := op.runner.Act(ctx, op.row.Name, stacks.ActRequest{Action: action, Timeout: s.settings().StackDeployTimeout()}, stream)
		if err == nil {
			err = ctx.Err()
		}
		s.Logger.Info("stack "+string(action), "stack", op.row.Name, "host", op.h.ID, "ok", err == nil)
		_ = stream.WriteLine(stacks.Finish(err))
	}
}

func (s *server) handleStackDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	force, volumes := q.Get("force") == "1", q.Get("volumes") == "1"
	op, ok := s.startStackOp(w, r, !force, true)
	if !ok {
		return
	}
	defer op.release()
	ctx, cancel := s.detached(r)
	defer cancel()
	stream := newStackStream(w, r)

	if !op.info.Enabled || op.own {
		// force=1 on a host that cannot run stacks, or a record that names
		// BoxShip's own project: only the record goes.
		if err := s.Store.DeleteStack(ctx, op.row.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			s.Logger.Error("delete stack record", "stack", op.row.Name, "err", err)
			_ = stream.WriteLine(stacks.Finish(errors.New("could not remove the stack record")))
			return
		}
		s.forgetStackAuto(ctx, op)
		reason := op.info.Reason
		if op.own {
			reason = stackOwnProjectMessage
		}
		_ = stream.WriteLine(stacks.Output("Only the record was removed (" + reason + "). Containers and files on the host were not touched."))
		_ = stream.WriteLine(stacks.Finish(nil))
		return
	}

	list, err := hostContainers(r.Context(), op.h, op.api)
	if err != nil {
		_ = stream.WriteLine(stacks.Finish(err))
		return
	}
	if op.row.DeployedAt != nil || len(byProject(list)[op.row.Name]) > 0 {
		err := op.runner.Act(ctx, op.row.Name, stacks.ActRequest{Action: stacks.ActDown, Volumes: volumes, Timeout: s.settings().StackDeployTimeout()}, stream)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			_ = stream.WriteLine(stacks.Finish(err))
			return
		}
	}
	kept, err := op.runner.RemoveFiles(ctx, op.row.Name)
	if err != nil {
		_ = stream.WriteLine(stacks.Finish(err))
		return
	}
	if err := s.Store.DeleteStack(ctx, op.row.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Logger.Error("delete stack record", "stack", op.row.Name, "err", err)
		_ = stream.WriteLine(stacks.Finish(errors.New("could not remove the stack record")))
		return
	}
	s.forgetStackAuto(ctx, op)
	s.Logger.Info("stack removed", "stack", op.row.Name, "host", op.h.ID, "volumes", volumes)
	_ = stream.WriteLine(stacks.Line{Type: stacks.LineDone, Kept: kept})
}
