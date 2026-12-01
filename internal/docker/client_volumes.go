package docker

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
)

func volumeSummaryOf(v volume.Volume) VolumeSummary {
	sum := VolumeSummary{
		Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, Scope: v.Scope,
		Labels: v.Labels, Options: v.Options, Anonymous: AnonymousVolume(v.Name, v.Labels),
		UsedBy: []string{},
	}
	if t, err := time.Parse(time.RFC3339Nano, v.CreatedAt); err == nil {
		sum.Created = t.UTC()
	}
	return sum
}

func (s *sdkClient) ListVolumes(ctx context.Context) ([]VolumeSummary, error) {
	res, err := s.c.VolumeList(ctx, client.VolumeListOptions{})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]VolumeSummary, 0, len(res.Items))
	for _, v := range res.Items {
		out = append(out, volumeSummaryOf(v))
	}
	slices.SortFunc(out, func(a, b VolumeSummary) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (s *sdkClient) InspectVolume(ctx context.Context, name string) (VolumeDetails, error) {
	res, err := s.c.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if err != nil {
		return VolumeDetails{}, mapErr(err)
	}
	return VolumeDetails{Summary: volumeSummaryOf(res.Volume), Raw: res.Raw}, nil
}

func (s *sdkClient) CreateVolume(ctx context.Context, c VolumeCreate) (VolumeSummary, error) {
	res, err := s.c.VolumeCreate(ctx, client.VolumeCreateOptions{
		Name: c.Name, Driver: c.Driver, DriverOpts: c.DriverOpts, Labels: c.Labels,
	})
	if err != nil {
		return VolumeSummary{}, mapErr(err)
	}
	return volumeSummaryOf(res.Volume), nil
}

func (s *sdkClient) RemoveVolume(ctx context.Context, name string, force bool) error {
	_, err := s.c.VolumeRemove(ctx, name, client.VolumeRemoveOptions{Force: force})
	return mapErr(err)
}

func (s *sdkClient) PruneVolumes(ctx context.Context, all bool) (PruneReport, error) {
	res, err := s.c.VolumePrune(ctx, client.VolumePruneOptions{All: all})
	if err != nil {
		return PruneReport{}, mapErr(err)
	}
	deleted := res.Report.VolumesDeleted
	if deleted == nil {
		deleted = []string{}
	}
	return PruneReport{Deleted: deleted, SpaceReclaimed: res.Report.SpaceReclaimed}, nil
}

func (s *sdkClient) AttachContainer(ctx context.Context, id string) (io.ReadCloser, error) {
	res, err := s.c.ContainerAttach(ctx, id, client.ContainerAttachOptions{Stream: true, Stdout: true, Stderr: true})
	if err != nil {
		return nil, mapErr(err)
	}
	return &hijackedReader{res: res.HijackedResponse}, nil
}

// hijackedReader reads an attach stream; Close closes the connection.
type hijackedReader struct{ res client.HijackedResponse }

func (h *hijackedReader) Read(p []byte) (int, error) { return h.res.Reader.Read(p) }
func (h *hijackedReader) Close() error {
	h.res.Close()
	return nil
}

func (s *sdkClient) WaitContainer(ctx context.Context, id string) (int, error) {
	res := s.c.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	select {
	case r := <-res.Result:
		if r.Error != nil && r.Error.Message != "" {
			return int(r.StatusCode), errors.New(r.Error.Message)
		}
		return int(r.StatusCode), nil
	case err := <-res.Error:
		return 0, mapErr(err)
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}
