package validate

import (
	"strings"
	"testing"
)

func TestMilestone4BoolRules(t *testing.T) {
	cases := []struct {
		name string
		fn   func(string) bool
		ok   []string
		bad  []string
	}{
		{"StackName", StackName,
			[]string{"web", "a", "0", "my-app_2", strings.Repeat("a", 63)},
			[]string{"", "Web", "-web", "_web", "../x", "a/b", "a.b", "a b", "web\x00", strings.Repeat("a", 64), "é"}},
		{"AdoptPath", AdoptPath,
			[]string{"/srv/app", "/srv/app/compose.yaml", "/home/u/My Stack/.env"},
			[]string{"", "/", "srv/app", "./app", "/srv/../etc", "/srv/app/", "/srv//app", "/a\x00b", "/" + strings.Repeat("a", 4096), "/\xff"}},
		{"RegistryName", RegistryName,
			[]string{"Docker Hub", "ghcr", "my.registry_1"},
			[]string{"", " hub", "hub ", "#hub", strings.Repeat("r", 65)}},
		{"EnvName", EnvName,
			[]string{"A", "_x", "DB_PASSWORD", "a1", strings.Repeat("A", 128)},
			[]string{"", "1A", "A-B", "A B", "A=B", "Ä", strings.Repeat("A", 129)}},
		{"TemplateEnvValue", TemplateEnvValue,
			[]string{"", "hello world", `'"$#\`, strings.Repeat("v", 4096)},
			[]string{"a\nB=c", "a\rb", "a\x00", strings.Repeat("v", 4097), "\xff"}},
	}
	for _, c := range cases {
		for _, s := range c.ok {
			if !c.fn(s) {
				t.Errorf("%s(%q) = false, want true", c.name, s)
			}
		}
		for _, s := range c.bad {
			if c.fn(s) {
				t.Errorf("%s(%q) = true, want false", c.name, s)
			}
		}
	}
}

func TestStackText(t *testing.T) {
	if err := StackText("services: {}\n", 1024); err != nil {
		t.Fatal(err)
	}
	if err := StackText(strings.Repeat("a", 1024), 1024); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	for _, s := range []string{strings.Repeat("a", 1025), "a\x00b", "\xff\xfe"} {
		if StackText(s, 1024) == nil {
			t.Errorf("%q accepted", s[:min(len(s), 10)])
		}
	}
}

func TestRegistryAddress(t *testing.T) {
	ok := []struct{ kind, in, want string }{
		{"dockerhub", "", "docker.io"},
		{"dockerhub", "docker.io", "docker.io"},
		{"dockerhub", "index.docker.io", "docker.io"},
		{"dockerhub", "https://index.docker.io/v1/", "docker.io"},
		{"dockerhub", "registry-1.docker.io", "docker.io"},
		{"ghcr", "", "ghcr.io"},
		{"ghcr", "GHCR.io", "ghcr.io"},
		{"ghcr", "https://ghcr.io/", "ghcr.io"},
		{"v2", "https://Registry.Example.com:5000/", "registry.example.com:5000"},
		{"v2", "registry.example.com", "registry.example.com"},
		{"v2", "127.0.0.1:5000", "127.0.0.1:5000"},
		{"v2", "[::1]:5000", "[::1]:5000"},
		{"v2", "localhost:5000", "localhost:5000"},
		{"v2", "index.docker.io", "docker.io"},
	}
	for _, c := range ok {
		got, err := RegistryAddress(c.kind, c.in)
		if err != nil || got != c.want {
			t.Errorf("RegistryAddress(%q, %q) = %q, %v; want %q", c.kind, c.in, got, err, c.want)
		}
	}
	bad := []struct{ kind, in string }{
		{"dockerhub", "ghcr.io"},
		{"ghcr", "docker.io"},
		{"v2", ""},
		{"v2", "http://registry.example.com"},
		{"v2", "ftp://registry.example.com"},
		{"v2", "https://user@registry.example.com"},
		{"v2", "user:pw@registry.example.com"},
		{"v2", "registry.example.com/path"},
		{"v2", "registry.example.com?x=1"},
		{"v2", "registry.example.com:0"},
		{"v2", "registry.example.com:65536"},
		{"v2", "registry.example.com:"},
		{"v2", "registry example.com"},
		{"v2", "-bad.example.com"},
		{"v2", "registry.example.com\x00"},
		{"v2", "[1.2.3.4]:80"},
		{"v2", "ghcr.io/v1/"},
		{"other", "registry.example.com"},
		{"", ""},
	}
	for _, c := range bad {
		if got, err := RegistryAddress(c.kind, c.in); err == nil {
			t.Errorf("RegistryAddress(%q, %q) = %q, want an error", c.kind, c.in, got)
		}
	}
}

func TestRegistryCredential(t *testing.T) {
	if err := RegistryCredential("bot", "s3cret pass!"); err != nil {
		t.Fatal(err)
	}
	if err := RegistryCredential(strings.Repeat("u", 256), strings.Repeat("p", 4096)); err != nil {
		t.Fatalf("at the limits: %v", err)
	}
	for _, c := range [][2]string{
		{"", "p"}, {"u", ""}, {strings.Repeat("u", 257), "p"}, {"u", strings.Repeat("p", 4097)},
		{"u\x00", "p"}, {"u", "p\x00"}, {"u", "p\n"}, {"u\t", "p"}, {"u", "\xff"},
	} {
		if err := RegistryCredential(c[0], c[1]); err == nil {
			t.Errorf("%q/%q accepted", c[0], c[1])
		}
	}
	if err := RegistryCredential("u", "Secret-Marker\n"); err == nil || strings.Contains(err.Error(), "Secret-Marker") {
		t.Errorf("error echoes the password: %v", err)
	}
}

func TestTemplatesURL(t *testing.T) {
	for _, s := range []string{"", "https://example.com/templates.json", "https://raw.example.com:8443/a/b.json?x=1"} {
		if err := TemplatesURL(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{
		"http://example.com/t.json", "https://user@example.com/t.json", "https://u:p@example.com/t.json",
		"https://example.com/a b.json", "https://example.com/\n", "example.com/t.json", "https://",
		"https://" + strings.Repeat("a", 2048), "file:///etc/passwd", "javascript:alert(1)",
	} {
		if err := TemplatesURL(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestTemplateRepo(t *testing.T) {
	ok := []struct {
		url, file string
		want      RepoRef
	}{
		{"https://github.com/Owner/repo", "templates/stacks/web/compose.yaml",
			RepoRef{Host: "github.com", Namespace: "Owner", Repo: "repo", File: "templates/stacks/web/compose.yaml"}},
		{"https://github.com/owner/repo.git#v1.2", "compose.yaml",
			RepoRef{Host: "github.com", Namespace: "owner", Repo: "repo", Ref: "v1.2", File: "compose.yaml"}},
		{"https://GitLab.example.com:8443/group/sub/repo/#release/2026", "deploy/docker-compose.yml",
			RepoRef{Host: "gitlab.example.com:8443", Namespace: "group/sub", Repo: "repo", Ref: "release/2026", File: "deploy/docker-compose.yml"}},
	}
	for _, c := range ok {
		got, err := TemplateRepo(c.url, c.file)
		if err != nil || got != c.want {
			t.Errorf("TemplateRepo(%q, %q) = %+v, %v; want %+v", c.url, c.file, got, err, c.want)
		}
	}
	if got, _ := TemplateRepo("https://github.com/o/r.git", "c.yml"); got.URL() != "https://github.com/o/r" {
		t.Errorf("URL() = %q", got.URL())
	}
	bad := [][2]string{
		{"", "c.yml"},
		{"http://github.com/o/r", "c.yml"},
		{"https://u@github.com/o/r", "c.yml"},
		{"https://github.com/r", "c.yml"},
		{"https://github.com/", "c.yml"},
		{"https://github.com/o/r?x=1", "c.yml"},
		{"https://github.com/o/../r", "c.yml"},
		{"https://github.com/o/%2e%2e/r", "c.yml"},
		{"https://github.com/o/r#../main", "c.yml"},
		{"https://github.com/o/r#a b", "c.yml"},
		{"https://github.com/o/r#" + strings.Repeat("a", 129), "c.yml"},
		{"https://github.com/o/r", ""},
		{"https://github.com/o/r", "/etc/passwd"},
		{"https://github.com/o/r", "../c.yml"},
		{"https://github.com/o/r", "a/../../c.yml"},
		{"https://github.com/o/r", "a\x00.yml"},
		{"https://github.com/o/r", strings.Repeat("a", 513)},
	}
	for _, c := range bad {
		if got, err := TemplateRepo(c[0], c[1]); err == nil {
			t.Errorf("TemplateRepo(%q, %q) = %+v, want an error", c[0], c[1], got)
		}
	}
}

func TestTemplateRepoRefAndStackfileRules(t *testing.T) {
	const repo = "https://github.com/acme/app"
	for _, ref := range []string{"main", "v1.2.3", "release/2026", "feature-x"} {
		if _, err := TemplateRepo(repo+"#"+ref, "compose.yaml"); err != nil {
			t.Errorf("ref %q refused: %v", ref, err)
		}
	}
	for _, ref := range []string{"/x", "-x", ".x", "a/./b", "a//b", "a/", "a.", "a.lock", "a/.b", "a..b", "ma‮in"} {
		if _, err := TemplateRepo(repo+"#"+ref, "compose.yaml"); err == nil {
			t.Errorf("ref %q accepted", ref)
		}
	}
	for _, f := range []string{".", "./", "comp‮ose.yaml", "a/​b.yaml"} {
		if _, err := TemplateRepo(repo, f); err == nil {
			t.Errorf("stack file %q accepted", f)
		}
	}
	if _, err := TemplateRepo(repo, "deploy/compose.yaml"); err != nil {
		t.Errorf("nested stack file refused: %v", err)
	}
}
