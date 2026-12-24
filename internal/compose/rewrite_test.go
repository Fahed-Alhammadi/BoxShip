package compose

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

func TestRewriteRelative(t *testing.T) {
	in := `# my app
x-vols: &vols
  - ./shared:/shared   # shared data
services:
  app:
    image: nginx
    volumes:
      - ./data:/data:ro
      - ../up:/up
      - .:/all
      - /abs:/abs
      - named:/named
      - /anon
      - ~/home:/home
      - ${DIR}/x:/x
      - type: bind
        source: ./long
        target: /long
      - type: volume
        source: named
        target: /v
    env_file: ./app.env
    build: ./src
  other:
    image: nginx
    volumes: *vols
    env_file:
      - ./a.env
      - path: ./b.env
        required: false
    build:
      context: https://github.com/x/y.git#main
configs:
  c:
    file: ./c.conf
secrets:
  s:
    file: s.txt
volumes:
  named: {}
`
	out, issues, err := RewriteRelative(in, "/srv/app")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# my app", "# shared data",
		"/srv/app/data:/data:ro", "/srv/up:/up", "/srv/app:/all", "- /abs:/abs", "- named:/named", "- /anon",
		"- ~/home:/home", "- ${DIR}/x:/x", "source: /srv/app/long", "source: named",
		"env_file: /srv/app/app.env", "build: /srv/app/src", "/srv/app/shared:/shared",
		"- /srv/app/a.env", "path: /srv/app/b.env", "context: https://github.com/x/y.git#main",
		"file: /srv/app/c.conf", "file: /srv/app/s.txt",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Count(out, "/srv/app/shared") != 1 {
		t.Errorf("anchored list rewritten more than once:\n%s", out)
	}
	count := map[string]int{}
	for _, is := range issues {
		if is.Line == 0 {
			t.Errorf("issue without a line: %+v", is)
		}
		count[is.Code]++
	}
	if len(count) != 2 || count[CodeRelative] != 2 || count[CodeUnreadable] != 4 {
		t.Fatalf("issues %+v", issues)
	}
	// The result is still a valid compose file with the same services.
	if r := Validate(context.Background(), "app", "/srv/app", out, "DIR=/d\nHOME=/h\n"); len(r.Errors) != 0 {
		t.Fatalf("rewritten file invalid: %+v\n%s", r.Errors, out)
	}
	if _, _, err := RewriteRelative(in, "relative/dir"); err == nil {
		t.Fatal("relative working dir accepted")
	}
	if _, _, err := RewriteRelative("a: [", "/x"); err == nil {
		t.Fatal("broken YAML accepted")
	}
}

// Outside the short volume syntax a bare word is a path too, as in compose.
func TestRewriteBareWords(t *testing.T) {
	in := `services:
  app:
    build:
      context: app
      additional_contexts:
        lib: lib
        base: docker-image://alpine
        other: service:db
        git: https://github.com/x/y.git
    env_file: [app.env, .env, ./.env]
    label_file: labels.txt
    volumes:
      - data:/named
      - {type: bind, source: data, target: /data}
  db:
    build:
      context: github.com/x/y
      additional_contexts: [lib=libs, up=../up]
    env_file:
      - path: db.env
secrets:
  s: {file: secret.txt}
volumes:
  data: {}
  bound:
    driver: local
    driver_opts: {type: none, o: bind, device: bound}
`
	out, issues, err := RewriteRelative(in, "/srv/app")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"context: /srv/app/app", "lib: /srv/app/lib", "base: docker-image://alpine", "other: service:db", "git: https://github.com/x/y.git",
		"env_file: [/srv/app/app.env, .env, ./.env]", "label_file: /srv/app/labels.txt", "- data:/named", "source: /srv/app/data",
		"context: github.com/x/y\n", "[lib=/srv/app/libs, up=/srv/up]", "path: /srv/app/db.env", "file: /srv/app/secret.txt", "device: /srv/app/bound",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	// What compose reads inside BoxShip's container is named in a warning.
	var unreadable []string
	for _, is := range issues {
		if is.Code != CodeUnreadable {
			t.Errorf("issue %+v", is)
		}
		unreadable = append(unreadable, is.Message)
	}
	all := strings.Join(unreadable, "\n")
	for _, p := range []string{"/srv/app/app ", "/srv/app/lib ", "/srv/app/app.env ", "/srv/app/labels.txt ", "/srv/app/libs ", "/srv/up ", "/srv/app/db.env "} {
		if !strings.Contains(all, p) {
			t.Errorf("no warning about %s:\n%s", p, all)
		}
	}
	if len(unreadable) != 7 {
		t.Errorf("%d warnings:\n%s", len(unreadable), all)
	}
}

func TestRewriteMergeKeys(t *testing.T) {
	in := "x-base: &base\n  volumes:\n    - ./cfg:/cfg\nservices:\n  a:\n    <<: *base\n    image: x\n  b:\n    <<: *base\n    image: y\n"
	out, _, err := RewriteRelative(in, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "- /w/cfg:/cfg") || strings.Contains(out, "./cfg") {
		t.Fatalf("merge key not followed:\n%s", out)
	}
}

func TestMerge(t *testing.T) {
	base := "# comment\nservices:\n  web:\n    image: nginx:1\n    volumes: [./html:/html]\n    environment: {A: \"1\"}\n"
	over := "services:\n  web:\n    image: nginx:2\n    environment: {B: \"2\"}\n  db:\n    image: postgres\n"
	out, issues, err := Merge([]string{base, over}, "/srv/site")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Services map[string]struct {
			Image       string
			Volumes     []string
			Environment any
		}
	}
	if err := yaml.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	web := m.Services["web"]
	env, _ := json.Marshal(web.Environment)
	if web.Image != "nginx:2" || !strings.Contains(string(env), "A=1") || !strings.Contains(string(env), "B=2") ||
		!slices.Equal(web.Volumes, []string{"/srv/site/html:/html"}) || m.Services["db"].Image != "postgres" {
		t.Fatalf("merged %+v\n%s", m, out)
	}
	if len(issues) == 0 || issues[0].Code != CodeMerged {
		t.Fatalf("issues %+v", issues)
	}
	if _, _, err := Merge(nil, "/x"); err == nil {
		t.Fatal("no files accepted")
	}
}

func inspectJSON(t *testing.T, v map[string]any) docker.ContainerDetails {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return docker.ContainerDetails{Raw: raw}
}

func TestReconstruct(t *testing.T) {
	web := inspectJSON(t, map[string]any{
		"Id": "1", "Name": "/legacy-web-1", "Created": "2026-01-01T00:00:00Z",
		"Config": map[string]any{
			"Image": "nginx:1.27", "Cmd": []string{"nginx", "-g", "daemon off;"}, "Entrypoint": []string{"/docker-entrypoint.sh"},
			"Env":    []string{"PATH=/usr/bin", "NGINX_VERSION=1.27", "PASSWORD=pa$$word"},
			"Labels": map[string]string{"com.docker.compose.project": "legacy", "com.docker.compose.service": "web", "traefik.enable": "true"},
		},
		"HostConfig": map[string]any{
			"PortBindings":  map[string]any{"80/tcp": []map[string]string{{"HostIp": "", "HostPort": "8080"}}, "53/udp": []map[string]string{{"HostIp": "127.0.0.1", "HostPort": "53"}}},
			"RestartPolicy": map[string]string{"Name": "unless-stopped"},
			"NetworkMode":   "legacy_default",
		},
		"Mounts": []map[string]any{
			{"Type": "bind", "Source": "/srv/legacy/html", "Destination": "/usr/share/nginx/html", "RW": false},
			{"Type": "volume", "Name": "legacy_cache", "Destination": "/cache", "RW": true},
			{"Type": "volume", "Name": "shared", "Destination": "/shared", "RW": true},
			{"Type": "volume", "Name": strings.Repeat("a", 64), "Destination": "/anon", "RW": true},
		},
		"NetworkSettings": map[string]any{"Networks": map[string]any{"legacy_default": map[string]any{}, "legacy_front": map[string]any{}, "proxy": map[string]any{}}},
	})
	web2 := web
	db := inspectJSON(t, map[string]any{
		"Id": "2", "Name": "/my-db", "Created": "2026-01-01T00:00:00Z",
		"Config": map[string]any{
			"Image": "postgres:17", "Labels": map[string]string{"com.docker.compose.project": "legacy", "com.docker.compose.service": "db"},
		},
		"HostConfig":      map[string]any{"NetworkMode": "host", "RestartPolicy": map[string]string{"Name": "no"}},
		"NetworkSettings": map[string]any{"Networks": map[string]any{"host": map[string]any{}}},
	})
	images := map[string]ImageDefaults{"nginx:1.27": {
		Env: []string{"PATH=/usr/bin", "NGINX_VERSION=1.27"}, Cmd: []string{"nginx", "-g", "daemon off;"}, Entrypoint: []string{"/docker-entrypoint.sh"},
	}}
	out, env, warnings := Reconstruct("legacy", []docker.ContainerDetails{web, web2, db}, images)
	if env != "" {
		t.Fatalf("env %q", env)
	}
	if !strings.HasPrefix(out, "# "+ReconstructHeader) {
		t.Fatalf("no header:\n%s", out)
	}
	for _, want := range []string{
		"image: nginx:1.27", "PASSWORD: pa$$$$word", "- 8080:80", "- 127.0.0.1:53:53/udp",
		"/srv/legacy/html:/usr/share/nginx/html:ro", "- cache:/cache", "- shared:/shared", "- /anon",
		"restart: unless-stopped", "traefik.enable", "network_mode: host", "container_name: my-db",
		"- front", "- proxy", "external: true",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"NGINX_VERSION", "daemon off", "docker-entrypoint", "com.docker.compose", "legacy-web-1", "legacy_default", "restart: \"no\""} {
		if strings.Contains(out, unwanted) {
			t.Errorf("unexpected %q in\n%s", unwanted, out)
		}
	}
	got := codes(warnings)
	for _, c := range []string{CodeReconstructed, CodeScaled, CodeInlineEnv} {
		if !slices.Contains(got, c) {
			t.Errorf("warning %s missing: %v", c, got)
		}
	}
	// The file is a valid compose file.
	if r := Validate(context.Background(), "legacy", "/srv/legacy", out, ""); len(r.Errors) != 0 {
		t.Fatalf("reconstructed file invalid: %+v\n%s", r.Errors, out)
	}
}
