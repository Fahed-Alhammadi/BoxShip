package stackstest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

func b2cContainer(f *dockertest.FakeAPI, name, svc, ref, imageID string) string {
	labels := map[string]string{stacks.LabelProject: "blog", stacks.LabelService: svc, ComposeImageLabel: imageID}
	return f.AddContainer(dockertest.Container{
		Name: name, Image: ref, ImageID: imageID, Labels: labels,
		Req: docker.CreateRequest{Config: &container.Config{Image: ref, Labels: labels}, Host: &container.HostConfig{}},
	})
}

// TestComposeRecreatesChangedServices: only the service whose tag moved is
// recreated, with the new image and label; the other keeps its ID.
func TestComposeRecreatesChangedServices(t *testing.T) {
	ctx := context.Background()
	f := &dockertest.FakeAPI{}
	oldApp := f.AddImage(dockertest.Image{RepoTags: []string{"app:1"}})
	db := f.AddImage(dockertest.Image{RepoTags: []string{"db:1"}})
	appID := b2cContainer(f, "blog-app-1", "app", "app:1", oldApp)
	dbID := b2cContainer(f, "blog-db-1", "db", "db:1", db)
	f.AddContainer(dockertest.Container{Name: "other", Image: "app:1", ImageID: oldApp})

	newApp := f.AddImage(dockertest.Image{})
	if err := f.TagImage(ctx, newApp, "app:1"); err != nil {
		t.Fatal(err)
	}
	c := &Compose{API: f}
	r := &FakeRunner{OnDeploy: c.Deploy}
	if err := r.Deploy(ctx, "blog", stacks.DeployRequest{}, stacks.Discard); err != nil {
		t.Fatal(err)
	}
	if got := c.Recreated(); !slices.Equal(got, []string{"blog-app-1"}) {
		t.Fatalf("recreated %v", got)
	}
	app, ok := f.Container("blog-app-1")
	if !ok || app.ID == appID || app.ImageID != newApp || app.Labels[ComposeImageLabel] != newApp || app.State != "running" {
		t.Fatalf("app %+v", app)
	}
	if d, _ := f.Container("blog-db-1"); d.ID != dbID {
		t.Fatal("db recreated")
	}
	if o, _ := f.Container("other"); o.ImageID != oldApp {
		t.Fatal("a container of another project changed")
	}

	// Nothing changed: a second deploy recreates nothing.
	if err := r.Deploy(ctx, "blog", stacks.DeployRequest{}, stacks.Discard); err != nil {
		t.Fatal(err)
	}
	if got := c.Recreated(); len(got) != 1 {
		t.Fatalf("recreated again %v", got)
	}

	// Its error is the deploy's error; Errs["deploy"] still applies after it.
	r.OnDeploy = func(context.Context, string, stacks.DeployRequest) error { return errors.New("boom") }
	if err := r.Deploy(ctx, "blog", stacks.DeployRequest{}, stacks.Discard); err == nil || err.Error() != "boom" {
		t.Fatalf("deploy: %v", err)
	}
	r.OnDeploy = c.Deploy
	r.Errs = map[string]error{"deploy": errors.New("exit 1")}
	if err := r.Deploy(ctx, "blog", stacks.DeployRequest{}, stacks.Discard); err == nil || err.Error() != "exit 1" {
		t.Fatalf("deploy: %v", err)
	}
}
