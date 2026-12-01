package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

type b2sIssue = compose.Issue

// b2sHelperFile is the helper's answer for reading a file.
func b2sHelperFile(body string) []byte {
	return []byte(fmt.Sprintf("{\"size\":%d}\n%s", len(body), body))
}

const b2sLegacyCompose = "# legacy app\nservices:\n  web:\n    image: nginx:1.27\n    volumes:\n      - ./html:/usr/share/nginx/html # site\n  db:\n    image: postgres:17\n"

func TestAdoptPreviewFromHost(t *testing.T) {
	e := b2sNewEnv(t, func(f *dockertest.FakeAPI) {
		b2sLegacy(f)
		f.HelperOutput = map[string][]byte{
			"read /srv/legacy/compose.yaml": b2sHelperFile(b2sLegacyCompose),
			"read /srv/legacy/.env":         b2sHelperFile("PASSWORD=x\n"),
		}
	}, testSelfID, nil)
	p := b2sDecode[AdoptPreviewJSON](t, e.req("POST", "/api/hosts/local/external-stacks/legacy/adopt-preview"), 200)
	if p.Source != adoptFromHost || p.Env != "PASSWORD=x\n" || len(p.Unreadable) != 0 {
		t.Fatalf("preview %+v", p)
	}
	if !strings.Contains(p.Compose, "- /srv/legacy/html:/usr/share/nginx/html # site") || !strings.Contains(p.Compose, "# legacy app") {
		t.Fatalf("compose not rewritten with comments:\n%s", p.Compose)
	}
	noHelpersLeft(t, e.fake)
	// Adopt = create with adopt:true while the project runs, then deploy.
	st := b2sDecode[StackJSON](t, e.send("POST", "/api/hosts/local/stacks", map[string]any{
		"name": "legacy", "compose": p.Compose, "env": p.Env, "adopt": true,
	}), 201)
	if st.SourceKind != SourceAdopted || st.ContainerCount != 2 {
		t.Fatalf("adopted %+v", st)
	}
	lines := b2sLines(t, e.req("POST", "/api/hosts/local/stacks/legacy/deploy"))
	if lines[len(lines)-1].Type != stacks.LineDone {
		t.Fatalf("%+v", lines)
	}
	if d := e.runner.CallsOf("deploy"); len(d) != 1 || d[0].Deploy.Env != "PASSWORD=x\n" {
		t.Fatalf("deploy %+v", d)
	}
}

func TestAdoptPreviewMergesSeveralFiles(t *testing.T) {
	e := b2sNewEnv(t, func(f *dockertest.FakeAPI) {
		b2sLegacy(f)
		for _, id := range f.ContainerIDs() {
			if c, _ := f.Container(id); c.Labels[stacks.LabelProject] == "legacy" {
				c.Labels[stacks.LabelConfigFiles] = "/srv/legacy/compose.yaml,/srv/legacy/compose.override.yaml"
			}
		}
		f.HelperOutput = map[string][]byte{
			"read /srv/legacy/compose.yaml":          b2sHelperFile(b2sLegacyCompose),
			"read /srv/legacy/compose.override.yaml": b2sHelperFile("services:\n  web:\n    image: nginx:1.28\n"),
			"read /srv/legacy/.env":                  b2sHelperFile(""),
		}
	}, testSelfID, nil)
	p := b2sDecode[AdoptPreviewJSON](t, e.req("POST", "/api/hosts/local/external-stacks/legacy/adopt-preview"), 200)
	if p.Source != adoptMerged || !strings.Contains(p.Compose, "nginx:1.28") || !strings.Contains(p.Compose, "/srv/legacy/html") {
		t.Fatalf("preview %+v", p)
	}
	if len(p.Warnings) == 0 || p.Warnings[0].Code != "merged" {
		t.Fatalf("warnings %+v", p.Warnings)
	}
}

func TestAdoptPreviewReconstructs(t *testing.T) {
	// The project's folder does not exist on the host.
	e := b2sNewEnv(t, func(f *dockertest.FakeAPI) {
		b2sLegacy(f)
		f.MissingBindSources = []string{"/srv/legacy"}
	}, testSelfID, nil)
	p := b2sDecode[AdoptPreviewJSON](t, e.req("POST", "/api/hosts/local/external-stacks/legacy/adopt-preview"), 200)
	if p.Source != adoptReconstructed || !strings.Contains(p.Compose, "Reconstructed from running containers") ||
		!strings.Contains(p.Compose, "image: nginx:1.27") || !strings.Contains(p.Compose, "web:") || !strings.Contains(p.Compose, "db:") {
		t.Fatalf("preview %+v", p)
	}
	if !slices.Equal(p.Unreadable, []string{"/srv/legacy/compose.yaml"}) || p.Env != "" {
		t.Fatalf("unreadable %v env %q", p.Unreadable, p.Env)
	}
	noHelpersLeft(t, e.fake)

	// BoxShip outside a container: no helper, reconstruction.
	e2 := b2sNewEnv(t, b2sLegacy, "", nil)
	p = b2sDecode[AdoptPreviewJSON](t, e2.req("POST", "/api/hosts/local/external-stacks/legacy/adopt-preview"), 200)
	if p.Source != adoptReconstructed || !slices.ContainsFunc(p.Warnings, func(i b2sIssue) bool { return i.Code == "no-helper" }) {
		t.Fatalf("no helper %+v", p)
	}
}

func TestAdoptPreviewRefusesBadLabelPaths(t *testing.T) {
	for _, bad := range []string{"relative/compose.yaml", "/srv/../etc/compose.yaml", "/srv/legacy/./compose.yaml", "/"} {
		e := b2sNewEnv(t, func(f *dockertest.FakeAPI) {
			b2sLegacy(f)
			for _, id := range f.ContainerIDs() {
				if c, _ := f.Container(id); c.Labels[stacks.LabelProject] == "legacy" {
					c.Labels[stacks.LabelConfigFiles] = bad
				}
			}
		}, testSelfID, nil)
		p := b2sDecode[AdoptPreviewJSON](t, e.req("POST", "/api/hosts/local/external-stacks/legacy/adopt-preview"), 200)
		if p.Source != adoptReconstructed || !slices.Contains(p.Unreadable, bad) {
			t.Fatalf("%q: %+v", bad, p)
		}
	}
	// A working dir label with ".." is ignored (no rewrite base).
	e := b2sNewEnv(t, func(f *dockertest.FakeAPI) {
		b2sLegacy(f)
		for _, id := range f.ContainerIDs() {
			if c, _ := f.Container(id); c.Labels[stacks.LabelProject] == "legacy" {
				c.Labels[stacks.LabelWorkingDir] = "/srv/../legacy"
			}
		}
		f.HelperOutput = map[string][]byte{"read /srv/legacy/compose.yaml": b2sHelperFile(b2sLegacyCompose)}
	}, testSelfID, nil)
	p := b2sDecode[AdoptPreviewJSON](t, e.req("POST", "/api/hosts/local/external-stacks/legacy/adopt-preview"), 200)
	if p.Source != adoptReconstructed {
		t.Fatalf("%+v", p)
	}
}
