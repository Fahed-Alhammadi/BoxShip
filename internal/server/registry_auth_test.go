package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

func TestImageRegistry(t *testing.T) {
	for ref, want := range map[string]string{
		"nginx":                       "docker.io",
		"library/nginx:1.27":          "docker.io",
		"docker.io/me/app":            "docker.io",
		"index.docker.io/me/app":      "docker.io",
		"registry-1.docker.io/me/app": "docker.io",
		"ghcr.io/octo/app:1":          "ghcr.io",
		"Registry.Example.com:5000/team/app@sha256:" + strings.Repeat("a", 64): "registry.example.com:5000",
		"localhost:5000/app":     "localhost:5000",
		"127.0.0.1:5000/busybox": "127.0.0.1:5000",
	} {
		got, ok := imageRegistry(ref)
		if !ok || got != want {
			t.Errorf("%s: %q %v, want %q", ref, got, ok, want)
		}
	}
	for _, bad := range []string{"", "app:UPPER:x", "${IMAGE}", "a b"} {
		if got, ok := imageRegistry(bad); ok {
			t.Errorf("%q parsed as %q", bad, got)
		}
	}
}

// b3Registries saves hub (unshared), ghcr (shared) and a v2 registry
// (unshared).
func b3Registries(t *testing.T, e *b3Env) {
	t.Helper()
	e.b3Add(t, "Hub", "dockerhub", "", "hubuser", false)
	e.b3Add(t, "GitHub", "ghcr", "", "octo", true)
	e.b3Add(t, "Work", "v2", "registry.example.com:5000", "ci", false)
}

func TestCredentialsForScope(t *testing.T) {
	e := b3NewEnv(t, nil)
	b3Registries(t, e)
	s := e.serverOf(t)
	images := []string{"nginx:1.27", "ghcr.io/octo/a", "ghcr.io/octo/b", "registry.example.com:5000/x", "quay.io/other/y", "${UNRESOLVED}"}

	admin, err := s.credentialsFor(context.Background(), e.adminUser(t), images)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(admin)); !slices.Equal(got, []string{"docker.io", "ghcr.io", "registry.example.com:5000"}) {
		t.Fatalf("admin keys %v", got)
	}
	if admin["docker.io"] != (stacks.Auth{Username: "hubuser", Password: b3Pass}) {
		t.Fatalf("hub login wrong")
	}
	bob, err := s.credentialsFor(context.Background(), e.bobUser(t), images)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(bob)); !slices.Equal(got, []string{"ghcr.io"}) {
		t.Fatalf("user keys %v (unshared registries must never be used)", got)
	}
	// Only the registries the images name.
	only, _ := s.credentialsFor(context.Background(), e.adminUser(t), []string{"ghcr.io/octo/a"})
	if got := slices.Sorted(maps.Keys(only)); !slices.Equal(got, []string{"ghcr.io"}) {
		t.Fatalf("keys %v", got)
	}
	none, err := s.credentialsFor(context.Background(), e.adminUser(t), nil)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("no images: %v %v", none, err)
	}
	// slog shows the addresses only.
	s.Logger.Info("deploy", "auths", admin)
	if strings.Contains(e.log.String(), "hubuser") {
		t.Fatalf("log shows a user name: %s", e.log)
	}
}

// b3DecodeAuth decodes an X-Registry-Auth value.
func b3DecodeAuth(t *testing.T, v string) map[string]string {
	t.Helper()
	raw, err := base64.URLEncoding.DecodeString(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPullSendsOnlyUsableLogin(t *testing.T) {
	e := b3NewEnv(t, nil)
	b3Registries(t, e)
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	pull := func(s session, ref string) {
		t.Helper()
		rec := b3Check(t, s.do(e.h, "POST", imagesPath+"/pull", fmt.Sprintf(`{"ref":%q}`, ref)))
		if rec.Code != 200 {
			t.Fatalf("pull %s: %d %s", ref, rec.Code, rec.Body)
		}
	}
	pull(e.admin, "nginx")
	pull(e.admin, "ghcr.io/octo/app:1")
	pull(e.admin, "registry.example.com:5000/x")
	pull(e.admin, "quay.io/a/b")
	pull(e.bob, "nginx")
	pull(e.bob, "ghcr.io/octo/app:1")
	pull(e.bob, "registry.example.com:5000/x")

	auths := e.fake.PullAuths()
	if len(auths) != 7 {
		t.Fatalf("pulls %d", len(auths))
	}
	want := []map[string]string{
		{"username": "hubuser", "password": b3Pass, "serveraddress": dockerHubAuthKey},
		{"username": "octo", "password": b3Pass, "serveraddress": "ghcr.io"},
		{"username": "ci", "password": b3Pass, "serveraddress": "registry.example.com:5000"},
		nil, nil,
		{"username": "octo", "password": b3Pass, "serveraddress": "ghcr.io"},
		nil,
	}
	for i, w := range want {
		if w == nil {
			if auths[i] != "" {
				t.Errorf("pull %d sent a login", i)
			}
			continue
		}
		if got := b3DecodeAuth(t, auths[i]); !maps.Equal(got, w) {
			t.Errorf("pull %d: %v", i, got)
		}
	}
	// The remote host never saw anything.
	if len(e.remote.PullAuths()) != 0 {
		t.Fatalf("remote pulls %v", e.remote.PullAuths())
	}
}

func TestRegistryAuthOverrideStillWins(t *testing.T) {
	called := false
	e := b3NewEnv(t, func(d *Deps) {
		d.RegistryAuth = func(context.Context, string, string) (string, error) { called = true; return "", nil }
	})
	b3Registries(t, e)
	b3Check(t, e.admin.do(e.h, "POST", imagesPath+"/pull", `{"ref":"nginx"}`))
	if !called || e.fake.PullAuths()[0] != "" {
		t.Fatal("Deps.RegistryAuth not used")
	}
}

func TestRegistryAuthWithoutUser(t *testing.T) {
	e := b3NewEnv(t, nil)
	b3Registries(t, e)
	got, err := e.serverOf(t).registryAuth(context.Background(), "local", "nginx")
	if err != nil || got != "" {
		t.Fatalf("no user in ctx: %q %v", got, err)
	}
}

func TestDockerfileImages(t *testing.T) {
	df := `# syntax=docker/dockerfile:1
ARG BASE=alpine
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
FROM build AS test
from ghcr.io/octo/base:1 as runtime
FROM $BASE
FROM scratch
FROM \
  registry.example.com:5000/team/tool:2
COPY --from=build /out /out
COPY --from=0 /x /x
COPY --chown=1:1 --from=quay.io/a/b:1 /y /y
ADD --from=docker.io/library/busybox /bin/sh /sh
RUN echo FROM nginx
`
	images, skipped := dockerfileImages([]byte(df))
	want := []string{"golang:1.27", "ghcr.io/octo/base:1", "registry.example.com:5000/team/tool:2", "quay.io/a/b:1", "docker.io/library/busybox"}
	if !slices.Equal(images, want) {
		t.Fatalf("images %q, want %q", images, want)
	}
	if !slices.Equal(skipped, []string{"$BASE"}) {
		t.Fatalf("skipped %q", skipped)
	}
}

// TestDockerfileImagesHeredocs: here-document bodies are never read as
// instructions, so they cannot make a build send a login it does not need.
func TestDockerfileImagesHeredocs(t *testing.T) {
	for name, c := range map[string]struct {
		df   string
		want []string
	}{
		"plain":                        {"FROM alpine\nRUN <<EOF\nFROM reg.example.com/z\nEOF\nFROM ghcr.io/a\n", []string{"alpine", "ghcr.io/a"}},
		"dash, tab-indented end":       {"FROM alpine\nRUN <<-EOT\n\tFROM reg.example.com/z\n\tEOT\nFROM ghcr.io/a\n", []string{"alpine", "ghcr.io/a"}},
		"quoted words":                 {"FROM alpine\nRUN <<\"A\" <<'B'\nFROM reg.example.com/a\nA\nFROM reg.example.com/b\nB\nFROM ghcr.io/a\n", []string{"alpine", "ghcr.io/a"}},
		"two on one line":              {"FROM alpine\nCOPY <<one <<two /dst/\nFROM reg.example.com/a\none\nCOPY --from=reg.example.com/b /x /y\ntwo\nFROM ghcr.io/a\n", []string{"alpine", "ghcr.io/a"}},
		"ADD heredoc":                  {"FROM alpine\nADD <<X /f\nFROM reg.example.com/z\nX\n", []string{"alpine"}},
		"here-string is not a heredoc": {"FROM alpine\nRUN cat <<<EOF\nFROM ghcr.io/a\n", []string{"alpine", "ghcr.io/a"}},
		"only RUN, COPY, ADD open one": {"FROM alpine\nLABEL x=<<EOF\nFROM ghcr.io/a\n", []string{"alpine", "ghcr.io/a"}},
		"unterminated runs to the end": {"FROM alpine\nRUN <<EOF\nFROM reg.example.com/z\n", []string{"alpine"}},
	} {
		got, _ := dockerfileImages([]byte(c.df))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// TestDockerfileImagesEscapeDirective: "# escape=`" makes the backtick the
// continuation character (and a trailing backslash ordinary text).
func TestDockerfileImagesEscapeDirective(t *testing.T) {
	df := "# syntax=docker/dockerfile:1\n# escape=`\nFROM alpine `\n  AS ghcr.io/x\nFROM ghcr.io/x\nFROM ghcr.io/a AS b\nCOPY --from=b /x /y\nRUN echo \\\nFROM reg.example.com/z\n"
	got, _ := dockerfileImages([]byte(df))
	// "ghcr.io/x" is a stage name here, not an image. The line after the
	// backslash is its own instruction under this escape.
	want := []string{"alpine", "ghcr.io/a", "reg.example.com/z"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
	// A directive after a comment is just a comment: the escape stays "\".
	got, _ = dockerfileImages([]byte("# hello\n# escape=`\nFROM alpine \\\n  AS ghcr.io/x\nFROM ghcr.io/x\n"))
	if !slices.Equal(got, []string{"alpine"}) {
		t.Fatalf("late directive honoured: %q", got)
	}
}

func TestRedactSecretForms(t *testing.T) {
	pass := `p&s "w"d/+=?`
	for _, msg := range []string{
		"bad password " + pass,
		`{"error":"wrong ` + strings.Trim(mustJSON(pass), `"`) + `"}`,
		"https://r.example.com/token?password=" + url.QueryEscape(pass),
	} {
		got := redactSecret(msg, pass)
		if strings.Contains(got, pass) || strings.Contains(got, url.QueryEscape(pass)) ||
			strings.Contains(got, strings.Trim(mustJSON(pass), `"`)) || !strings.Contains(got, "[redacted]") {
			t.Errorf("%q → %q", msg, got)
		}
	}
	if redactSecret("nothing here", "") != "nothing here" {
		t.Fatal("empty secret changed the message")
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
