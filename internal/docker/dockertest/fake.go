// Package dockertest provides an in-memory docker.API for tests.
//
// FakeAPI is a small stateful engine: containers live in a map (AddContainer,
// CreateContainer, RenameContainer and RemoveContainer change it), and every
// area keeps its own state in an embedded XxxState struct declared in
// fake_<area>.go, so areas can grow independently. Field names must stay
// unique across those structs (they are promoted onto FakeAPI).
package dockertest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// FakeAPI implements docker.API, recording calls and returning settable results.
// Set fields before use; they are not synchronised with concurrent calls.
type FakeAPI struct {
	mu sync.Mutex

	// Milestone 1 "settable result" fields, still honoured.
	Engine     docker.EngineInfo // returned by Ping
	PingErr    error
	Containers []docker.ContainerSummary // returned by ListContainers before the stateful containers
	ListErr    error
	ActionErr  error
	RemoveErr  error
	LogsErr    error
	LogChunks  []string // each chunk is returned by one Read
	LogsTTY    bool
	// LogChunkDelay is waited before each chunk. The wait ends early, with the
	// context's error, when the ContainerLogs context is cancelled (like the
	// real Docker stream).
	LogChunkDelay time.Duration

	// Errs injects an error per method name ("CreateContainer", "Info", …).
	// ContainerAction also checks "ContainerAction:<action>", e.g.
	// "ContainerAction:start". Without a FailNth entry every call fails.
	Errs map[string]error
	// FailNth makes only the Nth call (1-based) of a method fail, with
	// Errs[method] if set, else a generic "injected failure" error.
	FailNth map[string]int

	InfoResult      docker.HostInfo
	DiskUsageResult docker.DiskUsage

	// Per-area state, declared in fake_<area>.go.
	LiveState
	ExecState
	FormState
	ImageState
	NetworkState
	VolumeState
	EventState
	RegistryState
	MetricsState
	UpdatesState

	calls      []string
	counts     map[string]int
	logOptions []docker.LogOptions
	logStreams []*LogStream

	containers map[string]*Container // by ID
	order      []string              // container IDs in creation order
	seq        int
}

// Container is one stateful fake container.
type Container struct {
	ID      string // filled by AddContainer/CreateContainer when empty
	Name    string
	Image   string // the reference it was created from
	ImageID string
	State   string // running, exited, paused, created…; AddContainer defaults to "running"
	Created time.Time
	Labels  map[string]string
	Ports   []docker.Port
	Mounts  []docker.MountPoint
	// Req is the create request (CreateContainer stores a deep copy).
	Req docker.CreateRequest
	// Health is the health status inspect reports ("" = no health check,
	// "starting", "healthy", "unhealthy"); RestartCount and ExitCode are
	// reported as they are. UpdatesState.Behaviors scripts them after a
	// start (Milestone 6).
	Health       string
	RestartCount int
	ExitCode     int

	behavior *Behavior
	steps    int
}

// Summary returns the container as ListContainers reports it.
func (c *Container) Summary() docker.ContainerSummary {
	return docker.ContainerSummary{
		ID: c.ID, Name: c.Name, Image: c.Image, ImageID: c.ImageID,
		State: c.State, Status: c.State, Created: c.Created,
		Ports: c.Ports, Labels: c.Labels, ComposeProject: c.Labels["com.docker.compose.project"],
		Mounts: c.Mounts,
	}
}

// Recorded returns the calls made so far, e.g. "ping", "list all=true",
// "action abc start", "remove abc force=true volumes=false", "logs abc".
func (f *FakeAPI) Recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// LastLogOptions returns the options of the most recent ContainerLogs call.
func (f *FakeAPI) LastLogOptions() docker.LogOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logOptions[len(f.logOptions)-1]
}

// LogStreams returns every log stream handed out so far.
func (f *FakeAPI) LogStreams() []*LogStream {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*LogStream(nil), f.logStreams...)
}

func (f *FakeAPI) record(format string, a ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, a...))
}

// Calls returns how many times method was called (counted only for methods
// that check Errs/FailNth).
func (f *FakeAPI) Calls(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[method]
}

// fail counts a call to each key and returns the injected error, if any.
// Caller holds f.mu.
func (f *FakeAPI) fail(keys ...string) error {
	if f.counts == nil {
		f.counts = make(map[string]int)
	}
	var out error
	for _, k := range keys {
		f.counts[k]++
		if out != nil {
			continue
		}
		if nth, ok := f.FailNth[k]; ok {
			if f.counts[k] == nth {
				out = f.Errs[k]
				if out == nil {
					out = fmt.Errorf("injected failure: %s", k)
				}
			}
			continue
		}
		out = f.Errs[k]
	}
	return out
}

// newID returns a fresh deterministic 64-hex ID. Caller holds f.mu.
func (f *FakeAPI) newID(kind string) string {
	f.seq++
	sum := sha256.Sum256(fmt.Appendf(nil, "%s-%d", kind, f.seq))
	return hex.EncodeToString(sum[:])
}

// AddContainer adds a stateful container and returns its ID. Empty ID, State
// and Created get defaults ("running", a fixed time).
func (f *FakeAPI) AddContainer(c Container) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addContainer(&c)
}

func (f *FakeAPI) addContainer(c *Container) string {
	if c.ID == "" {
		c.ID = f.newID("container")
	}
	if c.State == "" {
		c.State = "running"
	}
	if c.Created.IsZero() {
		c.Created = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if f.containers == nil {
		f.containers = make(map[string]*Container)
	}
	f.containers[c.ID] = c
	f.order = append(f.order, c.ID)
	return c.ID
}

// Container returns a copy of the stateful container with this ID, prefix
// or name.
func (f *FakeAPI) Container(ref string) (Container, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.lookup(ref)
	if c == nil {
		return Container{}, false
	}
	return *c, true
}

// ContainerIDs returns the IDs of all stateful containers in creation order.
func (f *FakeAPI) ContainerIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.order)
}

// lookup resolves a full ID, a name (with or without "/") or a unique ID
// prefix. Caller holds f.mu.
func (f *FakeAPI) lookup(ref string) *Container {
	if c, ok := f.containers[ref]; ok {
		return c
	}
	name := strings.TrimPrefix(ref, "/")
	var byPrefix *Container
	n := 0
	for _, id := range f.order {
		c := f.containers[id]
		if c.Name == name {
			return c
		}
		if ref != "" && strings.HasPrefix(c.ID, ref) {
			byPrefix = c
			n++
		}
	}
	if n == 1 {
		return byPrefix
	}
	return nil
}

// strict reports whether container lookups must succeed: true once the fake
// holds stateful containers. Before that, Milestone 1 tests act on made-up
// IDs and expect success. Caller holds f.mu.
func (f *FakeAPI) strict() bool { return len(f.containers) > 0 }

func noSuchContainer(ref string) error {
	return docker.NewError(docker.ErrNotFound, "No such container: "+ref)
}

// Ping implements docker.API.
func (f *FakeAPI) Ping(context.Context) (docker.EngineInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("ping")
	return f.Engine, f.PingErr
}

// Info implements docker.API: InfoResult, or Errs["Info"].
func (f *FakeAPI) Info(context.Context) (docker.HostInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("info")
	if err := f.fail("Info"); err != nil {
		return docker.HostInfo{}, err
	}
	return f.InfoResult, nil
}

// DiskUsage implements docker.API: DiskUsageResult, or Errs["DiskUsage"].
func (f *FakeAPI) DiskUsage(context.Context) (docker.DiskUsage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("disk-usage")
	if err := f.fail("DiskUsage"); err != nil {
		return docker.DiskUsage{}, err
	}
	return f.DiskUsageResult, nil
}

// ListContainers implements docker.API: the Containers field, then the
// stateful containers in creation order (running ones only unless all).
func (f *FakeAPI) ListContainers(_ context.Context, all bool) ([]docker.ContainerSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("list all=%t", all)
	if f.ListErr != nil {
		return nil, f.ListErr
	}
	if err := f.fail("ListContainers"); err != nil {
		return nil, err
	}
	if len(f.order) == 0 {
		return f.Containers, nil
	}
	out := slices.Clone(f.Containers)
	for _, id := range f.order {
		c := f.containers[id]
		if all || c.State == "running" {
			out = append(out, c.Summary())
		}
	}
	return out, nil
}

// ContainerAction implements docker.API. On a stateful container it changes
// State like the engine; pause/unpause of a container in the wrong state is
// a conflict.
func (f *FakeAPI) ContainerAction(_ context.Context, id string, a docker.Action) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("action %s %s", id, a)
	if f.ActionErr != nil {
		return f.ActionErr
	}
	if err := f.fail("ContainerAction", "ContainerAction:"+string(a)); err != nil {
		return err
	}
	c := f.lookup(id)
	if c == nil {
		if f.strict() {
			return noSuchContainer(id)
		}
		return nil
	}
	switch a {
	case docker.Start, docker.Restart:
		if c.State == "paused" {
			return docker.NewError(docker.ErrConflict, "cannot start a paused container, try unpause instead")
		}
		c.State = "running"
		f.startBehavior(c)
	case docker.Stop, docker.Kill:
		if a == docker.Kill && c.State != "running" && c.State != "paused" {
			return docker.NewError(docker.ErrConflict, "container "+c.ID+" is not running")
		}
		c.State = "exited"
	case docker.Pause:
		if c.State != "running" {
			return docker.NewError(docker.ErrConflict, "container "+c.ID+" is not running")
		}
		c.State = "paused"
	case docker.Unpause:
		if c.State != "paused" {
			return docker.NewError(docker.ErrConflict, "container "+c.ID+" is not paused")
		}
		c.State = "running"
	}
	return nil
}

// RemoveContainer implements docker.API. A running stateful container needs
// force.
func (f *FakeAPI) RemoveContainer(_ context.Context, id string, force, volumes bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("remove %s force=%t volumes=%t", id, force, volumes)
	if f.RemoveErr != nil {
		return f.RemoveErr
	}
	if err := f.fail("RemoveContainer"); err != nil {
		return err
	}
	c := f.lookup(id)
	if c == nil {
		if f.strict() {
			return noSuchContainer(id)
		}
		return nil
	}
	if (c.State == "running" || c.State == "paused") && !force {
		return docker.NewError(docker.ErrConflict, "cannot remove container \"/"+c.Name+"\": container is running: stop the container before removing or force remove")
	}
	delete(f.containers, c.ID)
	f.order = slices.DeleteFunc(f.order, func(x string) bool { return x == c.ID })
	return nil
}

// InspectContainer implements docker.API. Raw is a minimal engine-style
// inspect document built from the stored state and create request.
// Containers from the Containers field are found too (summary only).
func (f *FakeAPI) InspectContainer(_ context.Context, id string) (docker.ContainerDetails, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("inspect %s", id)
	if err := f.fail("InspectContainer"); err != nil {
		return docker.ContainerDetails{}, err
	}
	c := f.lookup(id)
	if c == nil {
		for _, s := range f.Containers {
			if s.ID == id || s.Name == strings.TrimPrefix(id, "/") {
				raw, _ := json.Marshal(map[string]any{"Id": s.ID, "Name": "/" + s.Name})
				return docker.ContainerDetails{Summary: s, Raw: raw}, nil
			}
		}
		return docker.ContainerDetails{}, noSuchContainer(id)
	}
	f.stepBehavior(c)
	cfg := c.Req.Config
	if cfg == nil {
		cfg = &container.Config{Image: c.Image, Labels: c.Labels}
	}
	state := map[string]any{
		"Status": c.State, "Running": c.State == "running", "Paused": c.State == "paused",
		"Restarting": c.State == "restarting", "ExitCode": c.ExitCode,
	}
	if c.Health != "" {
		state["Health"] = map[string]any{"Status": c.Health, "FailingStreak": 0, "Log": []any{}}
	}
	var networks map[string]*network.EndpointSettings
	if c.Req.Networking != nil {
		networks = c.Req.Networking.EndpointsConfig
	}
	raw, err := json.Marshal(map[string]any{
		"Id":              c.ID,
		"Name":            "/" + c.Name,
		"Created":         c.Created.Format(time.RFC3339Nano),
		"Image":           c.ImageID,
		"State":           state,
		"RestartCount":    c.RestartCount,
		"Config":          cfg,
		"HostConfig":      c.Req.Host,
		"NetworkSettings": map[string]any{"Networks": networks},
	})
	if err != nil {
		return docker.ContainerDetails{}, err
	}
	d := docker.ContainerDetails{Summary: c.Summary(), Raw: raw, ImageRef: c.Image, State: docker.ContainerState{
		Status: c.State, Health: c.Health, RestartCount: c.RestartCount, ExitCode: c.ExitCode,
	}}
	// Like the containerd image store: the platform of the image's first
	// available image manifest (the fake engine runs that one).
	if img := f.findImage(c.ImageID); img != nil {
		for _, m := range img.Manifests {
			if m.Image && m.Available {
				d.ManifestPlatform = m.Platform
				break
			}
		}
	}
	return d, nil
}

// RenameContainer implements docker.API.
func (f *FakeAPI) RenameContainer(_ context.Context, id, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("rename %s %s", id, name)
	if err := f.fail("RenameContainer"); err != nil {
		return err
	}
	c := f.lookup(id)
	if c == nil {
		return noSuchContainer(id)
	}
	name = strings.TrimPrefix(name, "/")
	if other := f.lookup(name); other != nil && other != c && other.Name == name {
		return nameInUse(name, other.ID)
	}
	c.Name = name
	return nil
}

func nameInUse(name, id string) error {
	return docker.NewError(docker.ErrConflict, fmt.Sprintf(
		"Conflict. The container name \"/%s\" is already in use by container \"%s\". You have to remove (or rename) that container to be able to reuse that name.", name, id))
}

// CreateContainer implements docker.API. The image (Config.Image) must be
// known to the fake (AddImage, or pulled with PullImage), else the error is
// the engine's "No such image" not-found error. The new container is
// "created" and stores a deep copy of req.
func (f *FakeAPI) CreateContainer(_ context.Context, req docker.CreateRequest) (string, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("create %s", req.Name)
	if err := f.fail("CreateContainer"); err != nil {
		return "", nil, err
	}
	req = cloneRequest(req)
	if err := f.checkBindSources(req); err != nil {
		return "", nil, err
	}
	if req.Config == nil || req.Config.Image == "" {
		return "", nil, docker.NewError(docker.ErrInvalid, "config.Image or Image is required")
	}
	img := f.findImage(req.Config.Image)
	if img == nil {
		return "", nil, docker.NewError(docker.ErrNotFound, "No such image: "+req.Config.Image)
	}
	name := strings.TrimPrefix(req.Name, "/")
	if name != "" {
		if other := f.lookup(name); other != nil && other.Name == name {
			return "", nil, nameInUse(name, other.ID)
		}
	} else {
		name = fmt.Sprintf("fake_%d", f.seq+1)
	}
	c := &Container{
		Name: name, Image: req.Config.Image, ImageID: img.ID, State: "created",
		Labels: req.Config.Labels, Req: req,
	}
	if req.Host != nil {
		for _, m := range req.Host.Mounts {
			mp := docker.MountPoint{Type: string(m.Type), Source: m.Source, Destination: m.Target, RW: !m.ReadOnly}
			if m.Type == "volume" {
				mp.Name = m.Source
			}
			c.Mounts = append(c.Mounts, mp)
		}
		for p, bindings := range req.Host.PortBindings {
			for _, b := range bindings {
				port := docker.Port{Private: p.Num(), Type: string(p.Proto())}
				if b.HostIP.IsValid() {
					port.IP = b.HostIP.String()
				}
				if n, err := strconv.ParseUint(b.HostPort, 10, 16); err == nil {
					port.Public = uint16(n)
				}
				c.Ports = append(c.Ports, port)
			}
		}
	}
	id := f.addContainer(c)
	c.State = "created"
	return id, nil, nil
}

// cloneRequest deep-copies req through JSON so later changes by the caller
// do not leak into the fake's state.
func cloneRequest(req docker.CreateRequest) docker.CreateRequest {
	out := docker.CreateRequest{Name: req.Name}
	copyJSON := func(src, dst any) {
		b, err := json.Marshal(src)
		if err == nil {
			err = json.Unmarshal(b, dst)
		}
		if err != nil {
			panic("dockertest: clone create request: " + err.Error())
		}
	}
	if req.Config != nil {
		out.Config = new(container.Config)
		copyJSON(req.Config, out.Config)
	}
	if req.Host != nil {
		out.Host = new(container.HostConfig)
		copyJSON(req.Host, out.Host)
	}
	if req.Networking != nil {
		out.Networking = new(network.NetworkingConfig)
		copyJSON(req.Networking, out.Networking)
	}
	return out
}

// ContainerLogs implements docker.API.
func (f *FakeAPI) ContainerLogs(ctx context.Context, id string, o docker.LogOptions) (io.ReadCloser, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("logs %s", id)
	f.logOptions = append(f.logOptions, o)
	if f.LogsErr != nil {
		return nil, false, f.LogsErr
	}
	s := &LogStream{
		chunks: append([]string(nil), f.LogChunks...), follow: o.Follow, done: make(chan struct{}),
		ctx: ctx, delay: f.LogChunkDelay,
	}
	f.logStreams = append(f.logStreams, s)
	return s, f.LogsTTY, nil
}

// LogStream yields the configured chunks one per Read. In follow mode it then
// blocks until closed (like a live container); otherwise it returns EOF.
type LogStream struct {
	mu     sync.Mutex
	chunks []string
	follow bool
	closed bool
	done   chan struct{}
	ctx    context.Context
	delay  time.Duration
}

// Read implements io.Reader.
func (s *LogStream) Read(p []byte) (int, error) {
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-s.ctx.Done():
			return 0, s.ctx.Err()
		}
	}
	s.mu.Lock()
	if len(s.chunks) > 0 {
		c := s.chunks[0]
		s.chunks = s.chunks[1:]
		s.mu.Unlock()
		return copy(p, c), nil
	}
	follow := s.follow
	s.mu.Unlock()
	if !follow {
		return 0, io.EOF
	}
	<-s.done
	return 0, io.EOF
}

// Close implements io.Closer.
func (s *LogStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
	return nil
}

// Closed reports whether Close was called.
func (s *LogStream) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

var _ docker.API = (*FakeAPI)(nil)
