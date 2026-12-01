package stackstest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

// ComposeImageLabel is the label compose keeps the image ID of a service
// container in.
const ComposeImageLabel = "com.docker.compose.image"

// Compose is what `docker compose up -d` (without pull) does to a
// project's existing containers, on a docker.API (normally a
// dockertest.FakeAPI): a service container whose image reference now
// points to a different image ID than the one it runs (or than its
// com.docker.compose.image label) is recreated from that reference with
// the label set to the new image ID; other containers are left alone.
// Like `up -d` it then starts every service container that does not run.
// Use Compose.Deploy as FakeRunner.OnDeploy.
type Compose struct {
	API docker.API

	mu        sync.Mutex
	recreated []string
}

// Deploy recreates the changed service containers of project name.
func (c *Compose) Deploy(ctx context.Context, name string, _ stacks.DeployRequest) error {
	list, err := c.API.ListContainers(ctx, true)
	if err != nil {
		return err
	}
	for _, s := range list {
		if s.ComposeProject != name || s.Labels[stacks.LabelService] == "" {
			continue
		}
		d, err := c.API.InspectContainer(ctx, s.ID)
		if err != nil {
			return err
		}
		meta, err := c.API.ImageMeta(ctx, d.ImageRef)
		if err != nil {
			return fmt.Errorf("service %s: %w", s.Labels[stacks.LabelService], err)
		}
		label, hasLabel := s.Labels[ComposeImageLabel]
		if meta.ID == d.Summary.ImageID && (!hasLabel || label == meta.ID) {
			continue
		}
		base, _, err := docker.CurrentRequest(ctx, c.API, s.ID)
		if err != nil {
			return err
		}
		spec := docker.SpecOf(base)
		spec.Image = d.ImageRef
		spec.Labels = maps.Clone(spec.Labels)
		if spec.Labels == nil {
			spec.Labels = map[string]string{}
		}
		spec.Labels[ComposeImageLabel] = meta.ID
		if _, _, err := docker.Recreate(ctx, c.API, s.ID, spec, docker.RecreateOptions{Force: true}); err != nil {
			return fmt.Errorf("recreate %s: %w", s.Name, err)
		}
		c.mu.Lock()
		c.recreated = append(c.recreated, s.Name)
		c.mu.Unlock()
	}
	return c.startStopped(ctx, name)
}

// startStopped starts the project's service containers that do not run,
// like `docker compose up -d`.
func (c *Compose) startStopped(ctx context.Context, name string) error {
	list, err := c.API.ListContainers(ctx, true)
	if err != nil {
		return err
	}
	for _, s := range list {
		if s.ComposeProject != name || s.Labels[stacks.LabelService] == "" || s.State == "running" || s.State == "paused" {
			continue
		}
		if err := c.API.ContainerAction(ctx, s.ID, docker.Start); err != nil {
			return fmt.Errorf("start %s: %w", s.Name, err)
		}
	}
	return nil
}

// Recreated returns the names of the containers recreated so far, in
// order.
func (c *Compose) Recreated() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.recreated)
}
