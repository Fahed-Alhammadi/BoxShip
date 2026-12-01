package dockertest

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/mount"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// VolumeState is the fake's state for volumes and the volume-browse helper
// container (M2 plan Tasks 14-15). It is embedded in FakeAPI, so its
// exported fields are set as f.Field. Methods for the docker.Volumes
// interface go in this file and lock f.mu.
//
// A container created with the label boxship.helper=volume-browse
// "runs" the helper: AttachContainer returns HelperOutput[key] on stdout and
// HelperStderr on stderr (stdcopy-framed like the engine), where key is the
// helper's command and path, e.g. "list " or "read a/b.txt". WaitContainer
// returns HelperExit.
type VolumeState struct {
	volumes     map[string]*Volume
	volumeOrder []string

	//
	// A helper on a host folder (docker.BindHelperRequest) first looks up
	// the key with the full host path ("read /srv/app/compose.yaml"), then
	// the plain key ("read compose.yaml").
	HelperOutput map[string][]byte
	HelperStderr string
	HelperExit   int
	// HelperHang makes the helper never finish: its stream and wait block
	// until the context ends (for timeout tests).
	HelperHang bool
	// MissingBindSources are host paths that do not exist: creating a
	// container with a bind mount of one fails like the engine ("bind
	// source path does not exist").
	MissingBindSources []string
	// LastVolumeCreate is the most recent CreateVolume request.
	LastVolumeCreate *docker.VolumeCreate
}

// Volume is one stateful fake volume.
type Volume struct {
	Name       string // filled by CreateVolume when empty (64 hex)
	Driver     string // AddVolume defaults to "local"
	Mountpoint string
	Scope      string
	Created    time.Time
	Labels     map[string]string
	Options    map[string]string
}

// AddVolume adds a stateful volume.
func (f *FakeAPI) AddVolume(v Volume) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addVolume(&v)
}

// HasVolume reports whether the volume exists.
func (f *FakeAPI) HasVolume(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.volumes[name]
	return ok
}

func (f *FakeAPI) addVolume(v *Volume) string {
	if v.Name == "" {
		v.Name = f.newID("volume")
	}
	if v.Driver == "" {
		v.Driver = "local"
	}
	if v.Scope == "" {
		v.Scope = "local"
	}
	if v.Mountpoint == "" {
		v.Mountpoint = "/var/lib/docker/volumes/" + v.Name + "/_data"
	}
	if v.Created.IsZero() {
		v.Created = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if f.volumes == nil {
		f.volumes = make(map[string]*Volume)
	}
	if _, ok := f.volumes[v.Name]; !ok {
		f.volumeOrder = append(f.volumeOrder, v.Name)
	}
	f.volumes[v.Name] = v
	return v.Name
}

func (v *Volume) summary() docker.VolumeSummary {
	return docker.VolumeSummary{
		Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, Scope: v.Scope, Created: v.Created,
		Labels: v.Labels, Options: v.Options, Anonymous: docker.AnonymousVolume(v.Name, v.Labels),
		UsedBy: []string{},
	}
}

// volumeInUse reports whether a stateful container mounts the volume.
// Caller holds f.mu.
func (f *FakeAPI) volumeInUse(name string) bool {
	for _, id := range f.order {
		for _, m := range f.containers[id].Mounts {
			if m.Type == "volume" && m.Name == name {
				return true
			}
		}
	}
	return false
}

func noSuchVolume(name string) error {
	return docker.NewError(docker.ErrNotFound, "get "+name+": no such volume")
}

// ListVolumes implements docker.API: the stateful volumes sorted by name.
func (f *FakeAPI) ListVolumes(context.Context) ([]docker.VolumeSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("volume-list")
	if err := f.fail("ListVolumes"); err != nil {
		return nil, err
	}
	out := []docker.VolumeSummary{}
	for _, name := range f.volumeOrder {
		out = append(out, f.volumes[name].summary())
	}
	slices.SortFunc(out, func(a, b docker.VolumeSummary) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// InspectVolume implements docker.API.
func (f *FakeAPI) InspectVolume(_ context.Context, name string) (docker.VolumeDetails, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("volume-inspect %s", name)
	if err := f.fail("InspectVolume"); err != nil {
		return docker.VolumeDetails{}, err
	}
	v, ok := f.volumes[name]
	if !ok {
		return docker.VolumeDetails{}, noSuchVolume(name)
	}
	raw, err := json.Marshal(map[string]any{
		"Name": v.Name, "Driver": v.Driver, "Mountpoint": v.Mountpoint, "Scope": v.Scope,
		"CreatedAt": v.Created.Format(time.RFC3339), "Labels": v.Labels, "Options": v.Options,
	})
	if err != nil {
		return docker.VolumeDetails{}, err
	}
	return docker.VolumeDetails{Summary: v.summary(), Raw: raw}, nil
}

// CreateVolume implements docker.API: records "volume-create <name>
// <driver>". Like the engine, creating an existing name returns it.
func (f *FakeAPI) CreateVolume(_ context.Context, c docker.VolumeCreate) (docker.VolumeSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("volume-create %s %s", c.Name, c.Driver)
	cp := c
	f.LastVolumeCreate = &cp
	if err := f.fail("CreateVolume"); err != nil {
		return docker.VolumeSummary{}, err
	}
	if v, ok := f.volumes[c.Name]; ok {
		return v.summary(), nil
	}
	v := &Volume{Name: c.Name, Driver: c.Driver, Labels: c.Labels, Options: c.DriverOpts}
	f.addVolume(v)
	return v.summary(), nil
}

// RemoveVolume implements docker.API: records "volume-remove <name>
// force=<bool>". A volume mounted by a stateful container is a conflict.
func (f *FakeAPI) RemoveVolume(_ context.Context, name string, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("volume-remove %s force=%t", name, force)
	if err := f.fail("RemoveVolume"); err != nil {
		return err
	}
	if _, ok := f.volumes[name]; !ok {
		if force {
			return nil
		}
		return noSuchVolume(name)
	}
	if f.volumeInUse(name) {
		return docker.NewError(docker.ErrConflict, "remove "+name+": volume is in use")
	}
	delete(f.volumes, name)
	f.volumeOrder = slices.DeleteFunc(f.volumeOrder, func(x string) bool { return x == name })
	return nil
}

// PruneVolumes implements docker.API: records "volume-prune all=<bool>" and
// removes unused volumes (anonymous ones only unless all).
func (f *FakeAPI) PruneVolumes(_ context.Context, all bool) (docker.PruneReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("volume-prune all=%t", all)
	if err := f.fail("PruneVolumes"); err != nil {
		return docker.PruneReport{}, err
	}
	rep := docker.PruneReport{Deleted: []string{}}
	for _, name := range slices.Clone(f.volumeOrder) {
		v := f.volumes[name]
		if f.volumeInUse(name) || (!all && !docker.AnonymousVolume(v.Name, v.Labels)) {
			continue
		}
		rep.Deleted = append(rep.Deleted, name)
		delete(f.volumes, name)
		f.volumeOrder = slices.DeleteFunc(f.volumeOrder, func(x string) bool { return x == name })
	}
	return rep, nil
}

// helperKey returns the HelperOutput key of a helper container's command.
func helperKey(c *Container) string {
	if c.Req.Config == nil || len(c.Req.Config.Cmd) < 3 {
		return ""
	}
	return c.Req.Config.Cmd[1] + " " + c.Req.Config.Cmd[2]
}

// helperOutput returns the scripted stdout of a helper container. Caller
// holds f.mu.
func (f *FakeAPI) helperOutput(c *Container) []byte {
	if src := helperBindSource(c); src != "" && c.Req.Config != nil && len(c.Req.Config.Cmd) >= 3 {
		if out, ok := f.HelperOutput[c.Req.Config.Cmd[1]+" "+path.Join(src, c.Req.Config.Cmd[2])]; ok {
			return out
		}
	}
	return f.HelperOutput[helperKey(c)]
}

// helperBindSource is the host folder a bind helper reads, or "".
func helperBindSource(c *Container) string {
	if c.Req.Host == nil {
		return ""
	}
	for _, m := range c.Req.Host.Mounts {
		if m.Type == mount.TypeBind && m.Target == docker.HelperMountPoint {
			return m.Source
		}
	}
	return ""
}

// checkBindSources fails like the engine when a bind mount's host path is
// in MissingBindSources. Caller holds f.mu.
func (f *FakeAPI) checkBindSources(req docker.CreateRequest) error {
	if req.Host == nil {
		return nil
	}
	for _, m := range req.Host.Mounts {
		if m.Type == mount.TypeBind && slices.Contains(f.MissingBindSources, m.Source) {
			return docker.NewError(docker.ErrInvalid, `invalid mount config for type "bind": bind source path does not exist: `+m.Source)
		}
	}
	return nil
}

// AttachContainer implements docker.API: records "attach <id>". For a
// helper container the stream is HelperOutput[key] + HelperStderr, framed
// like the engine's; other containers get an empty stream.
func (f *FakeAPI) AttachContainer(ctx context.Context, id string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("attach %s", id)
	if err := f.fail("AttachContainer"); err != nil {
		return nil, err
	}
	c := f.lookup(id)
	if c == nil {
		return nil, noSuchContainer(id)
	}
	if f.HelperHang {
		return newHangReader(ctx), nil
	}
	var buf bytes.Buffer
	if c.Labels[docker.HelperLabel] == docker.HelperLabelValue {
		if out := f.helperOutput(c); len(out) > 0 {
			writeFrame(&buf, stdcopy.Stdout, out)
		}
		if f.HelperStderr != "" {
			writeFrame(&buf, stdcopy.Stderr, []byte(f.HelperStderr))
		}
	}
	return io.NopCloser(&buf), nil
}

// writeFrame writes p as stdcopy frames of stream t (at most 32 KiB each).
func writeFrame(buf *bytes.Buffer, t stdcopy.StdType, p []byte) {
	for len(p) > 0 {
		n := min(len(p), 32<<10)
		hdr := make([]byte, 8)
		hdr[0] = byte(t)
		binary.BigEndian.PutUint32(hdr[4:], uint32(n))
		buf.Write(hdr)
		buf.Write(p[:n])
		p = p[n:]
	}
}

// WaitContainer implements docker.API: records "wait <id>", marks the
// container exited and returns HelperExit.
func (f *FakeAPI) WaitContainer(ctx context.Context, id string) (int, error) {
	f.mu.Lock()
	f.record("wait %s", id)
	if err := f.fail("WaitContainer"); err != nil {
		f.mu.Unlock()
		return 0, err
	}
	c := f.lookup(id)
	if c == nil {
		f.mu.Unlock()
		return 0, noSuchContainer(id)
	}
	if f.HelperHang {
		f.mu.Unlock()
		<-ctx.Done()
		return 0, ctx.Err()
	}
	defer f.mu.Unlock()
	c.State = "exited"
	return f.HelperExit, nil
}

// hangReader blocks until its context ends or it is closed.
type hangReader struct {
	ctx  context.Context
	once sync.Once
	done chan struct{}
}

func newHangReader(ctx context.Context) *hangReader {
	return &hangReader{ctx: ctx, done: make(chan struct{})}
}

func (h *hangReader) Read([]byte) (int, error) {
	select {
	case <-h.ctx.Done():
		return 0, h.ctx.Err()
	case <-h.done:
		return 0, io.ErrClosedPipe
	}
}

func (h *hangReader) Close() error {
	h.once.Do(func() { close(h.done) })
	return nil
}
