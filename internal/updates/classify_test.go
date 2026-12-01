package updates

import (
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

func b1D(c byte) string { return "sha256:" + strings.Repeat(string(c), 64) }

func TestNormalizeRef(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                          "docker.io/library/nginx:latest",
		"nginx:1.27":                     "docker.io/library/nginx:1.27",
		"library/nginx:1.27":             "docker.io/library/nginx:1.27",
		"docker.io/nginx:1.27":           "docker.io/library/nginx:1.27",
		"index.docker.io/library/nginx":  "docker.io/library/nginx:latest",
		"registry-1.docker.io/nginx:1":   "registry-1.docker.io/nginx:1",
		"registry.hub.docker.com/o/a:2":  "registry.hub.docker.com/o/a:2",
		"ghcr.io/o/a":                    "ghcr.io/o/a:latest",
		"GHCR.IO/o/a:1":                  "GHCR.IO/o/a:1",
		"localhost:5000/a/b:1":           "localhost:5000/a/b:1",
		"Registry.Example:5000/team/app": "Registry.Example:5000/team/app:latest",
		"  nginx:1  ":                    "docker.io/library/nginx:1",
	} {
		if got := NormalizeRef(in); got != want {
			t.Errorf("NormalizeRef(%q) = %q, want %q", in, got, want)
		}
	}
	if got := NormalizeRef(strings.Repeat("a", 300)); len(got) > 255 {
		t.Errorf("long ref not capped: %d", len(got))
	}
}

func TestClassify(t *testing.T) {
	id := b1D('1')
	tagID := b1D('2')
	meta := func(id string, digests ...string) docker.ImageMeta {
		return docker.ImageMeta{ID: id, RepoDigests: digests}
	}
	cases := []struct {
		name      string
		l         Local
		checkable bool
		reason    string
		registry  string
		path      string
		tag       string
		local     []string
	}{
		{"hub familiar", Local{Ref: "nginx", ImageID: id, Meta: meta(id, "nginx@"+b1D('a'))}, true, "", "docker.io", "library/nginx", "latest", []string{b1D('a')}},
		{"hub library", Local{Ref: "library/nginx:1.27", ImageID: id, Meta: meta(id, "docker.io/library/nginx@"+b1D('a'))}, true, "", "docker.io", "library/nginx", "1.27", []string{b1D('a')}},
		{"hub index", Local{Ref: "index.docker.io/library/nginx:1", ImageID: id, Meta: meta(id, "nginx@"+b1D('a'))}, true, "", "docker.io", "library/nginx", "1", []string{b1D('a')}},
		{"ghcr", Local{Ref: "ghcr.io/o/a:1", ImageID: id, Meta: meta(id, "ghcr.io/o/a@"+b1D('a'))}, true, "", "ghcr.io", "o/a", "1", []string{b1D('a')}},
		{"uppercase registry", Local{Ref: "GHCR.io/o/a:1", ImageID: id, Meta: meta(id, "ghcr.io/o/a@"+b1D('a'))}, true, "", "ghcr.io", "o/a", "1", []string{b1D('a')}},
		{"port registry", Local{Ref: "localhost:5000/a/b:1", ImageID: id, Meta: meta(id, "localhost:5000/a/b@"+b1D('a'))}, true, "", "localhost:5000", "a/b", "1", []string{b1D('a')}},
		{"containerd store", Local{Ref: "ghcr.io/o/a:1", ImageID: id, Meta: meta(id, "ghcr.io/o/a@"+b1D('a'), "ghcr.io/o/a@"+b1D('b'))}, true, "", "ghcr.io", "o/a", "1", []string{b1D('a'), b1D('b')}},
		{"multi repo", Local{Ref: "ghcr.io/o/a:1", ImageID: id, Meta: meta(id, "docker.io/o/a@"+b1D('c'), "ghcr.io/o/a@"+b1D('a'))}, true, "", "ghcr.io", "o/a", "1", []string{b1D('a')}},
		{"multi repo other only", Local{Ref: "ghcr.io/o/a:1", ImageID: id, Meta: meta(id, "docker.io/o/a@"+b1D('c'))}, false, ReasonLocal, "", "", "", nil},
		{"pinned", Local{Ref: "nginx@" + b1D('a'), ImageID: id, Meta: meta(id, "nginx@"+b1D('a'))}, false, ReasonPinned, "", "", "", nil},
		{"tag and digest", Local{Ref: "nginx:1@" + b1D('a'), ImageID: id, Meta: meta(id, "nginx@"+b1D('a'))}, false, ReasonPinned, "", "", "", nil},
		{"full id", Local{Ref: id, ImageID: id, Meta: meta(id)}, false, ReasonImageID, "", "", "", nil},
		{"bare 64 hex", Local{Ref: strings.Repeat("1", 64), ImageID: id, Meta: meta(id)}, false, ReasonImageID, "", "", "", nil},
		{"id prefix", Local{Ref: strings.Repeat("1", 12), ImageID: id, Meta: meta(id)}, false, ReasonImageID, "", "", "", nil},
		{"hex name, not the id", Local{Ref: "abcdefabcdef", ImageID: id, Meta: meta(id, "abcdefabcdef@"+b1D('a'))}, true, "", "docker.io", "library/abcdefabcdef", "latest", []string{b1D('a')}},
		{"built locally", Local{Ref: "myapp:dev", ImageID: id, Meta: meta(id)}, false, ReasonLocal, "", "", "", nil},
		{"localhost", Local{Ref: "localhost/app:1", ImageID: id, Meta: meta(id, "localhost/app@"+b1D('a'))}, false, ReasonLocal, "", "", "", nil},
		{"rollback tag", Local{Ref: "boxship-rollback:c.web", ImageID: id, Meta: meta(id, "boxship-rollback@"+b1D('a'))}, false, ReasonLocal, "", "", "", nil},
		{"unparseable", Local{Ref: "Bad Ref!", ImageID: id, Meta: meta(id)}, false, ReasonUnparseable, "", "", "", nil},
		{"uppercase repo", Local{Ref: "nginx/NGINX:1", ImageID: id, Meta: meta(id)}, false, ReasonUnparseable, "", "", "", nil},
		{"bidi", Local{Ref: "nginx‮:1", ImageID: id, Meta: meta(id)}, false, ReasonUnparseable, "", "", "", nil},
		{"meta of another image", Local{Ref: "nginx:1", ImageID: id, Meta: meta(tagID, "nginx@"+b1D('a'))}, false, ReasonLocal, "", "", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := Classify(tc.l)
			if p.Checkable != tc.checkable || p.Reason != tc.reason {
				t.Fatalf("checkable=%t reason=%q, want %t %q", p.Checkable, p.Reason, tc.checkable, tc.reason)
			}
			if !tc.checkable {
				return
			}
			if p.Registry != tc.registry || p.Path != tc.path || p.Tag != tc.tag || p.Repo != tc.registry+"/"+tc.path {
				t.Fatalf("plan %+v", p)
			}
			if strings.Join(p.Local, ",") != strings.Join(tc.local, ",") {
				t.Fatalf("local %v, want %v", p.Local, tc.local)
			}
		})
	}
}

func TestCompare(t *testing.T) {
	id, tagID := b1D('1'), b1D('2')
	base := Local{Ref: "nginx:1", ImageID: id, Meta: docker.ImageMeta{ID: id, RepoDigests: []string{"nginx@" + b1D('a')}}}
	p := Classify(base)
	if s, local := Compare(p, b1D('a')); s != StatusCurrent || local != b1D('a') {
		t.Fatalf("current: %s %s", s, local)
	}
	if s, local := Compare(p, b1D('b')); s != StatusAvailable || local != b1D('a') {
		t.Fatalf("available: %s %s", s, local)
	}
	// A newer image is already on the host: the tag points to it.
	pulled := base
	pulled.Tag = &docker.ImageMeta{ID: tagID, RepoDigests: []string{"docker.io/library/nginx@" + b1D('b')}}
	p = Classify(pulled)
	if s, _ := Compare(p, b1D('b')); s != StatusPulled {
		t.Fatalf("pulled: %s", s)
	}
	// The tag's image is not what the registry has now either.
	if s, _ := Compare(p, b1D('c')); s != StatusAvailable {
		t.Fatalf("newer than pulled: %s", s)
	}
	// The tag's image's digest of another repository does not count.
	other := base
	other.Tag = &docker.ImageMeta{ID: tagID, RepoDigests: []string{"ghcr.io/library/nginx@" + b1D('b')}}
	if s, _ := Compare(Classify(other), b1D('b')); s != StatusAvailable {
		t.Fatalf("other repo: %s", s)
	}
}

func FuzzClassify(f *testing.F) {
	for _, s := range []string{"nginx", "nginx@sha256:" + strings.Repeat("a", 64), "localhost:5000/a:1", "sha256:abc", "", "a/b/c:d", "\x00"} {
		f.Add(s, "ghcr.io/o/a@sha256:"+strings.Repeat("b", 64))
	}
	f.Fuzz(func(t *testing.T, ref, rd string) {
		id := b1D('1')
		p := Classify(Local{Ref: ref, ImageID: id, Meta: docker.ImageMeta{ID: id, RepoDigests: []string{rd}},
			Tag: &docker.ImageMeta{ID: b1D('2'), RepoDigests: []string{rd}}})
		if len(p.Ref) > 512 {
			t.Fatalf("key too long: %d", len(p.Ref))
		}
		if p.Checkable && (p.Repo == "" || p.Tag == "" || len(p.Local) == 0) {
			t.Fatalf("checkable plan incomplete: %+v", p)
		}
		_, _ = Compare(p, b1D('c'))
	})
}
