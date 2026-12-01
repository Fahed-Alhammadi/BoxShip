package docker_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/mount"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
)

func TestRegistryLoginClient(t *testing.T) {
	sock, e := enginetest.Start(t)
	api, err := docker.NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	status, err := api.RegistryLogin(ctx, docker.AuthConfig{Username: "bot", Password: "pw-1", ServerAddress: "ghcr.io"})
	if err != nil || status != "Login Succeeded" {
		t.Fatalf("login %q %v", status, err)
	}
	if got := e.Logins(); len(got) != 1 || got[0] != (enginetest.Auth{Username: "bot", Password: "pw-1", ServerAddress: "ghcr.io"}) {
		t.Fatalf("engine saw %+v", got)
	}
	e.Lock()
	e.RefuseLogins = true
	e.Unlock()
	_, err = api.RegistryLogin(ctx, docker.AuthConfig{Username: "bot", Password: "wrong", ServerAddress: "ghcr.io"})
	if err == nil || !strings.Contains(err.Error(), "incorrect username or password") || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("refused login: %v", err)
	}
	if _, err := docker.Unavailable(errors.New("down")).RegistryLogin(ctx, docker.AuthConfig{}); err == nil {
		t.Fatal("unavailable login succeeded")
	}
}

func TestBuildSendsAuthConfigs(t *testing.T) {
	sock, e := enginetest.Start(t)
	api, err := docker.NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	build := func(auths map[string]docker.AuthConfig) {
		t.Helper()
		rc, err := api.BuildImage(ctx, strings.NewReader("tar"), docker.BuildOptions{Tags: []string{"x:1"}, AuthConfigs: auths})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, rc)
		rc.Close()
	}
	build(map[string]docker.AuthConfig{
		"ghcr.io":                   {Username: "bot", Password: "pw-g", ServerAddress: "ghcr.io"},
		"registry.example.com:5000": {Username: "ci", Password: "pw-r"}, // address from the key
	})
	build(nil)
	got := e.BuildAuths()
	if len(got) != 2 {
		t.Fatalf("builds %d", len(got))
	}
	want := map[string]enginetest.Auth{
		"ghcr.io":                   {Username: "bot", Password: "pw-g", ServerAddress: "ghcr.io"},
		"registry.example.com:5000": {Username: "ci", Password: "pw-r", ServerAddress: "registry.example.com:5000"},
	}
	if len(got[0]) != 2 || got[0]["ghcr.io"] != want["ghcr.io"] || got[0]["registry.example.com:5000"] != want["registry.example.com:5000"] {
		t.Fatalf("first build auths %+v", got[0])
	}
	if len(got[1]) != 0 {
		t.Fatalf("a build without logins sent %+v", got[1])
	}

	// The fake keeps a copy of the logins for server tests.
	f := &dockertest.FakeAPI{}
	auths := map[string]docker.AuthConfig{"ghcr.io": {Username: "u", Password: "p"}}
	rc, err := f.BuildImage(ctx, nil, docker.BuildOptions{AuthConfigs: auths})
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()
	auths["ghcr.io"] = docker.AuthConfig{Username: "changed"}
	if o, _ := f.LastBuild(); o.AuthConfigs["ghcr.io"].Username != "u" {
		t.Fatalf("fake build auths %v", o.AuthConfigs)
	}
}

func TestAuthConfigNeverPrinted(t *testing.T) {
	a := docker.AuthConfig{Username: "bot-user", Password: "pw-secret", ServerAddress: "ghcr.io"}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "a", a, "m", map[string]docker.AuthConfig{"ghcr.io": a})
	outs := []string{buf.String()}
	if b, err := json.Marshal(a); err != nil {
		t.Fatal(err)
	} else {
		outs = append(outs, string(b))
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		outs = append(outs, fmt.Sprintf(verb, a), fmt.Sprintf(verb, docker.BuildOptions{AuthConfigs: map[string]docker.AuthConfig{"ghcr.io": a}}))
	}
	for _, o := range outs {
		if strings.Contains(o, "pw-secret") || strings.Contains(o, "bot-user") {
			t.Errorf("printed a login: %s", o)
		}
	}
}

func TestBindHelperRequestLockedDown(t *testing.T) {
	req := docker.BindHelperRequest(helperImage, "/srv/app", []string{"read", "compose.yaml", "524288"})
	vol := docker.HelperRequest(helperImage, "data", []string{"read", "compose.yaml", "524288"})
	cfg, hc := req.Config, req.Host
	if !strings.HasPrefix(req.Name, "boxship-helper-") || cfg.Image != helperImage || cfg.User != "0:0" || !cfg.NetworkDisabled ||
		!slices.Equal(cfg.Entrypoint, []string{docker.HelperBinary}) ||
		!slices.Equal(cfg.Cmd, []string{"volume-helper", "read", "compose.yaml", "524288"}) ||
		cfg.Labels[docker.HelperLabel] != docker.HelperLabelValue {
		t.Fatalf("config %+v", cfg)
	}
	// Same hardening as the volume helper; only the first mount differs.
	if hc.NetworkMode != vol.Host.NetworkMode || hc.ReadonlyRootfs != true || hc.Privileged ||
		!slices.Equal(hc.CapDrop, []string{"ALL"}) || !slices.Equal(hc.CapAdd, []string{"DAC_READ_SEARCH"}) ||
		!slices.Equal(hc.SecurityOpt, vol.Host.SecurityOpt) || hc.Memory != vol.Host.Memory || *hc.PidsLimit != *vol.Host.PidsLimit ||
		hc.LogConfig.Type != "none" || len(hc.Binds) != 0 {
		t.Fatalf("host config %+v", hc)
	}
	if tm := hc.Mounts[len(hc.Mounts)-1]; len(hc.Mounts) != 2 || tm.Type != mount.TypeTmpfs || tm.Target != "/data" || tm.TmpfsOptions == nil ||
		tm.TmpfsOptions.SizeBytes != vol.Host.Mounts[1].TmpfsOptions.SizeBytes || !tm.ReadOnly {
		t.Fatalf("mounts %+v", hc.Mounts)
	}
	m := hc.Mounts[0]
	if m.Type != mount.TypeBind || m.Source != "/srv/app" || m.Target != docker.HelperMountPoint || !m.ReadOnly ||
		m.BindOptions == nil || m.BindOptions.CreateMountpoint {
		t.Fatalf("bind mount %+v", m)
	}
}

func TestRunBindHelper(t *testing.T) {
	ctx := context.Background()
	f := helperFake()
	f.HelperOutput = map[string][]byte{
		"read /srv/app/compose.yaml": []byte("services: {app: {}}"),
		"read compose.yaml":          []byte("fallback"),
	}
	var out bytes.Buffer
	res, err := docker.RunBindHelper(ctx, f, helperImage, "/srv/app", []string{"read", "compose.yaml", "100"}, &out, 1<<10)
	if err != nil || res.Exit != 0 || out.String() != "services: {app: {}}" {
		t.Fatalf("%+v %v %q", res, err, out.String())
	}
	out.Reset()
	if _, err := docker.RunBindHelper(ctx, f, helperImage, "/other", []string{"read", "compose.yaml", "100"}, &out, 1<<10); err != nil || out.String() != "fallback" {
		t.Fatalf("plain key: %v %q", err, out.String())
	}
	if ids := helperIDs(f); len(ids) != 0 {
		t.Fatalf("helpers left: %v", ids)
	}
}

func TestRunBindHelperMissingSource(t *testing.T) {
	f := helperFake()
	f.MissingBindSources = []string{"/gone"}
	var out bytes.Buffer
	_, err := docker.RunBindHelper(context.Background(), f, helperImage, "/gone", []string{"read", "compose.yaml", "100"}, &out, 1<<10)
	if !errors.Is(err, docker.ErrNotFound) || !strings.Contains(err.Error(), "bind source path does not exist") {
		t.Fatalf("got %v", err)
	}
	if ids := helperIDs(f); len(ids) != 0 {
		t.Fatalf("helpers left: %v", ids)
	}
	// A volume helper is not affected by the bind list.
	if _, err := docker.RunVolumeHelper(context.Background(), f, helperImage, "data", []string{"list", "", "0"}, &out, 1<<10); err != nil {
		t.Fatal(err)
	}
}
