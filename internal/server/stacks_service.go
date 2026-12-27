package server

// The stack service shared by the stack routes (area B2), app templates
// (area B4) and Adopt: one place that creates a stack record.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Stack statuses, from the containers with the stack's project label.
const (
	StackRunning     = "running"      // every container running
	StackPartial     = "partial"      // some running
	StackStopped     = "stopped"      // containers exist, none running
	StackNotDeployed = "not-deployed" // no containers
)

// Stack source kinds (stacks.source_kind).
const (
	SourceEditor   = "editor"
	SourceTemplate = "template"
	SourceGit      = "git"
	SourceAdopted  = "adopted"
)

// StackInput creates a stack record (never deploys it).
type StackInput struct {
	Name       string // validate.StackName
	Compose    string
	Env        string
	SourceKind string // SourceEditor (default), SourceTemplate, SourceGit, SourceAdopted
	SourceRef  string // template title or Git URL, shown only
	// Adopt allows a name that an external project on the host already
	// uses (the stack takes it over); otherwise that is a 409.
	Adopt bool
}

// StackSummaryJSON is one BoxShip stack in GET /api/hosts/{h}/stacks.
type StackSummaryJSON struct {
	Name           string     `json:"name"`
	Status         string     `json:"status"` // StackRunning, StackPartial, StackStopped, StackNotDeployed
	ServiceCount   int        `json:"serviceCount"`
	ContainerCount int        `json:"containerCount"`
	RunningCount   int        `json:"runningCount"`
	Changed        bool       `json:"changed"` // saved files differ from the last successful deploy
	SourceKind     string     `json:"sourceKind"`
	SourceRef      string     `json:"sourceRef"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	DeployedAt     *time.Time `json:"deployedAt"`
	LastError      string     `json:"lastError"`
}

// StackServiceJSON is one service of a stack with its containers.
type StackServiceJSON struct {
	Name       string                    `json:"name"`
	Containers []docker.ContainerSummary `json:"containers"`
}

// StackJSON is one stack with its files (GET /api/hosts/{h}/stacks/{name},
// and the 201 answer of every create).
type StackJSON struct {
	StackSummaryJSON
	HostID    string             `json:"hostId"`
	Compose   string             `json:"compose"`
	Env       string             `json:"env"`
	CreatedAt time.Time          `json:"createdAt"`
	CreatedBy string             `json:"createdBy"` // user name; "" when unknown or deleted
	UpdatedBy string             `json:"updatedBy"`
	Services  []StackServiceJSON `json:"services"`
}

// StackError is a refusal from the stack service, answered as is:
// {"error": Message} with Status, plus "errors": Issues for invalid
// compose files (400).
type StackError struct {
	Status  int
	Message string
	Issues  []compose.Issue
}

func (e *StackError) Error() string { return e.Message }

// writeStackError answers err: a *StackError with its status and body,
// anything else as 500 (logged).
func (s *server) writeStackError(w http.ResponseWriter, err error) {
	var se *StackError
	if errors.As(err, &se) {
		if len(se.Issues) > 0 {
			writeJSON(w, se.Status, map[string]any{"error": se.Message, "errors": se.Issues})
			return
		}
		writeError(w, se.Status, se.Message)
		return
	}
	s.Logger.Error("stack", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

func stackErr(status int, format string, a ...any) *StackError {
	return &StackError{Status: status, Message: fmt.Sprintf(format, a...)}
}

// Refusal texts shared by the handlers.
const (
	stackOwnProjectMessage = "this is BoxShip's own compose project"
	stackBusyMessage       = "another operation is running on this stack"
	stackChangingMessage   = "a container of this stack is being changed: try again when that ends"
	stackBusyCode          = "stack-busy"
	stackInvalidMessage    = "the compose file has errors"
	stackStaleMessage      = "someone else saved this stack since you opened it: reload it"
	maxSourceRef           = 2048
)

// stackEnvAAD binds a sealed .env to its stack row.
func stackEnvAAD(id int64) []byte { return []byte("stack-env:" + strconv.FormatInt(id, 10)) }

// sealStackEnv returns the seal callback for a stack's .env ("" = none).
func (s *server) sealStackEnv(env string) (func(id int64) ([]byte, error), error) {
	if env == "" {
		return func(int64) ([]byte, error) { return nil, nil }, nil
	}
	if s.Secrets == nil {
		return nil, errors.New("no secret key to seal the .env with")
	}
	return func(id int64) ([]byte, error) { return s.Secrets.Seal([]byte(env), stackEnvAAD(id)), nil }, nil
}

// openStackEnv opens a stack's sealed .env.
func (s *server) openStackEnv(row store.StackRow) (string, error) {
	if row.EnvSealed == nil {
		return "", nil
	}
	if s.Secrets == nil {
		return "", errors.New("no secret key to open the .env with")
	}
	plain, err := s.Secrets.Open(row.EnvSealed, stackEnvAAD(row.ID))
	if err != nil {
		return "", fmt.Errorf("open the .env of stack %d: %w", row.ID, err)
	}
	return string(plain), nil
}

// checkStackTexts validates the size and encoding of both files.
func (s *server) checkStackTexts(composeText, env string) error {
	limit := s.settings().StackFileLimitBytes()
	if err := validate.StackText(composeText, limit); err != nil {
		return stackErr(http.StatusBadRequest, "compose.yaml %s", err.Error())
	}
	if err := validate.StackText(env, limit); err != nil {
		return stackErr(http.StatusBadRequest, ".env %s", err.Error())
	}
	return nil
}

// validateStack runs compose validation for a stack on host h.
func (s *server) validateStack(ctx context.Context, hostID, name, composeText, env string) compose.Result {
	return compose.Validate(ctx, name, path.Join(s.stackDir(hostID), name), composeText, env)
}

// createStack validates in and stores a new stack on hostID for u (the
// caller has checked host access with hostFor). It never deploys. Refusals
// are *StackError: invalid name or files 400 (with Issues), BoxShip's
// own project name or a name in use 409.
func (s *server) createStack(ctx context.Context, u store.User, hostID string, in StackInput) (StackJSON, error) {
	if !validate.StackName(in.Name) {
		return StackJSON{}, stackErr(http.StatusBadRequest,
			"invalid stack name: use 1 to 63 lower-case letters, digits, '_' and '-', starting with a letter or digit")
	}
	if in.SourceKind == "" {
		in.SourceKind = SourceEditor
	}
	if !slices.Contains([]string{SourceEditor, SourceTemplate, SourceGit, SourceAdopted}, in.SourceKind) {
		return StackJSON{}, stackErr(http.StatusBadRequest, "invalid source kind")
	}
	if len(in.SourceRef) > maxSourceRef {
		in.SourceRef = in.SourceRef[:maxSourceRef]
	}
	if err := s.checkStackTexts(in.Compose, in.Env); err != nil {
		return StackJSON{}, err
	}
	res := s.validateStack(ctx, hostID, in.Name, in.Compose, in.Env)
	if len(res.Errors) > 0 {
		return StackJSON{}, &StackError{Status: http.StatusBadRequest, Message: stackInvalidMessage, Issues: res.Errors}
	}

	// BoxShip's own project, and projects already running there.
	h, api, err := s.Hosts.Get(ctx, hostID)
	if err != nil {
		if errors.Is(err, hosts.ErrUnknownHost) {
			return StackJSON{}, stackErr(http.StatusNotFound, "unknown host")
		}
		return StackJSON{}, err
	}
	var list []docker.ContainerSummary
	if h.Status == hosts.Online && api != nil {
		list, err = api.ListContainers(ctx, true)
		if err != nil {
			return StackJSON{}, stackErr(http.StatusBadGateway, "list containers: %s", err.Error())
		}
		if ownProjects(h, list)[in.Name] {
			return StackJSON{}, stackErr(http.StatusConflict, "%s: choose another name", stackOwnProjectMessage)
		}
		if !in.Adopt && slices.ContainsFunc(list, func(c docker.ContainerSummary) bool { return c.ComposeProject == in.Name }) {
			return StackJSON{}, stackErr(http.StatusConflict, "a stack named %s already runs on this host: adopt it instead", in.Name)
		}
	} else if s.ownProjectOnSameEngine(ctx, h, in.Name) {
		// Offline: a host on the same engine can still answer. Otherwise
		// the record is allowed and every operation checks again
		// (startStackOp) once the host is back.
		return StackJSON{}, stackErr(http.StatusConflict, "%s: choose another name", stackOwnProjectMessage)
	}

	seal, err := s.sealStackEnv(in.Env)
	if err != nil {
		return StackJSON{}, err
	}
	now := s.now().UTC()
	uid := u.ID
	row, err := s.Store.CreateStack(ctx, store.StackRow{
		HostID: hostID, Name: in.Name, Compose: in.Compose, SourceKind: in.SourceKind, SourceRef: in.SourceRef,
		CreatedBy: &uid, UpdatedBy: &uid, CreatedAt: now, UpdatedAt: now,
	}, seal)
	switch {
	case errors.Is(err, store.ErrConflict):
		return StackJSON{}, stackErr(http.StatusConflict, "a stack named %s already exists on this host", in.Name)
	case errors.Is(err, store.ErrNotFound):
		return StackJSON{}, stackErr(http.StatusNotFound, "unknown host")
	case err != nil:
		return StackJSON{}, err
	}
	s.publishStack(hostID, in.Name)
	return s.stackJSON(ctx, row, in.Env, byProject(list)[in.Name], res.Services), nil
}

// ownProjects returns the compose projects of the host's protected
// containers (BoxShip itself, and BoxShip of hosts on the same
// engine).
func ownProjects(h hosts.Host, list []docker.ContainerSummary) map[string]bool {
	out := map[string]bool{}
	ids := protectedIDs(h)
	for _, c := range list {
		if c.ComposeProject != "" && slices.Contains(ids, c.ID) {
			out[c.ComposeProject] = true
		}
	}
	return out
}

// ownProjectOnSameEngine reports whether name is BoxShip's own project
// on an online host that is the same engine as h.
func (s *server) ownProjectOnSameEngine(ctx context.Context, h hosts.Host, name string) bool {
	for _, id := range h.SameEngineAs {
		other, api, err := s.Hosts.Get(ctx, id)
		if err != nil || other.Status != hosts.Online || api == nil {
			continue
		}
		list, err := api.ListContainers(ctx, true)
		if err == nil && ownProjects(other, list)[name] {
			return true
		}
	}
	return false
}

// stackStatus summarises a project's containers.
func stackStatus(cs []docker.ContainerSummary) (status string, running int) {
	for _, c := range cs {
		if c.State == "running" {
			running++
		}
	}
	switch {
	case len(cs) == 0:
		return StackNotDeployed, 0
	case running == len(cs):
		return StackRunning, running
	case running == 0:
		return StackStopped, 0
	}
	return StackPartial, running
}

// byProject groups containers by compose project (others are dropped).
func byProject(list []docker.ContainerSummary) map[string][]docker.ContainerSummary {
	out := map[string][]docker.ContainerSummary{}
	for _, c := range list {
		if c.ComposeProject != "" {
			out[c.ComposeProject] = append(out[c.ComposeProject], c)
		}
	}
	return out
}

// stackSummary builds the list entry of a stack. services nil means "count
// from the compose text".
func (s *server) stackSummary(row store.StackRow, env string, cs []docker.ContainerSummary, services []string) StackSummaryJSON {
	if services == nil {
		services = compose.ServiceNames(row.Compose)
	}
	status, running := stackStatus(cs)
	changed := row.DeployedHash != nil && !bytes.Equal(row.DeployedHash, stacks.ContentHash(row.Compose, env))
	return StackSummaryJSON{
		Name: row.Name, Status: status, ServiceCount: len(services), ContainerCount: len(cs), RunningCount: running,
		Changed: changed, SourceKind: row.SourceKind, SourceRef: row.SourceRef,
		UpdatedAt: row.UpdatedAt, DeployedAt: row.DeployedAt, LastError: row.LastError,
	}
}

// stackJSON builds the full answer for one stack.
func (s *server) stackJSON(ctx context.Context, row store.StackRow, env string, cs []docker.ContainerSummary, services []string) StackJSON {
	if services == nil {
		services = compose.ServiceNames(row.Compose)
	}
	out := StackJSON{
		StackSummaryJSON: s.stackSummary(row, env, cs, services),
		HostID:           row.HostID, Compose: row.Compose, Env: env, CreatedAt: row.CreatedAt,
		CreatedBy: s.userName(ctx, row.CreatedBy), UpdatedBy: s.userName(ctx, row.UpdatedBy),
		Services: []StackServiceJSON{},
	}
	bySvc := map[string][]docker.ContainerSummary{}
	for _, c := range cs {
		svc := c.Labels[stacks.LabelService]
		bySvc[svc] = append(bySvc[svc], c)
	}
	names := slices.Clone(services)
	for svc := range bySvc {
		if !slices.Contains(names, svc) {
			names = append(names, svc)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		list := bySvc[n]
		if list == nil {
			list = []docker.ContainerSummary{}
		}
		out.Services = append(out.Services, StackServiceJSON{Name: n, Containers: list})
	}
	return out
}

func (s *server) userName(ctx context.Context, id *int64) string {
	if id == nil {
		return ""
	}
	u, err := s.Store.UserByID(ctx, *id)
	if err != nil {
		return ""
	}
	return u.Username
}

// stackState is the stack area's state on the server (zero value ready):
// the per-stack operation locks and the stacks folder of each host (for
// lint).
type stackState struct {
	mu       sync.Mutex
	busy     map[stackKey]bool // an operation holds the stack's lock
	changing map[stackKey]int  // changes of single containers in progress (holdStack)
	dirs     map[string]string // host id → runner's stacks dir
}

type stackKey struct{ hostID, name string }

// lockStack takes the operation lock of a stack; false when it is held, or
// while one of the stack's containers is being changed (holdStack).
// The returned func releases it. Taking and releasing it tells open pages
// that an operation runs on the stack, or ended (its results are saved
// before the release).
func (s *server) lockStack(hostID, name string) (func(), bool) {
	st := &s.stackState
	key := stackKey{hostID, name}
	st.mu.Lock()
	if st.busy[key] || st.changing[key] > 0 {
		st.mu.Unlock()
		return nil, false
	}
	if st.busy == nil {
		st.busy = map[stackKey]bool{}
	}
	st.busy[key] = true
	st.mu.Unlock()
	s.publishStack(hostID, name)
	return func() {
		st.mu.Lock()
		delete(st.busy, key)
		st.mu.Unlock()
		s.publishStack(hostID, name)
	}, true
}

// stackBusyReason says why lockStack refused.
func (s *server) stackBusyReason(hostID, name string) string {
	st := &s.stackState
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.changing[stackKey{hostID, name}] > 0 {
		return stackChangingMessage
	}
	return stackBusyMessage
}

// holdStack keeps operations on a compose project from starting while one
// of its containers is recreated, removed or renamed; false when one runs.
// Several containers of a project may be changed at once. Call release when
// done. project "" (no stack) is never refused.
func (s *server) holdStack(hostID, project string) (release func(), ok bool) {
	if project == "" {
		return func() {}, true
	}
	st := &s.stackState
	key := stackKey{hostID, project}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.busy[key] {
		return nil, false
	}
	if st.changing == nil {
		st.changing = map[stackKey]int{}
	}
	st.changing[key]++
	return func() {
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.changing[key]--; st.changing[key] <= 0 {
			delete(st.changing, key)
		}
	}, true
}

// writeStackBusy is the 409 of everything that waits for a stack.
func writeStackBusy(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusConflict, map[string]string{"error": msg, "code": stackBusyCode})
}

// stackDir is the stacks folder the host's runner last reported (the
// default until then).
func (s *server) stackDir(hostID string) string {
	st := &s.stackState
	st.mu.Lock()
	defer st.mu.Unlock()
	if d := st.dirs[hostID]; d != "" {
		return d
	}
	if hostID == hosts.LocalID && s.Cfg.StacksDir != "" {
		return s.Cfg.StacksDir
	}
	return stacks.DefaultDir
}

func (s *server) rememberStackDir(hostID, dir string) {
	if dir == "" || !path.IsAbs(dir) {
		return
	}
	st := &s.stackState
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.dirs == nil {
		st.dirs = map[string]string{}
	}
	st.dirs[hostID] = path.Clean(dir)
}
