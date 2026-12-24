package updates

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

func TestB2UpdateContainerHappyPath(t *testing.T) {
	e := b2NewEnv(t)
	oldCID := e.nginx("running", nil)

	job, err := e.updateWeb(b2D2)
	if err != nil {
		t.Fatalf("update: %v\n%s", err, b2Steps(job))
	}
	if job.Status != JobDone || job.EndedAt == nil {
		t.Fatalf("job %+v", job)
	}
	// Call order: pin → pull by digest → tag → create → start → verify → remove old.
	calls := e.fake.Recorded()
	order := []string{
		"tag " + b2O + " boxship-rollback:c.web",
		"pull docker.io/library/nginx@" + b2D2 + " auth=true",
		"tag " + b2N + " " + b2Ref,
		"create web",
		"inspect ", // verify
		"remove " + oldCID + " force=true volumes=false",
	}
	at := 0
	for _, want := range order {
		i := b2Index(calls, at, want)
		if i < 0 {
			t.Fatalf("call %q missing after #%d in %v", want, at, calls)
		}
		at = i + 1
	}
	if i := b2Index(calls, 0, "pull docker.io/library/nginx:"); i >= 0 {
		t.Fatalf("pulled by tag: %s", calls[i])
	}
	web := e.mustContainer("web")
	if web.ID == oldCID || web.ImageID != b2N || web.State != "running" {
		t.Fatalf("web %+v", web)
	}
	if _, ok := web.Labels[composeImageLabelForTest]; ok {
		t.Fatal("compose label added to a container that had none")
	}
	if got := e.tagOf("nginx:1.27"); got != b2N {
		t.Fatalf("tag on %s", got)
	}
	if got := e.tagOf("boxship-rollback:c.web"); got != b2O {
		t.Fatalf("pin on %s", got)
	}
	rec, err := e.st.RollbackFor(e.ctx, hosts.LocalID, store.RollbackContainer, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.OldImageID != b2O || rec.NewImageID != b2N || rec.NewDigest != b2D2 || rec.ImageRef != b2Ref ||
		rec.RollbackTag != "boxship-rollback:c.web" || !rec.CreatedAt.Equal(e.clock()) {
		t.Fatalf("record %+v", rec)
	}
	if strings.Contains(b2Steps(job), b2Auth) {
		t.Fatal("registry auth in the job log")
	}
	e.noLeftovers()
}

const composeImageLabelForTest = "com.docker.compose.image"

// TestB2UpdateContainerComposeLabel: an external compose container keeps
// its compose labels and gets com.docker.compose.image = the new image ID.
func TestB2UpdateContainerComposeLabel(t *testing.T) {
	e := b2NewEnv(t)
	labels := map[string]string{stacks.LabelProject: "ext", stacks.LabelService: "web", composeImageLabelForTest: b2O, "keep": "me"}
	e.nginx("running", labels)
	if job, err := e.updateWeb(b2D2); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	web := e.mustContainer("web")
	if web.Labels[composeImageLabelForTest] != b2N || web.Labels[stacks.LabelProject] != "ext" || web.Labels["keep"] != "me" {
		t.Fatalf("labels %v", web.Labels)
	}
}

// b2Manifests models an image on an engine with the containerd image
// store: an amd64 manifest (available), an arm64 one (not pulled) and an
// attestation.
func b2Manifests(amd64, arm64, att string) []docker.ImageManifest {
	return []docker.ImageManifest{
		{Digest: arm64, Image: true, Platform: docker.Platform{OS: "linux", Arch: "arm64", Variant: "v8"}},
		{Digest: amd64, Image: true, Available: true, Platform: docker.Platform{OS: "linux", Arch: "amd64"}},
		{Digest: att, Available: true},
	}
}

// TestB2UpdateContainerComposeLabelManifest: docker compose v5 on the
// containerd image store records the platform manifest's digest, not the
// image ID; the update writes the new image's manifest digest for the
// same platform (and the rollback the old one's), so a later `docker
// compose up -d` leaves the container alone.
func TestB2UpdateContainerComposeLabelManifest(t *testing.T) {
	const (
		oldAmd = "sha256:a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
		oldArm = "sha256:a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2"
		newAmd = "sha256:b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1"
		newArm = "sha256:b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
		att    = "sha256:c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"
	)
	e := b2NewEnv(t)
	labels := map[string]string{stacks.LabelProject: "ext", stacks.LabelService: "web", composeImageLabelForTest: oldAmd}
	e.nginx("running", labels)
	e.fake.AddImage(dockertest.Image{ID: b2O, RepoTags: []string{"nginx:1.27"}, RepoDigests: []string{"nginx@" + b2D1},
		Manifests: b2Manifests(oldAmd, oldArm, att)})
	e.fake.RegistryImages[b2D2] = dockertest.Image{ID: b2N, Manifests: b2Manifests(newAmd, newArm, att)}
	if job, err := e.updateWeb(b2D2); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if got := e.mustContainer("web").Labels[composeImageLabelForTest]; got != newAmd {
		t.Fatalf("label after the update %s, want the new amd64 manifest %s", got, newAmd)
	}
	if job, err := e.rollbackWeb(); err != nil || job.Status != JobDone {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if got := e.mustContainer("web").Labels[composeImageLabelForTest]; got != oldAmd {
		t.Fatalf("label after the rollback %s, want the old amd64 manifest %s", got, oldAmd)
	}
}

// b2StripDigests hides repo digests (an engine whose pull did not record
// the digest).
type b2StripDigests struct{ docker.API }

func (s b2StripDigests) ImageMeta(ctx context.Context, ref string) (docker.ImageMeta, error) {
	m, err := s.API.ImageMeta(ctx, ref)
	m.RepoDigests = nil
	return m, err
}

// TestB2UpdateContainerFailures: every failure point leaves the old
// container (same ID) running, the tag on the old image and no pin.
func TestB2UpdateContainerFailures(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(e *b2Env)
		status JobStatus
		text   string
	}{
		{"pull", func(e *b2Env) { e.fake.Errs = map[string]error{"PullImage": errors.New("registry down")} }, JobFailed, "registry down"},
		{"digest missing", func(e *b2Env) { e.reg.apis[hosts.LocalID] = b2StripDigests{e.fake} }, JobFailed, "does not carry"},
		{"tag", func(e *b2Env) {
			e.fake.Errs = map[string]error{"TagImage": errors.New("tag refused")}
			e.fake.FailNth = map[string]int{"TagImage": 2}
		}, JobFailed, "tag refused"},
		{"create", func(e *b2Env) { e.fake.Errs = map[string]error{"CreateContainer": errors.New("no space")} }, JobRolledBack, "no space"},
		{"start", func(e *b2Env) {
			e.fake.Errs = map[string]error{"ContainerAction:start": errors.New("port in use")}
			e.fake.FailNth = map[string]int{"ContainerAction:start": 1}
		}, JobRolledBack, "port in use"},
		{"unhealthy", func(e *b2Env) {
			e.fake.Behaviors[b2N] = dockertest.Behavior{Health: []string{"starting", "unhealthy"}}
		}, JobRolledBack, "unhealthy"},
		{"exits", func(e *b2Env) { e.fake.Behaviors[b2N] = dockertest.Behavior{ExitAfter: 1, ExitCode: 3} }, JobRolledBack, "exit code 3"},
		{"restarts", func(e *b2Env) {
			e.fake.Behaviors[b2N] = dockertest.Behavior{Health: []string{"starting"}, RestartAfter: 2}
		}, JobRolledBack, "restarting"},
		{"timeout", func(e *b2Env) {
			e.fake.Behaviors[b2N] = dockertest.Behavior{Health: []string{"starting"}}
			e.settings(func(s *settingsServer) { s.UpdatesHealthSeconds = 1 })
		}, JobRolledBack, "not healthy within"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := b2NewEnv(t)
			oldCID := e.nginx("running", nil)
			tc.setup(e)
			job, err := e.updateWeb(b2D2)
			if err == nil || !strings.Contains(err.Error(), tc.text) {
				t.Fatalf("err %v, want %q\n%s", err, tc.text, b2Steps(job))
			}
			if job.Status != tc.status || job.Error == "" {
				t.Fatalf("status %s (%s), want %s", job.Status, job.Error, tc.status)
			}
			if tc.status == JobRolledBack && !strings.Contains(job.Error, "the old container was restored") {
				t.Fatalf("error %q", job.Error)
			}
			web := e.mustContainer("web")
			if web.ID != oldCID || web.State != "running" || web.ImageID != b2O {
				t.Fatalf("web %+v, want the old container %s running", web, oldCID)
			}
			if got := e.tagOf("nginx:1.27"); got != b2O {
				t.Fatalf("tag on %s, want the old image", got)
			}
			if got := e.tagOf("boxship-rollback:c.web"); got != "" {
				t.Fatalf("pin left on %s", got)
			}
			if _, err := e.st.RollbackFor(e.ctx, hosts.LocalID, store.RollbackContainer, "web", ""); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("rollback recorded: %v", err)
			}
			e.noLeftovers()
		})
	}
}

func TestB2UpdateContainerStates(t *testing.T) {
	for _, state := range []string{"exited", "paused"} {
		t.Run(state, func(t *testing.T) {
			e := b2NewEnv(t)
			// A failing health would roll a running container back: a
			// stopped one is not started, so nothing is waited for.
			e.fake.Behaviors[b2N] = dockertest.Behavior{ExitAfter: 1}
			oldCID := e.nginx(state, nil)
			if state == "paused" {
				e.fake.Behaviors = map[string]dockertest.Behavior{}
			}
			job, err := e.updateWeb(b2D2)
			if err != nil {
				t.Fatalf("%v\n%s", err, b2Steps(job))
			}
			web := e.mustContainer("web")
			if web.ID == oldCID || web.ImageID != b2N {
				t.Fatalf("web %+v", web)
			}
			want := map[string]string{"exited": "created", "paused": "paused"}[state]
			if web.State != want {
				t.Fatalf("state %s, want %s", web.State, want)
			}
		})
	}
}

// TestB2UpdateContainerSameImage: the index changed for another platform;
// the pulled image is the one running: nothing is recreated.
func TestB2UpdateContainerSameImage(t *testing.T) {
	e := b2NewEnv(t)
	oldCID := e.nginx("running", nil)
	e.fake.RegistryImages[b2D2] = dockertest.Image{ID: b2O}
	job, err := e.updateWeb(b2D2)
	if err != nil || job.Status != JobDone {
		t.Fatalf("%v %s\n%s", err, job.Status, b2Steps(job))
	}
	if !strings.Contains(b2Steps(job), "nothing to update") {
		t.Fatalf("steps %s", b2Steps(job))
	}
	if web := e.mustContainer("web"); web.ID != oldCID {
		t.Fatal("recreated")
	}
	if e.tagOf("boxship-rollback:c.web") != "" {
		t.Fatal("pin left")
	}
}

func TestB2UpdateContainerRefusals(t *testing.T) {
	t.Run("protected", func(t *testing.T) {
		e := b2NewEnv(t)
		id := e.nginx("running", nil)
		e.reg.hosts[0].ProtectedContainerIDs = []string{id}
		before := len(e.fake.Recorded())
		if _, err := e.updateWeb(b2D2); !errors.Is(err, ErrProtected) {
			t.Fatalf("err %v", err)
		}
		for _, c := range e.fake.Recorded()[before:] {
			if !strings.HasPrefix(c, "inspect ") {
				t.Fatalf("call %s on a protected container", c)
			}
		}
	})
	t.Run("self", func(t *testing.T) {
		e := b2NewEnv(t)
		id := e.nginx("running", nil)
		e.reg.hosts[0].SelfContainerID = id
		if _, err := e.updateWeb(b2D2); !errors.Is(err, ErrProtected) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("neighbour in own compose project is allowed", func(t *testing.T) {
		e := b2NewEnv(t)
		self := e.container("dp", "ghcr.io/o/dp:1", b2N3, "running", map[string]string{stacks.LabelProject: "dp"})
		e.reg.hosts[0].SelfContainerID = self
		e.nginx("running", map[string]string{stacks.LabelProject: "dp", stacks.LabelService: "web"})
		job, err := e.updateWeb(b2D2)
		if err != nil || job.Status != JobDone {
			t.Fatalf("update: %v\n%s", err, b2Steps(job))
		}
		if dp := e.mustContainer("dp"); dp.ID != self {
			t.Fatalf("BoxShip's own container was recreated: %s", dp.ID)
		}
	})
	t.Run("managed stack", func(t *testing.T) {
		e := b2NewEnv(t)
		e.stack(nil)
		e.nginx("running", map[string]string{stacks.LabelProject: "blog", stacks.LabelService: "web"})
		if _, err := e.updateWeb(b2D2); !errors.Is(err, ErrManagedStack) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("pinned by digest", func(t *testing.T) {
		e := b2NewEnv(t)
		e.image(b2O, "", "nginx@"+b2D1)
		e.container("web", "nginx@"+b2D1, b2O, "running", nil)
		if _, err := e.updateWeb(b2D2); !errors.Is(err, ErrNotCheckable) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("image id", func(t *testing.T) {
		e := b2NewEnv(t)
		e.image(b2O, "nginx:1.27", "nginx@"+b2D1)
		e.container("web", strings.TrimPrefix(b2O, "sha256:")[:12], b2O, "running", nil)
		if _, err := e.updateWeb(b2D2); !errors.Is(err, ErrNotCheckable) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("not checkable result", func(t *testing.T) {
		e := b2NewEnv(t)
		e.nginx("running", nil)
		e.result(b2Ref, b2O, StatusNotCheckable, "")
		if _, err := e.updateWeb(b2D2); !errors.Is(err, ErrNotCheckable) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("invalid digest", func(t *testing.T) {
		e := b2NewEnv(t)
		e.nginx("running", nil)
		if _, err := e.updateWeb("sha256:XYZ"); err == nil {
			t.Fatal("accepted")
		}
	})
}

// TestB2UpdateContainerDigestConfirmation: the digest must be the latest
// check's, or (registries other than Docker Hub) the registry's current
// one asked through the engine. Docker Hub is never asked through the
// engine unless the admin switched Hub checks there.
func TestB2UpdateContainerDigestConfirmation(t *testing.T) {
	t.Run("hub, latest check", func(t *testing.T) {
		e := b2NewEnv(t)
		e.nginx("running", nil)
		if job, err := e.updateWeb(b2D2); err != nil {
			t.Fatalf("%v\n%s", err, b2Steps(job))
		}
		if len(e.fake.DistributionCalls()) != 0 {
			t.Fatal("Docker Hub asked through the engine")
		}
	})
	t.Run("hub, stale click", func(t *testing.T) {
		e := b2NewEnv(t)
		e.nginx("running", nil)
		e.result(b2Ref, b2O, StatusAvailable, b2D3) // checked again since the page loaded
		job, err := e.updateWeb(b2D2)
		if !errors.Is(err, ErrDigestChanged) || !strings.Contains(err.Error(), "check again") {
			t.Fatalf("err %v\n%s", err, b2Steps(job))
		}
		if len(e.fake.DistributionCalls()) != 0 || e.fake.Calls("PullImage") != 0 {
			t.Fatal("registry asked or pulled")
		}
	})
	t.Run("hub, no check result", func(t *testing.T) {
		e := b2NewEnv(t)
		e.nginx("running", nil)
		e.results = map[string]Check{}
		if _, err := e.updateWeb(b2D2); !errors.Is(err, ErrDigestChanged) {
			t.Fatalf("err %v", err)
		}
		if len(e.fake.DistributionCalls()) != 0 {
			t.Fatal("Docker Hub asked through the engine")
		}
	})
	t.Run("hub through the engine when switched on", func(t *testing.T) {
		e := b2NewEnv(t)
		e.nginx("running", nil)
		e.result(b2Ref, b2O, StatusAvailable, b2D3)
		e.settings(func(s *settingsServer) { s.UpdatesHubThroughEngine = true })
		if job, err := e.updateWeb(b2D2); err != nil {
			t.Fatalf("%v\n%s", err, b2Steps(job))
		}
		if len(e.fake.DistributionCalls()) != 1 {
			t.Fatal("not confirmed through the engine")
		}
	})
	ghcr := func(t *testing.T) *b2Env {
		e := b2NewEnv(t)
		e.image(b2O, "ghcr.io/o/app:1", "ghcr.io/o/app@"+b2D1)
		e.fake.Distribution["ghcr.io/o/app:1"] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: b2D2}}
		e.fake.RegistryImages[b2D2] = dockertest.Image{ID: b2N}
		e.container("web", "ghcr.io/o/app:1", b2O, "running", nil)
		return e
	}
	t.Run("other registry, stale page, registry moved on", func(t *testing.T) {
		e := ghcr(t)
		e.result("ghcr.io/o/app:1", b2O, StatusAvailable, b2D3)
		if job, err := e.updateWeb(b2D1); !errors.Is(err, ErrDigestChanged) {
			t.Fatalf("err %v\n%s", err, b2Steps(job))
		}
		if e.fake.Calls("PullImage") != 0 {
			t.Fatal("pulled")
		}
	})
	t.Run("other registry, registry now", func(t *testing.T) {
		e := ghcr(t)
		e.result("ghcr.io/o/app:1", b2O, StatusAvailable, b2D3) // stale check
		if job, err := e.updateWeb(b2D2); err != nil {
			t.Fatalf("%v\n%s", err, b2Steps(job))
		}
		calls := e.fake.DistributionCalls()
		if len(calls) != 1 || !calls[0].Auth {
			t.Fatalf("distribution calls %+v", calls)
		}
	})
}

// TestB2UpdateContainerKeepsConfig: the new container is created from the
// tag, not from an image ID (Recreate keeps the rest; its own tests cover
// ports, networks, volumes and GPU requests).
func TestB2UpdateContainerKeepsConfig(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if _, err := e.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	web := e.mustContainer("web")
	if web.Req.Config == nil || web.Req.Config.Image != "nginx:1.27" {
		t.Fatalf("created from %+v, want the tag", web.Req.Config)
	}
}

// TestB2UpdateTwiceReplacesRollback: a second update replaces the record
// (its pin moves to the newer previous image); a failed third one puts the
// pin back on the second record's image.
func TestB2UpdateTwiceReplacesRollback(t *testing.T) {
	e := b2NewEnv(t)
	e.nginx("running", nil)
	if _, err := e.updateWeb(b2D2); err != nil {
		t.Fatal(err)
	}
	e.result(b2Ref, b2N, StatusAvailable, b2D3)
	e.fake.RegistryImages[b2D3] = dockertest.Image{ID: b2N3}
	e.advance(time.Hour)
	if job, err := e.updateWeb(b2D3); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	rec, err := e.st.RollbackFor(e.ctx, hosts.LocalID, store.RollbackContainer, "web", "")
	if err != nil || rec.OldImageID != b2N || rec.NewImageID != b2N3 {
		t.Fatalf("record %+v %v", rec, err)
	}
	if got := e.tagOf("boxship-rollback:c.web"); got != b2N {
		t.Fatalf("pin on %s", got)
	}
	// The image the first record kept goes with that record.
	if _, ok := e.fake.ImageByRef(b2O); ok {
		t.Fatal("the image from two updates ago is still there")
	}
	// A failing update keeps the record and its pin.
	d4 := "sha256:" + strings.Repeat("4", 64)
	n4 := "sha256:" + strings.Repeat("d", 64)
	e.fake.RegistryImages[d4] = dockertest.Image{ID: n4}
	e.result(b2Ref, b2N3, StatusAvailable, d4)
	e.fake.Behaviors[n4] = dockertest.Behavior{ExitAfter: 1}
	if job, err := e.updateWeb(d4); err == nil || job.Status != JobRolledBack {
		t.Fatalf("%v %s", err, job.Status)
	}
	if got := e.tagOf("boxship-rollback:c.web"); got != b2N {
		t.Fatalf("pin on %s after a failed update, want the record's image", got)
	}
	if rec2, _ := e.st.RollbackFor(e.ctx, hosts.LocalID, store.RollbackContainer, "web", ""); rec2.ID != rec.ID {
		t.Fatal("record replaced by a failed update")
	}
	if e.mustContainer("web").ImageID != b2N3 {
		t.Fatal("not the second update's image")
	}
}

func TestB2UpdateContainerKeepZero(t *testing.T) {
	e := b2NewEnv(t)
	e.settings(func(s *settingsServer) { s.UpdatesKeepRollbackDays = 0 })
	e.nginx("running", nil)
	if job, err := e.updateWeb(b2D2); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if e.tagOf("boxship-rollback:c.web") != "" {
		t.Fatal("pin kept")
	}
	if _, ok := e.fake.ImageByRef(b2O); ok {
		t.Fatal("the unused old image is still there (kept by its repo digest)")
	}
	if rs, _ := e.st.Rollbacks(e.ctx, hosts.LocalID); len(rs) != 0 {
		t.Fatalf("records %+v", rs)
	}
}

// TestB2UpdateContainerKeepZeroKeepsTaggedImage: with rollback images not
// kept, an old image that still carries a tag of the user's stays, and so
// does that tag (removing it by ID would drop every name of one repo).
func TestB2UpdateContainerKeepZeroKeepsTaggedImage(t *testing.T) {
	e := b2NewEnv(t)
	e.settings(func(s *settingsServer) { s.UpdatesKeepRollbackDays = 0 })
	e.nginx("running", nil)
	if err := e.fake.TagImage(e.ctx, b2O, "nginx:1.26"); err != nil {
		t.Fatal(err)
	}
	if job, err := e.updateWeb(b2D2); err != nil {
		t.Fatalf("%v\n%s", err, b2Steps(job))
	}
	if e.tagOf("boxship-rollback:c.web") != "" {
		t.Fatal("pin kept")
	}
	if e.tagOf("nginx:1.26") != b2O {
		t.Fatal("the user's own tag of the old image was removed")
	}
}

// TestB2UpdateContainerKeepZeroImageInUse: an old image another container
// still uses stays (no force), and the update is still done.
func TestB2UpdateContainerKeepZeroImageInUse(t *testing.T) {
	e := b2NewEnv(t)
	e.settings(func(s *settingsServer) { s.UpdatesKeepRollbackDays = 0 })
	e.nginx("running", nil)
	e.container("other", b2O, b2O, "exited", nil)
	job, err := e.updateWeb(b2D2)
	if err != nil || job.Status != JobDone {
		t.Fatalf("%v %s\n%s", err, job.Status, b2Steps(job))
	}
	if _, ok := e.fake.ImageByRef(b2O); !ok {
		t.Fatal("an image a container uses was removed")
	}
	if !strings.Contains(b2Steps(job), "a container still uses it") {
		t.Fatalf("no note on the kept image\n%s", b2Steps(job))
	}
}

func TestB2HasRepoDigest(t *testing.T) {
	repo, _ := reference.ParseNormalizedNamed("nginx")
	ghcr, _ := reference.ParseNormalizedNamed("ghcr.io/o/a")
	for _, tc := range []struct {
		digests []string
		repo    reference.Named
		want    bool
	}{
		{[]string{"nginx@" + b2D2}, repo, true},
		{[]string{"docker.io/library/nginx@" + b2D2}, repo, true},
		{[]string{"nginx@" + b2D1}, repo, false},
		{[]string{"other/nginx@" + b2D2}, repo, false},
		{[]string{"ghcr.io/o/a@" + b2D2}, ghcr, true},
		{[]string{"ghcr.io/o/a@" + b2D2}, repo, false},
		{[]string{"not a ref", ""}, repo, false},
	} {
		if got := hasRepoDigest(tc.digests, tc.repo, b2D2); got != tc.want {
			t.Errorf("%v %s: %t", tc.digests, tc.repo, got)
		}
	}
}

func TestB2UpdateRef(t *testing.T) {
	for ref, ok := range map[string]bool{
		"nginx":                  true,
		"nginx:1.27":             true,
		"ghcr.io/o/a:1":          true,
		"localhost:5000/a:1":     true,
		"localhost/a:1":          false,
		"nginx@" + b2D1:          false,
		b2O:                      false,
		"aaaaaaaaaaaa":           false, // a prefix of b2O
		"boxship-rollback:c.web": false,
		"":                       false,
		"bad ref":                false,
	} {
		_, err := updateRef(ref, b2O)
		if (err == nil) != ok {
			t.Errorf("%q: %v", ref, err)
		}
	}
}

// settingsServer shortens the settings type name in tests.
type settingsServer = settings.Server
