package dockertest

import (
	"context"
	"slices"
	"strings"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// UpdatesState is the fake's state for image updates (Milestone 6). It is
// embedded in FakeAPI, so its exported fields are set as f.Field.
type UpdatesState struct {
	// Distribution scripts DistributionInspect by reference: the key is the
	// reference as passed, or its normalized ("docker.io/library/nginx:1")
	// or familiar ("nginx:1") form. An unscripted reference is a not-found
	// error ("manifest unknown"). Errs["DistributionInspect"] fails every call.
	Distribution map[string]DistributionResult
	// RegistryImages scripts what a pull by digest ("repo@sha256:…")
	// produces, by digest: that image (its ID and Labels) is added, or
	// found, and gets "repo@digest" in its RepoDigests. No tag moves, like
	// the engine. An unscripted digest produces a new image.
	RegistryImages map[string]Image
	// Behaviors script how a container behaves once started, by its image
	// ID, else by its name: health status sequence, exit, restarts.
	Behaviors map[string]Behavior
	// ExecResults scripts ExecRun's exit codes by "<image ID> <argv joined
	// by spaces>" or "<container name> <argv…>": each call takes the next
	// code, the last one repeats. Unscripted commands exit 0.
	// Errs["ExecRun"] fails every call.
	ExecResults map[string][]int

	distCalls []DistributionCall
	execRuns  []ExecRunCall
	execNext  map[string]int
}

// DistributionResult is one scripted DistributionInspect answer.
type DistributionResult struct {
	Info docker.DistributionInfo
	Err  error
}

// DistributionCall is one recorded DistributionInspect call.
type DistributionCall struct {
	Ref  string
	Auth bool // an X-Registry-Auth value was sent
}

// ExecRunCall is one recorded ExecRun call.
type ExecRunCall struct {
	Container string // the container's name at the time
	Cmd       []string
	Code      int
}

// Behavior scripts a started container. Each InspectContainer of the
// running container is one step.
type Behavior struct {
	// Health is the health status reported by successive inspects ("starting",
	// "healthy", "unhealthy"); the last one repeats. nil: no health check.
	Health []string
	// ExitAfter makes the container exit with ExitCode at that inspect
	// (1 = the first inspect after start already sees it exited); 0 = never.
	ExitAfter int
	ExitCode  int
	// RestartAfter makes RestartCount grow by one at that inspect and every
	// later one (a crash loop); 0 = never.
	RestartAfter int
}

// DistributionCalls returns every DistributionInspect call, in order.
func (f *FakeAPI) DistributionCalls() []DistributionCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.distCalls)
}

// ExecRuns returns every ExecRun call, in order.
func (f *FakeAPI) ExecRuns() []ExecRunCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.execRuns)
}

// familiar returns the engine's familiar form of a reference ("nginx:1"
// for "docker.io/library/nginx:1"), or ref unchanged when it does not
// parse.
func familiar(ref string) string {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return ref
	}
	return reference.FamiliarString(named)
}

// DistributionInspect implements docker.API.
func (f *FakeAPI) DistributionInspect(_ context.Context, ref string, o docker.PullOptions) (docker.DistributionInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("distribution %s auth=%t", ref, o.RegistryAuth != "")
	f.distCalls = append(f.distCalls, DistributionCall{Ref: ref, Auth: o.RegistryAuth != ""})
	if err := f.fail("DistributionInspect"); err != nil {
		return docker.DistributionInfo{}, err
	}
	keys := []string{ref, familiar(ref)}
	if named, err := reference.ParseNormalizedNamed(ref); err == nil {
		keys = append(keys, named.String())
	}
	for _, k := range keys {
		if r, ok := f.Distribution[k]; ok {
			if r.Err != nil {
				return docker.DistributionInfo{}, r.Err
			}
			info := r.Info
			info.Platforms = slices.Clone(info.Platforms)
			return info, nil
		}
	}
	return docker.DistributionInfo{}, docker.NewError(docker.ErrNotFound,
		"Error response from daemon: manifest unknown: "+ref)
}

// ImageMeta implements docker.API.
func (f *FakeAPI) ImageMeta(_ context.Context, ref string) (docker.ImageMeta, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("image-meta %s", ref)
	if err := f.fail("ImageMeta"); err != nil {
		return docker.ImageMeta{}, err
	}
	img := f.findImage(ref)
	if img == nil {
		return docker.ImageMeta{}, noSuchImage(ref)
	}
	labels := map[string]string{}
	for k, v := range img.Labels {
		labels[k] = v
	}
	return docker.ImageMeta{
		ID: img.ID, RepoTags: slices.Clone(img.RepoTags), RepoDigests: slices.Clone(img.RepoDigests),
		Labels: labels, OS: "linux", Arch: "amd64",
	}, nil
}

// ImageManifests implements docker.API: the image's Manifests.
func (f *FakeAPI) ImageManifests(_ context.Context, ref string) ([]docker.ImageManifest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("image-manifests %s", ref)
	if err := f.fail("ImageManifests"); err != nil {
		return nil, err
	}
	img := f.findImage(ref)
	if img == nil {
		return nil, noSuchImage(ref)
	}
	return slices.Clone(img.Manifests), nil
}

// ExecRun implements docker.API: the container must be running.
func (f *FakeAPI) ExecRun(_ context.Context, id string, cmd []string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("exec-run %s cmd=%s", id, strings.Join(cmd, ","))
	if err := f.fail("ExecRun"); err != nil {
		return 0, err
	}
	c := f.lookup(id)
	if c == nil {
		return 0, noSuchContainer(id)
	}
	if c.State != "running" {
		return 0, docker.NewError(docker.ErrConflict, "container "+c.ID+" is not running")
	}
	argv := strings.Join(cmd, " ")
	code := 0
	for _, key := range []string{c.ImageID + " " + argv, c.Name + " " + argv} {
		codes, ok := f.ExecResults[key]
		if !ok || len(codes) == 0 {
			continue
		}
		if f.execNext == nil {
			f.execNext = map[string]int{}
		}
		n := f.execNext[key]
		f.execNext[key] = n + 1
		code = codes[min(n, len(codes)-1)]
		break
	}
	f.execRuns = append(f.execRuns, ExecRunCall{Container: c.Name, Cmd: slices.Clone(cmd), Code: code})
	return code, nil
}

// startBehavior arms the scripted behaviour of a container that was just
// started. Caller holds f.mu.
func (f *FakeAPI) startBehavior(c *Container) {
	c.steps = 0
	c.behavior = nil
	if b, ok := f.Behaviors[c.ImageID]; ok {
		c.behavior = &b
	} else if b, ok := f.Behaviors[c.Name]; ok {
		c.behavior = &b
	}
	if c.behavior != nil && len(c.behavior.Health) > 0 {
		c.Health = c.behavior.Health[0]
	}
}

// stepBehavior advances a running container's scripted behaviour by one
// inspect. Caller holds f.mu.
func (f *FakeAPI) stepBehavior(c *Container) {
	b := c.behavior
	if b == nil || c.State != "running" {
		return
	}
	c.steps++
	if len(b.Health) > 0 {
		c.Health = b.Health[min(c.steps-1, len(b.Health)-1)]
	}
	if b.RestartAfter > 0 && c.steps >= b.RestartAfter {
		c.RestartCount++
	}
	if b.ExitAfter > 0 && c.steps >= b.ExitAfter {
		c.State = "exited"
		c.ExitCode = b.ExitCode
	}
}

// pullByDigest handles PullImage of "repo@sha256:…". Caller holds f.mu.
func (f *FakeAPI) pullByDigest(ref string) {
	ref = familiar(ref)
	_, digest, _ := strings.Cut(ref, "@")
	for _, id := range f.imageOrder {
		if slices.Contains(f.images[id].RepoDigests, ref) {
			return
		}
	}
	var img *Image
	if want, ok := f.RegistryImages[digest]; ok {
		if existing, ok := f.images[want.ID]; ok && want.ID != "" {
			img = existing
		} else {
			cp := want
			cp.RepoTags = nil
			cp.RepoDigests = slices.Clone(want.RepoDigests)
			img = &cp
			f.addImage(img)
		}
	} else {
		img = &Image{}
		f.addImage(img)
	}
	img.RepoDigests = append(img.RepoDigests, ref)
}
