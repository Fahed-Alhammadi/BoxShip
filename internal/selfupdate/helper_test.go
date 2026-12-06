package selfupdate

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// b3Tag returns the image ID tag points to, or "".
func b3Tag(f *dockertest.FakeAPI, tag string) string {
	img, ok := f.ImageByRef(tag)
	if !ok || !slices.Contains(img.RepoTags, tag) {
		return ""
	}
	return img.ID
}

func b3Running(t *testing.T, f *dockertest.FakeAPI, name string) dockertest.Container {
	t.Helper()
	c, ok := f.Container(name)
	if !ok {
		t.Fatalf("container %s is gone; containers %v", name, f.ContainerIDs())
	}
	if c.State != "running" {
		t.Fatalf("container %s is %s", name, c.State)
	}
	return c
}

func TestHelperUpdates(t *testing.T) {
	b3Fast(t)
	f := b3Engine(t, "1.1.0")
	var out bytes.Buffer
	res := RunHelper(context.Background(), f, b3Args(KindServer), b3OldID, &out)
	if res.Outcome != OutcomeUpdated || res.Error != "" || res.OldID != b3Target || res.Job != b3Job {
		t.Fatalf("result %+v", res)
	}
	parsed, err := ParseResult(out.Bytes())
	if err != nil || parsed != res {
		t.Fatalf("printed %q: %+v %v", out.String(), parsed, err)
	}
	if strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("one line expected: %q", out.String())
	}
	c := b3Running(t, f, "boxship")
	if c.ID != res.NewID || c.ID == b3Target || c.ImageID != b3NewID {
		t.Fatalf("new container %s on %s, result %s", c.ID, c.ImageID, res.NewID)
	}
	if _, ok := f.Container(b3Target); ok {
		t.Fatal("the old container was not removed")
	}
	if got := b3Tag(f, b3Ref); got != b3NewID {
		t.Fatalf("%s → %s", b3Ref, got)
	}
	if got := b3Tag(f, "boxship-rollback:server"); got != b3OldID {
		t.Fatalf("rollback tag → %s", got)
	}
	// Compose labels kept, the image label rewritten.
	l := c.Req.Config.Labels
	if l[ComposeImageLabel] != b3NewID || l["com.docker.compose.project"] != "dp" ||
		l["com.docker.compose.service"] != "boxship" || l["com.docker.compose.container-number"] != "1" ||
		l["com.docker.compose.config-hash"] != "abc123" {
		t.Fatalf("labels %v", l)
	}
	// Hardening, user, mounts, network and ports kept.
	h := c.Req.Host
	if !h.ReadonlyRootfs || !slices.Equal(h.CapDrop, []string{"ALL"}) || !slices.Equal(h.CapAdd, []string{"CHOWN", "SETUID", "SETGID"}) ||
		!slices.Contains(h.SecurityOpt, "no-new-privileges:true") || string(h.NetworkMode) != "dp_default" ||
		h.RestartPolicy.Name != "unless-stopped" || len(h.PortBindings) != 1 {
		t.Fatalf("host config %+v", h)
	}
	if !slices.Contains(c.Req.Config.Env, "PUID=1234") || !slices.Contains(c.Req.Config.Env, "PGID=1234") {
		t.Fatalf("env %v", c.Req.Config.Env)
	}
	if c.Req.Config.Image != b3Ref {
		t.Fatalf("image %s", c.Req.Config.Image)
	}
	var socket, data bool
	for _, m := range h.Mounts {
		socket = socket || (m.Source == b3HostSoc && m.Target == b3Socket)
		data = data || (m.Source == "dp_data" && m.Target == "/data")
	}
	if !socket || !data {
		t.Fatalf("mounts %+v", h.Mounts)
	}
	// Health: three successful execs of the health command in the new
	// container.
	runs := f.ExecRuns()
	if len(runs) != 3 {
		t.Fatalf("exec runs %+v", runs)
	}
	for _, r := range runs {
		if !slices.Equal(r.Cmd, []string{"boxship", "healthcheck"}) || r.Code != 0 {
			t.Fatalf("exec %+v", r)
		}
	}
}

func TestHelperAgentUsesConnected(t *testing.T) {
	b3Fast(t)
	f := b3Engine(t, "1.1.0")
	// A 0.x agent: the helper runs the new image.
	res := RunHelper(context.Background(), f, b3Args(KindAgent), b3NewID, &bytes.Buffer{})
	if res.Outcome != OutcomeUpdated {
		t.Fatalf("result %+v", res)
	}
	for _, r := range f.ExecRuns() {
		if !slices.Equal(r.Cmd, []string{"boxship", "healthcheck", "--connected"}) {
			t.Fatalf("exec %+v", r)
		}
	}
	if got := b3Tag(f, "boxship-rollback:agent"); got != b3OldID {
		t.Fatalf("rollback tag → %s", got)
	}
}

func TestHelperRollsBackUnhealthy(t *testing.T) {
	for name, setup := range map[string]func(f *dockertest.FakeAPI){
		"unhealthy": func(f *dockertest.FakeAPI) {
			f.Behaviors = map[string]dockertest.Behavior{b3NewID: {Health: []string{"starting", "unhealthy"}}}
		},
		"exits": func(f *dockertest.FakeAPI) {
			f.Behaviors = map[string]dockertest.Behavior{b3NewID: {ExitAfter: 1, ExitCode: 1}}
		},
		"crash loop":  func(f *dockertest.FakeAPI) { f.Behaviors = map[string]dockertest.Behavior{b3NewID: {RestartAfter: 2}} },
		"health exec": nil, // the health command fails until the deadline
	} {
		t.Run(name, func(t *testing.T) {
			b3Fast(t)
			f := b3Engine(t, "1.1.0")
			ctx := context.Background()
			if setup != nil {
				setup(f)
			} else {
				f.ExecResults = map[string][]int{b3NewID + " boxship healthcheck": {0, 0, 1}}
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 300*time.Millisecond)
				defer cancel()
			}
			var out bytes.Buffer
			res := RunHelper(ctx, f, b3Args(KindServer), b3OldID, &out)
			if res.Outcome != OutcomeRolledBack || res.Error == "" || res.NewID != "" {
				t.Fatalf("result %+v", res)
			}
			if _, err := ParseResult(out.Bytes()); err != nil {
				t.Fatal(err)
			}
			c := b3Running(t, f, "boxship")
			if c.ID != b3Target || c.ImageID != b3OldID {
				t.Fatalf("restored container %s on %s", c.ID, c.ImageID)
			}
			if got := b3Tag(f, b3Ref); got != b3OldID {
				t.Fatalf("%s → %s after rollback", b3Ref, got)
			}
			if len(f.ContainerIDs()) != 1 {
				t.Fatalf("containers left: %v", f.ContainerIDs())
			}
		})
	}
}

func TestHelperRefuses(t *testing.T) {
	cases := map[string]struct {
		setup     func(f *dockertest.FakeAPI, a *Args) string // returns the helper's own image
		wantInErr string
	}{
		"target not on the old image": {func(f *dockertest.FakeAPI, a *Args) string {
			a.OldImage = f.AddImage(dockertest.Image{Labels: b3Labels("0.9.0")})
			return a.OldImage
		}, "expected image"},
		"image without the title": {func(f *dockertest.FakeAPI, a *Args) string {
			f.RemoveContainer(context.Background(), b3Target, true, false)
			other := f.AddImage(dockertest.Image{Labels: map[string]string{LabelImageSource: b3Source}})
			f.AddContainer(b3Container(b3Target, "boxship", other))
			a.OldImage = other
			return other
		}, "not run a BoxShip image"},
		"server helper on another image": {func(f *dockertest.FakeAPI, a *Args) string {
			return b3NewID
		}, "image the server runs"},
		"agent helper on a third image": {func(f *dockertest.FakeAPI, a *Args) string {
			a.Kind, a.RollbackTag = KindAgent, "boxship-rollback:agent"
			return "sha256:" + strings.Repeat("9", 64)
		}, "current or new image"},
		"second helper": {func(f *dockertest.FakeAPI, a *Args) string {
			f.AddImage(dockertest.Image{ID: "sha256:" + strings.Repeat("e", 64)})
			f.AddContainer(dockertest.Container{Name: "boxship-updater-other", State: "running", Labels: map[string]string{
				docker.HelperLabel: HelperLabelValue, LabelTarget: b3Target, LabelJob: "ffffffffffffffff"}})
			return b3OldID
		}, "another updater"},
		"new image from another source": {func(f *dockertest.FakeAPI, a *Args) string {
			a.NewImage = f.AddImage(dockertest.Image{Labels: map[string]string{
				LabelImageTitle: ImageTitle, LabelImageSource: "https://example.com/evil"}})
			return b3OldID
		}, "another source"},
		"new image not BoxShip": {func(f *dockertest.FakeAPI, a *Args) string {
			a.NewImage = f.AddImage(dockertest.Image{Labels: map[string]string{LabelImageSource: b3Source}})
			return b3OldID
		}, "not a BoxShip image"},
		"new image missing": {func(f *dockertest.FakeAPI, a *Args) string {
			a.NewImage = "sha256:" + strings.Repeat("d", 64)
			return b3OldID
		}, "new image was not found"},
		"target stopped": {func(f *dockertest.FakeAPI, a *Args) string {
			_ = f.ContainerAction(context.Background(), b3Target, docker.Stop)
			return b3OldID
		}, "not running"},
		"target missing": {func(f *dockertest.FakeAPI, a *Args) string {
			a.Target = strings.Repeat("d", 64)
			return b3OldID
		}, "not found"},
		"invalid args": {func(f *dockertest.FakeAPI, a *Args) string {
			a.Ref = "ghcr.io/x/y:1;rm -rf /"
			return b3OldID
		}, "ref"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b3Fast(t)
			f := b3Engine(t, "1.1.0")
			a := b3Args(KindServer)
			self := c.setup(f, &a)
			before := len(f.Recorded())
			res := RunHelper(context.Background(), f, a, self, &bytes.Buffer{})
			if res.Outcome != OutcomeRefused || !strings.Contains(res.Error, c.wantInErr) {
				t.Fatalf("result %+v, want refused with %q", res, c.wantInErr)
			}
			for _, call := range f.Recorded()[before:] {
				for _, verb := range []string{"tag ", "create ", "rename ", "remove ", "action "} {
					if strings.HasPrefix(call, verb) {
						t.Fatalf("refused helper changed something: %s", call)
					}
				}
			}
			if got := b3Tag(f, b3Ref); got != b3OldID {
				t.Fatalf("%s → %s", b3Ref, got)
			}
		})
	}
}

// A failure to move the tag leaves the container alone and the tag where
// it was.
func TestHelperTagFailureRestoresTag(t *testing.T) {
	b3Fast(t)
	f := b3Engine(t, "1.1.0")
	f.FailNth = map[string]int{"TagImage": 2}
	res := RunHelper(context.Background(), f, b3Args(KindServer), b3OldID, &bytes.Buffer{})
	if res.Outcome != OutcomeRefused {
		t.Fatalf("result %+v", res)
	}
	if c := b3Running(t, f, "boxship"); c.ID != b3Target {
		t.Fatal("container changed")
	}
	if got := b3Tag(f, b3Ref); got != b3OldID {
		t.Fatalf("%s → %s", b3Ref, got)
	}
}

// Restoring fails too: the result says where the old container is.
func TestHelperRestoreFails(t *testing.T) {
	b3Fast(t)
	f := b3Engine(t, "1.1.0")
	f.Behaviors = map[string]dockertest.Behavior{b3NewID: {ExitAfter: 1, ExitCode: 3}}
	// The second rename (back to the old name) fails.
	f.FailNth = map[string]int{"RenameContainer": 2}
	res := RunHelper(context.Background(), f, b3Args(KindServer), b3OldID, &bytes.Buffer{})
	if res.Outcome != OutcomeFailed || res.KeptAs == "" || !strings.HasPrefix(res.KeptAs, "boxship-bs-old-") {
		t.Fatalf("result %+v", res)
	}
}

func TestHealthCmd(t *testing.T) {
	if got := HealthCmd(KindServer); !slices.Equal(got, []string{"boxship", "healthcheck"}) {
		t.Fatal(got)
	}
	if got := HealthCmd(KindAgent); !slices.Equal(got, []string{"boxship", "healthcheck", "--connected"}) {
		t.Fatal(got)
	}
	if !IsBoxShipImage(map[string]string{LabelImageTitle: "boxship"}) || IsBoxShipImage(nil) ||
		IsBoxShipImage(map[string]string{LabelImageTitle: "nginx"}) {
		t.Fatal("titles")
	}
}

// TestHelperComposeLabelManifest: docker compose v5 on the containerd
// image store records the platform manifest's digest; the helper writes
// the new image's manifest digest for the same platform.
func TestHelperComposeLabelManifest(t *testing.T) {
	b3Fast(t)
	oldAmd := "sha256:" + strings.Repeat("d", 64)
	newAmd := "sha256:" + strings.Repeat("e", 64)
	newArm := "sha256:" + strings.Repeat("f", 64)
	manifests := func(amd64, arm64 string) []docker.ImageManifest {
		return []docker.ImageManifest{
			{Digest: arm64, Image: true, Platform: docker.Platform{OS: "linux", Arch: "arm64"}},
			{Digest: amd64, Image: true, Available: true, Platform: docker.Platform{OS: "linux", Arch: "amd64"}},
		}
	}
	f := b3Engine(t, "1.1.0")
	old, _ := f.ImageByRef(b3OldID)
	old.Manifests = manifests(oldAmd, "sha256:"+strings.Repeat("9", 64))
	f.AddImage(old)
	img, _ := f.ImageByRef(b3NewID)
	img.Manifests = manifests(newAmd, newArm)
	f.AddImage(img)
	c, _ := f.Container("boxship")
	c.Labels[ComposeImageLabel] = oldAmd // shared with the stored request's labels
	res := RunHelper(context.Background(), f, b3Args(KindServer), b3OldID, &bytes.Buffer{})
	if res.Outcome != OutcomeUpdated {
		t.Fatalf("result %+v", res)
	}
	if got := b3Running(t, f, "boxship").Req.Config.Labels[ComposeImageLabel]; got != newAmd {
		t.Fatalf("label %s, want the new amd64 manifest %s", got, newAmd)
	}
}
