package templates

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
)

func TestComposeLabelsDropped(t *testing.T) {
	list := `{"version":"2","templates":[{"type":1,"title":"A","image":"nginx","labels":[
	  {"name":"com.docker.compose.project","value":"boxship"},
	  {"name":"com.docker.compose.service","value":"x"},
	  {"name":"app","value":"a"}]}]}`
	ts, _, err := Parse([]byte(list), "x")
	if err != nil || len(ts) != 1 {
		t.Fatal(err)
	}
	if got := ts[0].ContainerSpec.Labels; !reflect.DeepEqual(got, map[string]string{"app": "a"}) {
		t.Fatalf("labels %v", got)
	}
}

func TestCleanTextDropsFormatCharacters(t *testing.T) {
	// U+202E right-to-left override, U+200B zero-width space, U+2066/2069
	// isolates, U+FEFF byte order mark.
	in := "safe\u202egnp.exe\u200b x\u2066y\u2069\ufeff"
	if got := cleanText(in, 100); got != "safegnp.exe xy" {
		t.Fatalf("%q", got)
	}
	if got := cleanLine("Ti\u202etle", 100); got != "Title" {
		t.Fatalf("%q", got)
	}
}

// Databases and admin tools in the built-in list are published on the
// host's loopback only; apps where the first visitor becomes the admin say
// so; Vaultwarden starts with sign-ups off.
func TestBuiltinContainerDefaultsAreSafe(t *testing.T) {
	ts, _, _ := Builtin()
	byTitle := map[string]Template{}
	for _, x := range ts {
		byTitle[x.Title] = x
	}
	for _, title := range []string{"PostgreSQL", "Redis", "Adminer"} {
		x := byTitle[title]
		if x.ContainerSpec == nil || len(x.ContainerSpec.Ports) == 0 {
			t.Fatalf("%s: no ports", title)
		}
		for _, p := range x.ContainerSpec.Ports {
			if p.HostIP != "127.0.0.1" {
				t.Errorf("%s publishes %d on %q, want 127.0.0.1", title, p.ContainerPort, p.HostIP)
			}
		}
		if x.Note == "" {
			t.Errorf("%s: no note", title)
		}
	}
	if !strings.Contains(byTitle["Redis"].Note, "password") {
		t.Error("Redis note does not say how to set a password")
	}
	for _, f := range byTitle["Vaultwarden"].Env {
		if f.Name == "SIGNUPS_ALLOWED" && f.Default != "false" {
			t.Errorf("Vaultwarden sign-ups default %q", f.Default)
		}
	}
	if !strings.Contains(byTitle["Vaultwarden"].Note, "HTTPS") {
		t.Error("Vaultwarden note does not mention HTTPS")
	}
	for _, title := range []string{"Uptime Kuma", "Gitea", "WordPress with MariaDB", "Gitea with PostgreSQL", "Nextcloud"} {
		if !strings.Contains(byTitle[title].Note, "right away") {
			t.Errorf("%s: no note to finish the setup right away", title)
		}
	}
	// No container template carries a password default.
	for _, x := range ts {
		for _, f := range x.Env {
			if strings.Contains(strings.ToUpper(f.Name), "PASSWORD") && f.Default != "" {
				t.Errorf("%s: %s has a default", x.Title, f.Name)
			}
		}
	}
}

// The built-in stack files publish no database ports and contain no
// passwords: every secret is a required variable that the template asks for.
func TestBuiltinStackFilesAreSafe(t *testing.T) {
	ts, _, _ := Builtin()
	databases := []string{"postgres", "mariadb", "mysql", "redis"}
	for _, x := range ts {
		if x.Type != TypeStack {
			continue
		}
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(x.Repository.Stackfile)))
		if err != nil {
			t.Fatal(err)
		}
		env := map[string]string{}
		fields := map[string]bool{}
		for _, f := range x.Env {
			fields[f.Name] = true
			env[f.Name] = f.Default
			if f.Default == "" {
				env[f.Name] = "v"
			}
		}
		p, err := loader.LoadWithContext(context.Background(), types.ConfigDetails{
			WorkingDir:  t.TempDir(),
			ConfigFiles: []types.ConfigFile{{Filename: "compose.yaml", Content: data}},
			Environment: env,
		}, func(o *loader.Options) { o.SetProjectName("tpl", true); o.SkipResolveEnvironment = true })
		if err != nil {
			t.Fatalf("%s: %v", x.Title, err)
		}
		for _, svc := range p.Services {
			for _, db := range databases {
				if strings.HasPrefix(svc.Image, db+":") && len(svc.Ports) > 0 {
					t.Errorf("%s: database service %s publishes ports", x.Title, svc.Name)
				}
			}
		}
		// Every value of a *PASSWORD*/*PASSWD* key is a variable from the
		// template's fields, required with ${NAME:?…}.
		for _, line := range strings.Split(string(data), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
			if !ok || !(strings.Contains(k, "PASSWORD") || strings.Contains(k, "PASSWD")) {
				continue
			}
			v = strings.TrimSpace(v)
			name, _, _ := strings.Cut(strings.TrimPrefix(v, "${"), ":?")
			if !strings.HasPrefix(v, "${") || !strings.Contains(v, ":?") || !fields[name] {
				t.Errorf("%s: %s is not a required template variable: %s", x.Title, k, v)
			}
		}
	}
}
