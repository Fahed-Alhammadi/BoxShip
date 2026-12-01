package templates

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// A v2 list with shapes seen in real lists: numbers as strings, ports
// without a host part, env selects and presets, the older "set" form,
// HTML in notes, a Swarm stack and broken entries.
const v2Fixture = `{
  "version": "2",
  "templates": [
    {
      "type": 1, "title": "Web <b>server</b>", "description": "Serves <i>files</i>",
      "note": "Read the <a href=\"https://example.com\">docs</a>.<br>Second line &amp; more<script>alert(1)</script>",
      "categories": ["Web", "web", "Proxy"], "platform": "linux", "logo": "https://example.com/logo.png",
      "image": "nginx:latest", "name": "web", "command": "nginx -g 'daemon off;'",
      "ports": ["8080:80/tcp", "443/udp", "127.0.0.1:8443:443", 53],
      "volumes": [{"container": "/data"}, {"container": "/etc/conf", "bind": "/srv/conf", "readonly": true}],
      "labels": [{"name": "app", "value": "web"}],
      "restart_policy": "unless-stopped", "privileged": false, "interactive": "true",
      "hostname": "web1", "network": "host",
      "env": [
        {"name": "MODE", "label": "Mode", "select": [{"text": "Fast", "value": "fast"}, {"text": "Safe", "value": "safe", "default": true}]},
        {"name": "TOKEN", "label": "Token", "description": "Your token"},
        {"name": "FIXED", "label": "Fixed", "default": "abc", "preset": true},
        {"name": "OLD", "set": "legacy"},
        {"name": "NUM", "default": 42}
      ]
    },
    {"type": "1", "title": "String type", "image": "redis", "administrator_only": true},
    {"type": 2, "title": "Swarm only", "repository": {"url": "https://github.com/o/r", "stackfile": "stack.yml"}},
    {"type": 1, "title": "Bad image", "image": "Not An Image!!"},
    {"type": 1, "title": "", "image": "nginx"},
    {"type": 1, "title": "Bad port", "image": "nginx", "ports": ["abc:80"]},
    {"type": 1, "title": "Bad env", "image": "nginx", "env": [{"name": "1BAD"}]},
    {"type": 1, "title": "Bad restart", "image": "nginx", "restart_policy": "sometimes"},
    {"type": 1, "title": "Unclosed quote", "image": "nginx", "command": "sh -c 'echo"},
    {"type": 3, "title": "Stack", "repository": {"url": "https://gitlab.com/group/sub/app.git#v1.2", "stackfile": "deploy/compose.yaml"}},
    {"type": 3, "title": "Inline stack without repository"},
    {"type": 3, "title": "Bad repo", "repository": {"url": "http://example.com/o/r", "stackfile": "c.yml"}},
    {"type": 3, "title": "Escaping stackfile", "repository": {"url": "https://github.com/o/r", "stackfile": "../x.yml"}},
    "not an object",
    {"type": 9, "title": "Unknown type", "image": "nginx"}
  ]
}`

func TestParseV2(t *testing.T) {
	ts, skipped, err := Parse([]byte(v2Fixture), "https://lists.example.com/t.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 3 || skipped != 12 {
		t.Fatalf("%d templates, %d skipped", len(ts), skipped)
	}
	web := ts[0]
	if web.Type != TypeContainer || web.Title != "Web server" || web.Description != "Serves files" {
		t.Fatalf("%+v", web)
	}
	if web.Note != "Read the docs.\nSecond line & morealert(1)" {
		t.Fatalf("note %q", web.Note)
	}
	if !reflect.DeepEqual(web.Categories, []string{"Web", "Proxy"}) || web.Platform != "linux" || web.AdministratorOnly {
		t.Fatalf("%+v", web)
	}
	wantEnv := []EnvField{
		{Name: "MODE", Label: "Mode", Default: "safe", Select: []EnvOption{{Text: "Fast", Value: "fast"}, {Text: "Safe", Value: "safe", Default: true}}},
		{Name: "TOKEN", Label: "Token", Description: "Your token"},
		{Name: "FIXED", Label: "Fixed", Default: "abc", Preset: true},
		{Name: "OLD", Label: "OLD", Default: "legacy", Preset: true},
		{Name: "NUM", Label: "NUM", Default: "42"},
	}
	if !reflect.DeepEqual(web.Env, wantEnv) {
		t.Fatalf("env\n got %+v\nwant %+v", web.Env, wantEnv)
	}
	s := web.ContainerSpec
	want := &docker.ContainerSpec{
		Image: "nginx:latest", Name: "web", Cmd: []string{"nginx", "-g", "daemon off;"},
		Hostname: "web1", TTY: true, OpenStdin: true, Network: "host",
		Env:    []string{"MODE=safe", "TOKEN=", "FIXED=abc", "OLD=legacy", "NUM=42"},
		Labels: map[string]string{"app": "web"},
		Ports: []docker.PortBinding{
			{HostPort: 8080, ContainerPort: 80, Protocol: "tcp"},
			{ContainerPort: 443, Protocol: "udp"},
			{HostIP: "127.0.0.1", HostPort: 8443, ContainerPort: 443, Protocol: "tcp"},
			{ContainerPort: 53, Protocol: "tcp"},
		},
		Mounts: []docker.MountSpec{
			{Type: docker.MountVolume, Source: "web-data", Target: "/data"},
			{Type: docker.MountBind, Source: "/srv/conf", Target: "/etc/conf", ReadOnly: true},
		},
		Restart: docker.RestartSpec{Name: "unless-stopped"},
	}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("spec\n got %+v\nwant %+v", s, want)
	}
	if ts[1].Title != "String type" || !ts[1].AdministratorOnly || ts[1].ContainerSpec.Image != "redis" {
		t.Fatalf("%+v", ts[1])
	}
	st := ts[2]
	if st.Type != TypeStack || st.ContainerSpec != nil ||
		!reflect.DeepEqual(st.Repository, &Repo{URL: "https://gitlab.com/group/sub/app", Ref: "v1.2", Stackfile: "deploy/compose.yaml"}) {
		t.Fatalf("%+v %+v", st, st.Repository)
	}
	// The logo is not part of the normalised template.
	b, _ := json.Marshal(ts)
	if strings.Contains(string(b), "logo") {
		t.Fatal("logo leaked into the JSON")
	}
}

func TestParseV3IDsAndStability(t *testing.T) {
	list := `{"version":"3","templates":[
	  {"id": 7, "type": 1, "title": "A", "image": "nginx"},
	  {"type": 1, "title": "B", "image": "redis"},
	  {"id": "7", "type": 1, "title": "A", "image": "nginx"}
	]}`
	ts, skipped, err := Parse([]byte(list), "src")
	if err != nil || len(ts) != 2 || skipped != 1 {
		t.Fatalf("%d %d %v (a duplicate ID is skipped)", len(ts), skipped, err)
	}
	for _, x := range ts {
		if !ValidID(x.ID) {
			t.Fatalf("id %q", x.ID)
		}
	}
	again, _, _ := Parse([]byte(list), "src")
	if again[0].ID != ts[0].ID || again[1].ID != ts[1].ID {
		t.Fatal("IDs are not stable")
	}
	// A v3 id keeps its template's ID when the order changes.
	reordered := `{"version":"3","templates":[{"type":1,"title":"Z","image":"busybox"},{"id":7,"type":1,"title":"A","image":"nginx"}]}`
	r, _, _ := Parse([]byte(reordered), "src")
	if r[1].ID != ts[0].ID {
		t.Fatal("v3 id did not keep the ID")
	}
	// Another list gives other IDs.
	other, _, _ := Parse([]byte(list), "other")
	if other[0].ID == ts[0].ID {
		t.Fatal("IDs collide across lists")
	}
}

func TestParseDocumentErrors(t *testing.T) {
	for name, doc := range map[string]string{
		"not json":       `<html>`,
		"no version":     `{"templates":[]}`,
		"version 1":      `{"version":"1","templates":[]}`,
		"too many":       `{"version":"2","templates":[` + strings.Repeat(`{},`, MaxTemplates) + `{}]}`,
		"templates type": `{"version":"2","templates":{}}`,
	} {
		if _, _, err := Parse([]byte(doc), "x"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, _, err := Parse(make([]byte, MaxListBytes+1), "x"); err == nil {
		t.Error("oversize list accepted")
	}
	if ts, skipped, err := Parse([]byte(`{"version":2,"templates":[]}`), "x"); err != nil || len(ts) != 0 || skipped != 0 {
		t.Errorf("numeric version: %v", err)
	}
}

func TestParsePort(t *testing.T) {
	for in, want := range map[string][]docker.PortBinding{
		"80":                  {{ContainerPort: 80, Protocol: "tcp"}},
		"80/udp":              {{ContainerPort: 80, Protocol: "udp"}},
		"8080:80":             {{HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}},
		"8080:80/TCP":         {{HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}},
		"0.0.0.0:53:53/udp":   {{HostIP: "0.0.0.0", HostPort: 53, ContainerPort: 53, Protocol: "udp"}},
		"7000-7001:8000-8001": {{HostPort: 7000, ContainerPort: 8000, Protocol: "tcp"}, {HostPort: 7001, ContainerPort: 8001, Protocol: "tcp"}},
		"9000-9001":           {{ContainerPort: 9000, Protocol: "tcp"}, {ContainerPort: 9001, Protocol: "tcp"}},
	} {
		got, ok := parsePort(in)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "x", "0", "70000", "80/icmp", "1:2:3:4", "8000-8001:80", "1-1000", "a.b:80:80", "90-80"} {
		if _, ok := parsePort(in); ok {
			t.Errorf("%s accepted", in)
		}
	}
}

func TestSplitCommand(t *testing.T) {
	for in, want := range map[string][]string{
		`redis-server --appendonly yes`: {"redis-server", "--appendonly", "yes"},
		`sh -c "echo hi && sleep 1"`:    {"sh", "-c", "echo hi && sleep 1"},
		`a 'b c' "d \"e\"" f\ g`:        {"a", "b c", `d "e"`, "f g"},
		`  spaced   out  `:              {"spaced", "out"},
		`x ''`:                          {"x", ""},
	} {
		got, ok := splitCommand(in)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{`a "b`, `a 'b`, `a \`} {
		if _, ok := splitCommand(in); ok {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestCleanText(t *testing.T) {
	for in, want := range map[string]string{
		"<p>One</p><p>Two</p>":              "One\nTwo",
		"a<br/>b<BR>c":                      "a\nb\nc",
		"&lt;script&gt;x&lt;/script&gt;":    "<script>x</script>", // text, never rendered
		"tab\there\x00\x07":                 "tab here",
		"<img src=x onerror=alert(1)>hello": "hello",
		"a\n\n\n\nb":                        "a\n\nb",
	} {
		if got := cleanText(in, 100); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := cleanText(strings.Repeat("é", 10), 5); got != "éé" {
		t.Errorf("truncate on rune boundary: %q", got)
	}
	if got := cleanLine("a\nb   c", 10); got != "a b c" {
		t.Errorf("cleanLine: %q", got)
	}
}

func TestEnvFieldValue(t *testing.T) {
	sel := EnvField{Name: "M", Default: "a", Select: []EnvOption{{Value: "a"}, {Value: "b"}}}
	if v, err := sel.Value("b", true); err != nil || v != "b" {
		t.Fatal(v, err)
	}
	if _, err := sel.Value("c", true); err == nil {
		t.Fatal("option outside the select accepted")
	}
	if v, _ := sel.Value("", false); v != "a" {
		t.Fatal(v)
	}
	preset := EnvField{Name: "P", Default: "fixed", Preset: true}
	if v, _ := preset.Value("changed", true); v != "fixed" {
		t.Fatal("preset changed by the user")
	}
}
