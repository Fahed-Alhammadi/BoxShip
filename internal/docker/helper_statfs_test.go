package docker_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/mount"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

func TestStatfsHelperRequestLockedDown(t *testing.T) {
	req := docker.StatfsHelperRequest(helperImage, []string{"/var/lib/docker", "/"})
	cfg, hc := req.Config, req.Host
	if cfg.User != "65534:65534" || !cfg.NetworkDisabled || cfg.Image != helperImage {
		t.Fatalf("config %+v", cfg)
	}
	if !slices.Equal(cfg.Entrypoint, []string{docker.HelperBinary}) ||
		!slices.Equal(cfg.Cmd, []string{"volume-helper", "statfs", "/v/0", "/v/1"}) {
		t.Fatalf("command %v %v", cfg.Entrypoint, cfg.Cmd)
	}
	if cfg.Labels[docker.HelperLabel] != docker.HelperLabelValue {
		t.Fatalf("label %v", cfg.Labels)
	}
	if hc.NetworkMode != "none" || !hc.ReadonlyRootfs || hc.Privileged || len(hc.CapAdd) != 0 ||
		!slices.Equal(hc.CapDrop, []string{"ALL"}) || !slices.Equal(hc.SecurityOpt, []string{"no-new-privileges:true"}) {
		t.Fatalf("host config %+v", hc)
	}
	if len(hc.Binds) != 0 || len(hc.Mounts) != 3 {
		t.Fatalf("mounts %+v binds %v", hc.Mounts, hc.Binds)
	}
	for i, src := range []string{"/var/lib/docker", "/"} {
		m := hc.Mounts[i]
		want := mount.Mount{Type: mount.TypeBind, Source: src, Target: "/v/" + string(rune('0'+i)), ReadOnly: true,
			BindOptions: &mount.BindOptions{NonRecursive: true}}
		if !reflect.DeepEqual(m, want) {
			t.Fatalf("mount %d %+v", i, m)
		}
	}
	if m := hc.Mounts[2]; m.Type != mount.TypeTmpfs || m.Target != docker.HelperDataDir {
		t.Fatalf("data tmpfs %+v", m)
	}
	if hc.Resources.Memory == 0 || hc.Resources.PidsLimit == nil {
		t.Fatalf("limits %+v", hc.Resources)
	}
}

func TestRunStatfsHelper(t *testing.T) {
	ctx := context.Background()
	paths := []string{"/var/lib/docker", "/"}
	f := helperFake()
	f.HelperOutput = map[string][]byte{"statfs /v/0": []byte(`[{"total":1000,"free":400,"avail":300},{"total":50,"free":50,"avail":0}]` + "\n")}
	got, err := docker.RunStatfsHelper(ctx, f, helperImage, paths)
	if err != nil {
		t.Fatal(err)
	}
	want := []docker.Statfs{{Path: "/var/lib/docker", Used: 600, Total: 1000}, {Path: "/", Used: 0, Total: 50}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if ids := helperIDs(f); len(ids) != 0 {
		t.Fatalf("helper left behind: %v", ids)
	}

	bad := map[string]string{
		"junk":          `not json`,
		"missing path":  `[{"total":1,"free":1,"avail":1}]`,
		"extra entry":   `[{"total":1,"free":1,"avail":1},{"total":1,"free":1,"avail":1},{"total":1,"free":1,"avail":1}]`,
		"unknown field": `[{"total":1,"free":1,"avail":1,"x":1},{"total":1,"free":1,"avail":1}]`,
		"free > total":  `[{"total":1,"free":2,"avail":1},{"total":1,"free":1,"avail":1}]`,
		"negative":      `[{"total":-1,"free":0,"avail":0},{"total":1,"free":1,"avail":1}]`,
		"huge":          `[{"total":18446744073709551615,"free":0,"avail":0},{"total":1,"free":1,"avail":1}]`,
		"oversize":      `[` + strings.Repeat(" ", 5<<10) + `]`,
		"trailing":      `[{"total":1,"free":1,"avail":1},{"total":1,"free":1,"avail":1}] []`,
	}
	for name, out := range bad {
		f := helperFake()
		f.HelperOutput = map[string][]byte{"statfs /v/0": []byte(out)}
		if _, err := docker.RunStatfsHelper(ctx, f, helperImage, paths); err == nil {
			t.Errorf("%s accepted", name)
		}
		if ids := helperIDs(f); len(ids) != 0 {
			t.Errorf("%s: helper left behind", name)
		}
	}

	// A failing helper (an old image without "statfs") reports its stderr.
	f = helperFake()
	f.HelperExit, f.HelperStderr = 2, "usage: volume-helper list|read <path> <maxBytes>\x1b[0m"
	if _, err := docker.RunStatfsHelper(ctx, f, helperImage, paths); err == nil || !strings.Contains(err.Error(), "usage: volume-helper") || strings.ContainsRune(err.Error(), 0x1b) {
		t.Fatalf("exit 2: %v", err)
	}

	// Paths are checked before anything is created.
	for _, p := range [][]string{nil, {"relative"}, {"/proc"}, {"/sys/fs"}, {"/a/../b"}, {"/", "/", "/", "/", "/"}} {
		f := helperFake()
		if _, err := docker.RunStatfsHelper(ctx, f, helperImage, p); !errors.Is(err, docker.ErrBadStatfsPath) {
			t.Errorf("%v: %v", p, err)
		}
		if f.Calls("CreateContainer") != 0 {
			t.Errorf("%v: container created", p)
		}
	}
	if _, err := docker.RunStatfsHelper(ctx, helperFake(), "", paths); err == nil {
		t.Error("empty image accepted")
	}
}

func TestRunStatfsHelperRemovedOnCreateOrStartFailure(t *testing.T) {
	f := helperFake()
	f.Errs = map[string]error{"ContainerAction:start": errors.New("boom")}
	if _, err := docker.RunStatfsHelper(context.Background(), f, helperImage, []string{"/"}); err == nil {
		t.Fatal("no error")
	}
	if ids := helperIDs(f); len(ids) != 0 {
		t.Fatalf("helper left behind: %v", ids)
	}
}
