package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const composeProjectLabel = "com.docker.compose.project"

type sdkClient struct{ c *client.Client }

// NewClient wraps the Docker SDK client (API version negotiation is on by
// default in this SDK). Construction does not contact the daemon.
func NewClient(dockerHost string) (API, error) {
	c, err := client.New(client.WithHost(dockerHost))
	if err != nil {
		return nil, fmt.Errorf("docker client: %w", err)
	}
	return &sdkClient{c: c}, nil
}

// maxInfoPathBytes is Linux's longest path.
const maxInfoPathBytes = 4096

// infoText is a text field of the engine's version or info as it may be
// kept and shown: printable, at most MaxInfoTextBytes. The engine of an
// agent host is untrusted input.
func infoText(s string) string { return PrintableText(s, MaxInfoTextBytes) }

// PrintableText keeps the printable characters of s, at most max bytes.
func PrintableText(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > max {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (s *sdkClient) Ping(ctx context.Context) (EngineInfo, error) {
	if _, err := s.c.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true}); err != nil {
		return EngineInfo{}, mapErr(err)
	}
	v, err := s.c.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		return EngineInfo{}, mapErr(err)
	}
	return EngineInfo{Version: infoText(v.Version), OS: infoText(v.Os), Arch: infoText(v.Arch)}, nil
}

func (s *sdkClient) Info(ctx context.Context) (HostInfo, error) {
	res, err := s.c.Info(ctx, client.InfoOptions{})
	if err != nil {
		return HostInfo{}, mapErr(err)
	}
	i := res.Info
	h := HostInfo{
		Name: infoText(i.Name), ServerVersion: infoText(i.ServerVersion), OS: infoText(i.OperatingSystem), OSType: infoText(i.OSType),
		KernelVersion: infoText(i.KernelVersion), Arch: infoText(i.Architecture), StorageDriver: infoText(i.Driver),
		CPUs: i.NCPU, MemTotal: i.MemTotal,
		Containers: i.Containers, Running: i.ContainersRunning, Paused: i.ContainersPaused,
		Stopped: i.ContainersStopped, Images: i.Images, ID: infoText(i.ID),
	}
	if len(i.DockerRootDir) <= maxInfoPathBytes { // a cut path would be another folder
		h.DockerRootDir = i.DockerRootDir
	}
	for name := range i.Runtimes {
		if len(h.Runtimes) < MaxInfoRuntimes && name != "" && len(name) <= MaxInfoNameBytes {
			h.Runtimes = append(h.Runtimes, name)
		}
	}
	slices.Sort(h.Runtimes)
	if len(i.DefaultRuntime) <= MaxInfoNameBytes {
		h.DefaultRuntime = i.DefaultRuntime
	}
	for _, d := range i.DiscoveredDevices {
		if len(h.CDIDevices) < MaxInfoCDIDevices && d.ID != "" && len(d.ID) <= MaxInfoNameBytes {
			h.CDIDevices = append(h.CDIDevices, d.ID)
		}
	}
	// The API version is only in `docker version`; leave it empty if that fails.
	if v, err := s.c.ServerVersion(ctx, client.ServerVersionOptions{}); err == nil {
		h.APIVersion = infoText(v.APIVersion)
	}
	return h, nil
}

func (s *sdkClient) DiskUsage(ctx context.Context) (DiskUsage, error) {
	res, err := s.c.DiskUsage(ctx, client.DiskUsageOptions{Containers: true, Images: true, Volumes: true, BuildCache: true})
	if err != nil {
		return DiskUsage{}, mapErr(err)
	}
	row := func(count, active, size, reclaimable int64) DiskUsageRow {
		return DiskUsageRow{Count: int(count), Active: int(active), Size: size, Reclaimable: reclaimable}
	}
	return DiskUsage{
		Images:     row(res.Images.TotalCount, res.Images.ActiveCount, res.Images.TotalSize, res.Images.Reclaimable),
		Containers: row(res.Containers.TotalCount, res.Containers.ActiveCount, res.Containers.TotalSize, res.Containers.Reclaimable),
		Volumes:    row(res.Volumes.TotalCount, res.Volumes.ActiveCount, res.Volumes.TotalSize, res.Volumes.Reclaimable),
		BuildCache: row(res.BuildCache.TotalCount, res.BuildCache.ActiveCount, res.BuildCache.TotalSize, res.BuildCache.Reclaimable),
	}, nil
}

func (s *sdkClient) ListContainers(ctx context.Context, all bool) ([]ContainerSummary, error) {
	res, err := s.c.ContainerList(ctx, client.ContainerListOptions{All: all})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]ContainerSummary, 0, len(res.Items))
	for _, c := range res.Items {
		out = append(out, summaryOf(c))
	}
	return out, nil
}

func (s *sdkClient) ContainerAction(ctx context.Context, id string, a Action) error {
	var err error
	switch a {
	case Start:
		_, err = s.c.ContainerStart(ctx, id, client.ContainerStartOptions{})
	case Stop:
		_, err = s.c.ContainerStop(ctx, id, client.ContainerStopOptions{})
	case Restart:
		_, err = s.c.ContainerRestart(ctx, id, client.ContainerRestartOptions{})
	case Pause:
		_, err = s.c.ContainerPause(ctx, id, client.ContainerPauseOptions{})
	case Unpause:
		_, err = s.c.ContainerUnpause(ctx, id, client.ContainerUnpauseOptions{})
	case Kill:
		_, err = s.c.ContainerKill(ctx, id, client.ContainerKillOptions{})
	default:
		return fmt.Errorf("unknown action %q", a)
	}
	return mapErr(err)
}

func (s *sdkClient) RemoveContainer(ctx context.Context, id string, force, volumes bool) error {
	_, err := s.c.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: force, RemoveVolumes: volumes})
	return mapErr(err)
}

func (s *sdkClient) ContainerLogs(ctx context.Context, id string, o LogOptions) (io.ReadCloser, bool, error) {
	insp, err := s.c.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, false, mapErr(err)
	}
	tty := insp.Container.Config != nil && insp.Container.Config.Tty
	rc, err := s.c.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: o.Stdout, ShowStderr: o.Stderr, Since: o.Since,
		Timestamps: o.Timestamps, Follow: o.Follow, Tail: strconv.Itoa(o.Tail),
	})
	if err != nil {
		return nil, false, mapErr(err)
	}
	return logStream(rc, tty), tty, nil
}

func summaryOf(c container.Summary) ContainerSummary {
	name := ""
	if len(c.Names) > 0 {
		name = strings.TrimPrefix(c.Names[0], "/")
	}
	ports := make([]Port, 0, len(c.Ports))
	for _, p := range c.Ports {
		ip := ""
		if p.IP.IsValid() {
			ip = p.IP.String()
		}
		ports = append(ports, Port{IP: ip, Private: p.PrivatePort, Public: p.PublicPort, Type: p.Type})
	}
	var mounts []MountPoint
	for _, m := range c.Mounts {
		mounts = append(mounts, MountPoint{
			Type: string(m.Type), Name: m.Name, Source: m.Source, Destination: m.Destination, RW: m.RW,
		})
	}
	return ContainerSummary{
		ID: c.ID, Name: name, Image: c.Image, ImageID: c.ImageID,
		State: string(c.State), Status: c.Status,
		Created:        time.Unix(c.Created, 0).UTC(),
		Ports:          ports,
		Labels:         c.Labels,
		ComposeProject: c.Labels[composeProjectLabel],
		Mounts:         mounts,
	}
}

func (s *sdkClient) InspectContainer(ctx context.Context, id string) (ContainerDetails, error) {
	res, err := s.c.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return ContainerDetails{}, mapErr(err)
	}
	return detailsOfInspect(res.Container, res.Raw), nil
}

// detailsOfInspect builds ContainerDetails from an inspect result.
func detailsOfInspect(c container.InspectResponse, raw json.RawMessage) ContainerDetails {
	d := ContainerDetails{Summary: summaryOfInspect(c), Raw: raw}
	if c.Config != nil {
		d.ImageRef = c.Config.Image
	}
	if md := c.ImageManifestDescriptor; md != nil && md.Platform != nil {
		d.ManifestPlatform = Platform{OS: md.Platform.OS, Arch: md.Platform.Architecture, Variant: md.Platform.Variant}
	}
	d.State.RestartCount = c.RestartCount
	if st := c.State; st != nil {
		d.State.Status = string(st.Status)
		d.State.ExitCode = st.ExitCode
		if st.Health != nil && st.Health.Status != container.NoHealthcheck {
			d.State.Health = string(st.Health.Status)
		}
		if t, err := time.Parse(time.RFC3339Nano, st.StartedAt); err == nil && t.Year() > 1 {
			d.State.StartedAt = t.UTC()
		}
	}
	return d
}

// summaryOfInspect fills the list-style summary from an inspect result.
// Status is left empty: the engine only computes it for lists.
func summaryOfInspect(c container.InspectResponse) ContainerSummary {
	sum := ContainerSummary{ID: c.ID, Name: strings.TrimPrefix(c.Name, "/"), ImageID: c.Image}
	if t, err := time.Parse(time.RFC3339Nano, c.Created); err == nil {
		sum.Created = t.UTC()
	}
	if c.State != nil {
		sum.State = string(c.State.Status)
	}
	if c.Config != nil {
		sum.Image = c.Config.Image
		sum.Labels = c.Config.Labels
		sum.ComposeProject = c.Config.Labels[composeProjectLabel]
	}
	if c.NetworkSettings != nil {
		for p, bindings := range c.NetworkSettings.Ports {
			for _, b := range bindings {
				port := Port{Private: p.Num(), Type: string(p.Proto())}
				if b.HostIP.IsValid() {
					port.IP = b.HostIP.String()
				}
				if n, err := strconv.ParseUint(b.HostPort, 10, 16); err == nil {
					port.Public = uint16(n)
				}
				sum.Ports = append(sum.Ports, port)
			}
		}
	}
	slices.SortFunc(sum.Ports, func(a, b Port) int {
		return cmp.Or(cmp.Compare(a.Private, b.Private), cmp.Compare(a.Type, b.Type), cmp.Compare(a.IP, b.IP))
	})
	for _, m := range c.Mounts {
		sum.Mounts = append(sum.Mounts, MountPoint{
			Type: string(m.Type), Name: m.Name, Source: m.Source, Destination: m.Destination, RW: m.RW,
		})
	}
	return sum
}

func (s *sdkClient) RenameContainer(ctx context.Context, id, name string) error {
	_, err := s.c.ContainerRename(ctx, id, client.ContainerRenameOptions{NewName: name})
	return mapErr(err)
}

func (s *sdkClient) CreateContainer(ctx context.Context, req CreateRequest) (string, []string, error) {
	res, err := s.c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: req.Name, Config: req.Config, HostConfig: req.Host, NetworkingConfig: req.Networking,
	})
	if err != nil {
		return "", nil, mapErr(err)
	}
	return res.ID, res.Warnings, nil
}

// logStream turns the engine's log response into plain text: a TTY
// container's logs are raw bytes already; others are stdcopy-framed.
func logStream(rc io.ReadCloser, tty bool) io.ReadCloser {
	if tty {
		return rc
	}
	return demux(rc)
}

// demux converts a stdcopy-framed stream into one plain-text stream in
// arrival order. Closing the result closes the source.
func demux(src io.ReadCloser) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() {
		_, err := demuxCopy(pw, pw, src)
		src.Close()
		pw.CloseWithError(err) // nil err closes with EOF
	}()
	return &demuxReader{PipeReader: pr, src: src}
}

type demuxReader struct {
	*io.PipeReader
	src io.Closer
}

func (d *demuxReader) Close() error {
	d.src.Close()
	return d.PipeReader.Close()
}
