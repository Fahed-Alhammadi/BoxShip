package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/moby/moby/api/types/build"
	"github.com/moby/moby/client"
)

func (s *sdkClient) PullImage(ctx context.Context, ref string, o PullOptions) (io.ReadCloser, error) {
	res, err := s.c.ImagePull(ctx, ref, client.ImagePullOptions{RegistryAuth: o.RegistryAuth})
	if err != nil {
		return nil, mapErr(err)
	}
	return res, nil
}

// noneTag is how the engine lists an untagged image.
const noneTag = "<none>:<none>"

// realTags drops the engine's "<none>:<none>" and "<none>@<none>" placeholders.
func realTags(in []string) []string {
	out := []string{}
	for _, t := range in {
		if t != noneTag && t != "<none>@<none>" {
			out = append(out, t)
		}
	}
	return out
}

func (s *sdkClient) ListImages(ctx context.Context) ([]ImageSummary, error) {
	res, err := s.c.ImageList(ctx, client.ImageListOptions{})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]ImageSummary, 0, len(res.Items))
	for _, i := range res.Items {
		tags := realTags(i.RepoTags)
		out = append(out, ImageSummary{
			ID: i.ID, RepoTags: tags, RepoDigests: realTags(i.RepoDigests),
			Created: time.Unix(i.Created, 0).UTC(), Size: i.Size, Labels: i.Labels,
			Dangling: len(tags) == 0,
		})
	}
	return out, nil
}

func (s *sdkClient) InspectImage(ctx context.Context, id string) (json.RawMessage, error) {
	var raw bytes.Buffer
	if _, err := s.c.ImageInspect(ctx, id, client.ImageInspectWithRawResponse(&raw)); err != nil {
		return nil, mapErr(err)
	}
	return json.RawMessage(raw.Bytes()), nil
}

func (s *sdkClient) ImageHistory(ctx context.Context, id string) ([]HistoryItem, error) {
	res, err := s.c.ImageHistory(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]HistoryItem, 0, len(res.Items))
	for _, h := range res.Items {
		tags := h.Tags
		if tags == nil {
			tags = []string{}
		}
		out = append(out, HistoryItem{
			ID: h.ID, Created: time.Unix(h.Created, 0).UTC(), CreatedBy: h.CreatedBy,
			Size: h.Size, Tags: tags, Comment: h.Comment,
		})
	}
	return out, nil
}

func (s *sdkClient) TagImage(ctx context.Context, id, ref string) error {
	_, err := s.c.ImageTag(ctx, client.ImageTagOptions{Source: id, Target: ref})
	return mapErr(err)
}

func (s *sdkClient) RemoveImage(ctx context.Context, ref string, force bool) (RemoveReport, error) {
	// PruneChildren matches `docker rmi` (untagged parent layers go too).
	res, err := s.c.ImageRemove(ctx, ref, client.ImageRemoveOptions{Force: force, PruneChildren: true})
	if err != nil {
		return RemoveReport{}, mapErr(err)
	}
	rep := RemoveReport{Untagged: []string{}, Deleted: []string{}}
	for _, d := range res.Items {
		if d.Untagged != "" {
			rep.Untagged = append(rep.Untagged, d.Untagged)
		}
		if d.Deleted != "" {
			rep.Deleted = append(rep.Deleted, d.Deleted)
		}
	}
	return rep, nil
}

func (s *sdkClient) PruneImages(ctx context.Context, all bool) (PruneReport, error) {
	// dangling=true: untagged only; dangling=false: every unused image.
	dangling := "true"
	if all {
		dangling = "false"
	}
	f := make(client.Filters).Add("dangling", dangling)
	res, err := s.c.ImagePrune(ctx, client.ImagePruneOptions{Filters: f})
	if err != nil {
		return PruneReport{}, mapErr(err)
	}
	rep := PruneReport{Deleted: []string{}, SpaceReclaimed: res.Report.SpaceReclaimed}
	for _, d := range res.Report.ImagesDeleted {
		if d.Deleted != "" {
			rep.Deleted = append(rep.Deleted, d.Deleted)
		}
	}
	return rep, nil
}

func (s *sdkClient) BuildImage(ctx context.Context, buildCtx io.Reader, o BuildOptions) (io.ReadCloser, error) {
	opts := client.ImageBuildOptions{
		Tags: o.Tags, Dockerfile: o.Dockerfile, BuildArgs: o.BuildArgs, Labels: o.Labels,
		PullParent: o.Pull, NoCache: o.NoCache, RemoteContext: o.RemoteContext,
		AuthConfigs: registryAuthConfigs(o.AuthConfigs),
		Remove:      true, // like `docker build`: remove intermediate containers
		// The classic builder: BuildKit (version 2) needs a client-side
		// session (gRPC over a hijacked connection) that the plain API call
		// cannot provide. See the plan's Risks.
		Version: build.BuilderV1,
	}
	var body io.Reader
	if o.RemoteContext == "" {
		body = buildCtx
	}
	res, err := s.c.ImageBuild(ctx, body, opts)
	if err != nil {
		return nil, mapErr(err)
	}
	return res.Body, nil
}

func (s *sdkClient) SaveImages(ctx context.Context, refs []string) (io.ReadCloser, error) {
	res, err := s.c.ImageSave(ctx, refs)
	if err != nil {
		return nil, mapErr(err)
	}
	return res, nil
}

func (s *sdkClient) LoadImages(ctx context.Context, r io.Reader) (io.ReadCloser, error) {
	res, err := s.c.ImageLoad(ctx, r)
	if err != nil {
		return nil, mapErr(err)
	}
	return res, nil
}
