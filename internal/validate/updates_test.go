package validate

import (
	"regexp"
	"strings"
	"testing"
)

const testDigest = "sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestDigestAndFullImageID(t *testing.T) {
	for _, f := range []struct {
		name string
		fn   func(string) bool
	}{{"Digest", Digest}, {"FullImageID", FullImageID}} {
		if !f.fn(testDigest) {
			t.Errorf("%s(%q) = false", f.name, testDigest)
		}
		for _, s := range []string{
			"", strings.ToUpper(testDigest), "SHA256:" + testDigest[7:], testDigest[:len(testDigest)-1],
			testDigest + "0", "sha512:" + testDigest[7:] + testDigest[7:], testDigest[7:], "sha256:" + testDigest[7:19],
			testDigest + "\n", " " + testDigest,
		} {
			if f.fn(s) {
				t.Errorf("%s(%q) = true", f.name, s)
			}
		}
	}
}

func TestJobID(t *testing.T) {
	if !JobID("0123456789abcdef") {
		t.Fatal("valid job id refused")
	}
	for _, s := range []string{"", "0123456789abcde", "0123456789abcdef0", "0123456789ABCDEF", "0123456789abcdeg", "../../../etc/pas"} {
		if JobID(s) {
			t.Errorf("JobID(%q) = true", s)
		}
	}
}

func TestUpdateRef(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                     "docker.io/library/nginx:latest",
		"nginx:1.27":                "docker.io/library/nginx:1.27",
		"library/nginx:1":           "docker.io/library/nginx:1",
		"ghcr.io/o/a:latest":        "ghcr.io/o/a:latest",
		"localhost:5000/a/b:1":      "localhost:5000/a/b:1",
		"lscr.io/linuxserver/x:3.2": "lscr.io/linuxserver/x:3.2",
	} {
		ref, err := UpdateRef(in)
		if err != nil {
			t.Errorf("UpdateRef(%q): %v", in, err)
			continue
		}
		if ref.String() != want {
			t.Errorf("UpdateRef(%q) = %s, want %s", in, ref, want)
		}
	}
	for _, in := range []string{
		"", "nginx@" + testDigest, "nginx:1@" + testDigest, testDigest, testDigest[7:],
		"nginx:1‮", "nginx\x00:1", "nginx:\t1", "UPPER/case:1", "a/" + strings.Repeat("b", 260) + ":1",
		"nginx:1 ", "-bad:1",
	} {
		if ref, err := UpdateRef(in); err == nil {
			t.Errorf("UpdateRef(%q) accepted as %v", in, ref)
		}
	}
}

var reRollbackTag = regexp.MustCompile(`^boxship-rollback:[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

func TestRollbackTag(t *testing.T) {
	for _, c := range []struct{ kind, target, service, want string }{
		{"container", "web", "", "boxship-rollback:c.web"},
		{"container", "/web", "", "boxship-rollback:c.web"},
		{"stack", "blog", "db", "boxship-rollback:s.blog.db"},
		{"server", "boxship", "", "boxship-rollback:server"},
		{"agent", "boxship", "", "boxship-rollback:agent"},
	} {
		if got := RollbackTag(c.kind, c.target, c.service); got != c.want {
			t.Errorf("RollbackTag(%q, %q, %q) = %q, want %q", c.kind, c.target, c.service, got, c.want)
		}
	}
	long := strings.Repeat("a", 128)
	a := RollbackTag("container", long, "")
	b := RollbackTag("container", long, "")
	c := RollbackTag("container", long[:127]+"b", "")
	if a != b {
		t.Fatalf("not deterministic: %q %q", a, b)
	}
	if a == c {
		t.Fatalf("long names collide: %q", a)
	}
	if !strings.HasPrefix(a, "boxship-rollback:h.c."+strings.Repeat("a", 98)+".") {
		t.Fatalf("long tag %q", a)
	}
	// Every result is a valid tag, whatever the input.
	for _, in := range [][3]string{
		{"container", long, ""}, {"stack", strings.Repeat("s", 63), strings.Repeat("v", 128)},
		{"container", "bad name/with:chars", ""}, {"stack", "", ""}, {"weird", "x", "y"},
		{"container", "‮x", ""}, {"container", "", ""},
	} {
		got := RollbackTag(in[0], in[1], in[2])
		if !reRollbackTag.MatchString(got) {
			t.Errorf("RollbackTag%v = %q is not a valid tag", in, got)
		}
		if _, err := TagRef(got); err != nil {
			t.Errorf("RollbackTag%v = %q: %v", in, got, err)
		}
	}
}

func TestVersionLabel(t *testing.T) {
	for _, s := range []string{"1.0.0", "0.6.12", "1.0.0-rc.1", "10.20.30-beta-2", "1.2.3-" + strings.Repeat("a", 32)} {
		if v, ok := VersionLabel(s); !ok || v != s {
			t.Errorf("VersionLabel(%q) = %q %v", s, v, ok)
		}
	}
	for _, s := range []string{"", "v1.0.0", "dev", "1.0", "1.0.0.0", "1.0.0-", "1.0.0+build", "1.0.0-" + strings.Repeat("a", 33),
		"01.0.0x", " 1.0.0", "1.0.0\n", "1.0.0-rc_1"} {
		if v, ok := VersionLabel(s); ok || v != "unknown" {
			t.Errorf("VersionLabel(%q) = %q %v", s, v, ok)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	ordered := []string{
		"0.1.0", "0.9.9", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta",
		"1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.2.0", "1.10.0", "2.0.0",
	}
	for i := range ordered {
		for j := range ordered {
			got, ok := CompareVersions(ordered[i], ordered[j])
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if !ok || got != want {
				t.Errorf("CompareVersions(%s, %s) = %d %v, want %d", ordered[i], ordered[j], got, ok, want)
			}
		}
	}
	for _, p := range [][2]string{{"dev", "1.0.0"}, {"1.0.0", "v1.0.1"}, {"", ""}, {"1.0", "1.0.0"}} {
		if _, ok := CompareVersions(p[0], p[1]); ok {
			t.Errorf("CompareVersions(%q, %q) ok", p[0], p[1])
		}
	}
}

func TestComposeServiceName(t *testing.T) {
	for _, s := range []string{"web", "db-1", "app_2", "A.b"} {
		if !ComposeServiceName(s) {
			t.Errorf("ComposeServiceName(%q) = false", s)
		}
	}
	for _, s := range []string{"", "-x", ".x", "a b", "a/b", strings.Repeat("a", 129), "é"} {
		if ComposeServiceName(s) {
			t.Errorf("ComposeServiceName(%q) = true", s)
		}
	}
}

// A name whose direct tag equals another target's hashed tag can't collide:
// hashed tags carry their own "h." prefix.
func TestRollbackTagHashedFormCannotBeForged(t *testing.T) {
	long := strings.Repeat("a", 200)
	hashed := RollbackTag("container", long, "")
	if !strings.HasPrefix(hashed, RollbackRepo+":h.") {
		t.Fatalf("hashed tag %q lacks the h. prefix", hashed)
	}
	// The part after "c." that would give the same string directly.
	part := strings.TrimPrefix(hashed, RollbackRepo+":")
	forged := RollbackTag("container", strings.TrimPrefix(part, "c."), "")
	if forged == hashed {
		t.Fatalf("a crafted name reproduces the hashed tag %q", hashed)
	}
	for _, kind := range []string{"container", "stack", "server", "agent"} {
		if tag := RollbackTag(kind, "web", "app"); strings.HasPrefix(tag, RollbackRepo+":h.") {
			t.Fatalf("direct %s tag %q starts with h.", kind, tag)
		}
	}
}
