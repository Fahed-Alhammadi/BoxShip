package docker_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/mount"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

const helperImage = "sha256:1111111111111111111111111111111111111111111111111111111111111111"

func helperFake() *dockertest.FakeAPI {
	f := &dockertest.FakeAPI{}
	f.AddImage(dockertest.Image{ID: helperImage, RepoTags: []string{"boxship:dev"}})
	f.AddContainer(dockertest.Container{Name: "boxship", ImageID: helperImage, Image: "boxship:dev"})
	f.AddVolume(dockertest.Volume{Name: "data"})
	return f
}

// helperIDs returns the IDs of the helper containers that still exist.
func helperIDs(f *dockertest.FakeAPI) []string {
	var out []string
	for _, id := range f.ContainerIDs() {
		c, _ := f.Container(id)
		if c.Labels[docker.HelperLabel] == docker.HelperLabelValue {
			out = append(out, id)
		}
	}
	return out
}

func TestHelperContainerConfig(t *testing.T) {
	f := helperFake()
	var created dockertest.Container
	// Keep the container: fail the removal so it can be inspected.
	f.Errs = map[string]error{"RemoveContainer": errors.New("keep")}
	f.HelperOutput = map[string][]byte{"list a/b": []byte(`{}`)}
	var out bytes.Buffer
	if _, err := docker.RunVolumeHelper(context.Background(), f, helperImage, "data", []string{"list", "a/b", "0"}, &out, 1<<20); err != nil {
		t.Fatal(err)
	}
	ids := helperIDs(f)
	if len(ids) != 1 {
		t.Fatalf("helpers %v", ids)
	}
	created, _ = f.Container(ids[0])
	cfg, hc := created.Req.Config, created.Req.Host
	if !strings.HasPrefix(created.Name, "boxship-helper-") || len(created.Name) != len("boxship-helper-")+12 {
		t.Errorf("name %q", created.Name)
	}
	if cfg.Image != helperImage {
		t.Errorf("image %q", cfg.Image)
	}
	if !slices.Equal(cfg.Entrypoint, []string{"/usr/local/bin/boxship"}) {
		t.Errorf("entrypoint %v", cfg.Entrypoint)
	}
	if !slices.Equal(cfg.Cmd, []string{"volume-helper", "list", "a/b", "0"}) {
		t.Errorf("cmd %v", cfg.Cmd)
	}
	if cfg.User != "0:0" || !cfg.NetworkDisabled || cfg.Tty || cfg.OpenStdin {
		t.Errorf("config %+v", cfg)
	}
	if cfg.Labels[docker.HelperLabel] != docker.HelperLabelValue {
		t.Errorf("labels %v", cfg.Labels)
	}
	if hc.NetworkMode != "none" || !hc.ReadonlyRootfs || hc.Privileged {
		t.Errorf("host config network=%q rootfs=%t", hc.NetworkMode, hc.ReadonlyRootfs)
	}
	if !slices.Equal(hc.CapDrop, []string{"ALL"}) || !slices.Equal(hc.CapAdd, []string{"DAC_READ_SEARCH"}) {
		t.Errorf("caps drop=%v add=%v", hc.CapDrop, hc.CapAdd)
	}
	if !slices.Equal(hc.SecurityOpt, []string{"no-new-privileges:true"}) {
		t.Errorf("security opt %v", hc.SecurityOpt)
	}
	if hc.Memory != 64<<20 || hc.PidsLimit == nil || *hc.PidsLimit != 16 {
		t.Errorf("limits memory=%d pids=%v", hc.Memory, hc.PidsLimit)
	}
	if hc.LogConfig.Type != "none" {
		t.Errorf("log driver %q", hc.LogConfig.Type)
	}
	if len(hc.Binds) != 0 || len(hc.Mounts) != 2 {
		t.Fatalf("mounts %v binds %v", hc.Mounts, hc.Binds)
	}
	m := hc.Mounts[0]
	if m.Type != mount.TypeVolume || m.Source != "data" || m.Target != "/v" || !m.ReadOnly {
		t.Errorf("mount %+v", m)
	}
	// The image's VOLUME /data is covered by a tiny tmpfs, so the engine
	// creates no anonymous volume per helper.
	tm := hc.Mounts[1]
	if tm.Type != mount.TypeTmpfs || tm.Target != "/data" || tm.Source != "" || tm.TmpfsOptions == nil || tm.TmpfsOptions.SizeBytes != 1<<20 {
		t.Errorf("tmpfs mount %+v", tm)
	}
	if out.String() != "{}" {
		t.Errorf("output %q", out.String())
	}
	// Order: create, attach, start, wait, remove (force, never volumes).
	var seq []string
	for _, c := range f.Recorded() {
		for _, p := range []string{"create ", "attach ", "action ", "wait ", "remove "} {
			if strings.HasPrefix(c, p) {
				seq = append(seq, c)
			}
		}
	}
	id := ids[0]
	want := []string{"create " + created.Name, "attach " + id, "action " + id + " start", "wait " + id, "remove " + id + " force=true volumes=false"}
	if !slices.Equal(seq, want) {
		t.Errorf("calls\n got %v\nwant %v", seq, want)
	}
}

func TestHelperResultExitAndStderr(t *testing.T) {
	f := helperFake()
	f.HelperExit = 4
	f.HelperStderr = "no such file\n"
	res, err := docker.RunVolumeHelper(context.Background(), f, helperImage, "data", []string{"read", "x", "10"}, &bytes.Buffer{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if res.Exit != 4 || res.Stderr != "no such file" {
		t.Fatalf("result %+v", res)
	}
	if ids := helperIDs(f); len(ids) != 0 {
		t.Fatalf("helper left behind: %v", ids)
	}
}

func TestHelperRemovedOnTimeoutAndError(t *testing.T) {
	cases := map[string]func(f *dockertest.FakeAPI){
		"timeout":      func(f *dockertest.FakeAPI) { f.HelperHang = true },
		"attach error": func(f *dockertest.FakeAPI) { f.Errs = map[string]error{"AttachContainer": errors.New("boom")} },
		"start error":  func(f *dockertest.FakeAPI) { f.Errs = map[string]error{"ContainerAction:start": errors.New("boom")} },
		"wait error":   func(f *dockertest.FakeAPI) { f.Errs = map[string]error{"WaitContainer": errors.New("boom")} },
		"output too large": func(f *dockertest.FakeAPI) {
			f.HelperOutput = map[string][]byte{"list ": bytes.Repeat([]byte("x"), 100)}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := helperFake()
			setup(f)
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			_, err := docker.RunVolumeHelper(ctx, f, helperImage, "data", []string{"list", "", "0"}, &bytes.Buffer{}, 10)
			if err == nil {
				t.Fatal("no error")
			}
			if name == "output too large" && !errors.Is(err, docker.ErrHelperOutputTooLarge) {
				t.Fatalf("err %v", err)
			}
			if ids := helperIDs(f); len(ids) != 0 {
				t.Fatalf("helper left behind: %v", ids)
			}
			if !f.HasVolume("data") {
				t.Fatal("volume removed")
			}
		})
	}
}

func TestRemoveLeftoverHelpers(t *testing.T) {
	f := helperFake()
	keep := []string{
		f.AddContainer(dockertest.Container{Name: "web"}),
		f.AddContainer(dockertest.Container{Name: "other", Labels: map[string]string{docker.HelperLabel: "something-else"}}),
		f.AddContainer(dockertest.Container{Name: "near", Labels: map[string]string{"boxship.helper-x": docker.HelperLabelValue}}),
	}
	started := time.Date(2026, 3, 1, 10, 0, 0, 500_000_000, time.UTC)
	helper := map[string]string{docker.HelperLabel: docker.HelperLabelValue}
	f.AddContainer(dockertest.Container{Name: "boxship-helper-a", Labels: helper, Created: started.Add(-time.Hour)})
	f.AddContainer(dockertest.Container{Name: "boxship-helper-b", State: "exited", Labels: helper, Created: started.Add(-2 * time.Second)})
	// Created since the process started (same second, engine time is in
	// whole seconds, or later): in use, kept.
	fresh := []string{
		f.AddContainer(dockertest.Container{Name: "boxship-helper-c", Labels: helper, Created: started.Truncate(time.Second)}),
		f.AddContainer(dockertest.Container{Name: "boxship-helper-d", Labels: helper, Created: started.Add(time.Minute)}),
	}
	n, err := docker.RemoveLeftoverHelpers(context.Background(), f, started)
	if err != nil || n != 2 {
		t.Fatalf("removed %d, err %v", n, err)
	}
	for _, id := range append(keep, fresh...) {
		if _, ok := f.Container(id); !ok {
			t.Errorf("container %s removed", id)
		}
	}
	if ids := helperIDs(f); len(ids) != 2 {
		t.Fatalf("helpers left: %v", ids)
	}
	for _, c := range f.Recorded() {
		if strings.HasPrefix(c, "remove ") && !strings.HasSuffix(c, "force=true volumes=false") {
			t.Errorf("remove call %q", c)
		}
	}
}
