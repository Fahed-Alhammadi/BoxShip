package docker_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
)

const (
	digestA = "sha256:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB = "sha256:" + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func engineClient(t *testing.T) (docker.API, *enginetest.Engine) {
	t.Helper()
	sock, e := enginetest.Start(t)
	api, err := docker.NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	return api, e
}

func TestDistributionInspectClient(t *testing.T) {
	api, e := engineClient(t)
	ctx := context.Background()
	e.Lock()
	e.Distribution = map[string]enginetest.DistributionAnswer{
		"ghcr.io/o/a:1":                 {Digest: digestA, Platforms: []string{"linux/amd64", "linux/arm64"}},
		"docker.io/library/nginx:1":     {Status: 500, Message: "toomanyrequests: You have reached your pull rate limit"},
		"ghcr.io/o/private:1":           {Status: 401, Message: "unauthorized: authentication required"},
		"ghcr.io/o/denied:1":            {Status: 500, Message: "denied: requested access to the resource is denied"},
		"ghcr.io/o/limit:1":             {Status: 429, Message: "slow down"},
		"ghcr.io/o/huge:1":              {Body: `{"Descriptor":{"digest":"` + digestA + `"},"Platforms":[` + strings.Repeat(`{"os":"linux"},`, 80000) + `{}]}`},
		"ghcr.io/o/baddigest:1":         {Digest: "sha256:XYZ"},
		"localhost:5000/team/app:2.0.1": {Digest: digestB},
	}
	e.Unlock()

	info, err := api.DistributionInspect(ctx, "ghcr.io/o/a:1", docker.PullOptions{RegistryAuth: "c2VjcmV0"})
	if err != nil {
		t.Fatal(err)
	}
	if info.Digest != digestA || !slices.Equal(info.Platforms, []string{"linux/amd64", "linux/arm64"}) || info.MediaType == "" {
		t.Fatalf("info %+v", info)
	}
	if _, err := api.DistributionInspect(ctx, "localhost:5000/team/app:2.0.1", docker.PullOptions{}); err != nil {
		t.Fatal(err)
	}
	calls := e.DistCalls()
	if len(calls) != 2 || calls[0].Ref != "ghcr.io/o/a:1" || calls[0].Auth != "c2VjcmV0" ||
		calls[1].Ref != "localhost:5000/team/app:2.0.1" || calls[1].Auth != "" {
		t.Fatalf("calls %+v", calls)
	}

	for ref, kind := range map[string]error{
		"nginx:1":             docker.ErrRateLimited, // normalized to docker.io/library/nginx:1
		"ghcr.io/o/private:1": docker.ErrUnauthorized,
		"ghcr.io/o/denied:1":  docker.ErrUnauthorized,
		"ghcr.io/o/limit:1":   docker.ErrRateLimited,
		"ghcr.io/o/missing:1": docker.ErrNotFound,
		"ghcr.io/o/huge:1":    docker.ErrMessageTooLarge,
	} {
		if _, err := api.DistributionInspect(ctx, ref, docker.PullOptions{}); !errors.Is(err, kind) {
			t.Errorf("%s: got %v, want %v", ref, err, kind)
		}
	}
	if _, err := api.DistributionInspect(ctx, "ghcr.io/o/baddigest:1", docker.PullOptions{}); err == nil {
		t.Error("invalid digest accepted")
	}
	// References that do not parse never reach the engine.
	before := len(e.DistCalls())
	for _, ref := range []string{"", "UPPER/x:1", "a/../b:1", "x:1?y=2", "x:1#f", "a b:1", "x%2f:1"} {
		if _, err := api.DistributionInspect(ctx, ref, docker.PullOptions{}); !errors.Is(err, docker.ErrInvalid) {
			t.Errorf("%q: %v", ref, err)
		}
	}
	if n := len(e.DistCalls()); n != before {
		t.Fatalf("invalid references sent: %v", e.DistCalls()[before:])
	}
}

func TestImageMeta(t *testing.T) {
	labels := map[string]string{"org.opencontainers.image.version": "1.0.0", "org.opencontainers.image.title": "BoxShip"}
	check := func(t *testing.T, api docker.API) {
		t.Helper()
		ctx := context.Background()
		for _, ref := range []string{"ghcr.io/o/a:1", "ghcr.io/o/a@" + digestA, digestB} {
			m, err := api.ImageMeta(ctx, ref)
			if err != nil {
				t.Fatalf("%s: %v", ref, err)
			}
			if m.ID != digestB || !slices.Contains(m.RepoDigests, "ghcr.io/o/a@"+digestA) ||
				!slices.Contains(m.RepoTags, "ghcr.io/o/a:1") || m.Labels["org.opencontainers.image.version"] != "1.0.0" ||
				m.OS != "linux" || m.Arch != "amd64" {
				t.Fatalf("%s: meta %+v", ref, m)
			}
		}
		if _, err := api.ImageMeta(ctx, "ghcr.io/o/none:1"); !errors.Is(err, docker.ErrNotFound) {
			t.Fatalf("missing: %v", err)
		}
	}
	t.Run("client", func(t *testing.T) {
		api, e := engineClient(t)
		e.AddImage(enginetest.Image{ID: digestB, RepoTags: []string{"ghcr.io/o/a:1"}, RepoDigests: []string{"ghcr.io/o/a@" + digestA}, Labels: labels})
		check(t, api)
	})
	t.Run("fake", func(t *testing.T) {
		f := &dockertest.FakeAPI{}
		f.AddImage(dockertest.Image{ID: digestB, RepoTags: []string{"ghcr.io/o/a:1"}, RepoDigests: []string{"ghcr.io/o/a@" + digestA}, Labels: labels})
		check(t, f)
	})
}

func TestContainerStateFromInspect(t *testing.T) {
	api, e := engineClient(t)
	e.SetContainers(enginetest.Container{ID: strings.Repeat("c1", 32), Name: "app", Image: "ghcr.io/o/a:1",
		ImageID: digestB, State: "running", Health: "starting", RestartCount: 2, ExitCode: 0})
	d, err := api.InspectContainer(context.Background(), "app")
	if err != nil {
		t.Fatal(err)
	}
	if d.ImageRef != "ghcr.io/o/a:1" || d.Summary.ImageID != digestB || d.State.Status != "running" ||
		d.State.Health != "starting" || d.State.RestartCount != 2 || d.State.StartedAt.IsZero() {
		t.Fatalf("details %+v", d.State)
	}
	// No health check reports "".
	e.SetContainers(enginetest.Container{ID: strings.Repeat("c2", 32), Name: "plain", Image: "x:1", State: "exited", ExitCode: 3})
	d, _ = api.InspectContainer(context.Background(), "plain")
	if d.State.Health != "" || d.State.Status != "exited" || d.State.ExitCode != 3 {
		t.Fatalf("plain %+v", d.State)
	}
}

func TestExecRunClient(t *testing.T) {
	api, e := engineClient(t)
	e.Lock()
	e.ExecExit = map[string]int{"boxship healthcheck --connected": 1}
	e.Unlock()
	ctx := context.Background()
	if code, err := api.ExecRun(ctx, "web", []string{"boxship", "healthcheck"}); err != nil || code != 0 {
		t.Fatalf("healthy: %d %v", code, err)
	}
	if code, err := api.ExecRun(ctx, "web", []string{"boxship", "healthcheck", "--connected"}); err != nil || code != 1 {
		t.Fatalf("unhealthy: %d %v", code, err)
	}
	if _, err := api.ExecRun(ctx, "web", nil); !errors.Is(err, docker.ErrInvalid) {
		t.Fatalf("empty argv: %v", err)
	}
}

func TestEnginePullByDigestAndTag(t *testing.T) {
	api, e := engineClient(t)
	ctx := context.Background()
	e.Lock()
	e.RegistryImages = map[string]enginetest.Image{digestA: {ID: digestB, Labels: map[string]string{"v": "2"}}}
	e.Unlock()
	rc, err := api.PullImage(ctx, "ghcr.io/o/a@"+digestA, docker.PullOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()
	if p := e.Pulls(); len(p) != 1 || p[0] != "ghcr.io/o/a@"+digestA {
		t.Fatalf("pulls %v", p)
	}
	m, err := api.ImageMeta(ctx, "ghcr.io/o/a@"+digestA)
	if err != nil || m.ID != digestB || len(m.RepoTags) != 0 {
		t.Fatalf("pulled image %+v %v", m, err)
	}
	if err := api.TagImage(ctx, digestB, "ghcr.io/o/a:1"); err != nil {
		t.Fatal(err)
	}
	if m, _ := api.ImageMeta(ctx, "ghcr.io/o/a:1"); m.ID != digestB {
		t.Fatalf("tag not moved: %+v", m)
	}
}

func TestFakePullByDigest(t *testing.T) {
	f := &dockertest.FakeAPI{}
	ctx := context.Background()
	old := f.AddImage(dockertest.Image{RepoTags: []string{"nginx:1"}, RepoDigests: []string{"nginx@" + digestA}})
	f.RegistryImages = map[string]dockertest.Image{digestB: {ID: "sha256:" + strings.Repeat("e", 64), Labels: map[string]string{"x": "y"}}}
	rc, err := f.PullImage(ctx, "docker.io/library/nginx@"+digestB, docker.PullOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()
	m, err := f.ImageMeta(ctx, "nginx@"+digestB)
	if err != nil || m.ID != "sha256:"+strings.Repeat("e", 64) || m.Labels["x"] != "y" || len(m.RepoTags) != 0 {
		t.Fatalf("pulled %+v %v", m, err)
	}
	// The tag did not move; TagImage moves it (normalized refs are stored familiar).
	if m, _ := f.ImageMeta(ctx, "nginx:1"); m.ID != old {
		t.Fatalf("tag moved by a digest pull: %+v", m)
	}
	if err := f.TagImage(ctx, m.ID, "docker.io/library/nginx:1"); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.ImageMeta(ctx, "nginx:1"); m.ID == old {
		t.Fatal("tag not moved")
	}
	if img, _ := f.ImageByRef(old); len(img.RepoTags) != 0 {
		t.Fatalf("old image keeps %v", img.RepoTags)
	}
}

func TestFakeDistributionInspect(t *testing.T) {
	f := &dockertest.FakeAPI{}
	f.Distribution = map[string]dockertest.DistributionResult{
		"nginx:1":     {Info: docker.DistributionInfo{Digest: digestA}},
		"ghcr.io/x:1": {Err: docker.NewError(docker.ErrNotFound, "manifest unknown")},
	}
	ctx := context.Background()
	if info, err := f.DistributionInspect(ctx, "docker.io/library/nginx:1", docker.PullOptions{RegistryAuth: "x"}); err != nil || info.Digest != digestA {
		t.Fatalf("%+v %v", info, err)
	}
	if _, err := f.DistributionInspect(ctx, "ghcr.io/x:1", docker.PullOptions{}); !errors.Is(err, docker.ErrNotFound) {
		t.Fatal(err)
	}
	calls := f.DistributionCalls()
	if len(calls) != 2 || !calls[0].Auth || calls[1].Auth {
		t.Fatalf("calls %+v", calls)
	}
}
