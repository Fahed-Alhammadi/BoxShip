package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// volumeTree builds a temp dir standing in for the mounted volume, next to
// a sibling "outside" dir the helper must never reach.
func volumeTree(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "v")
	outside = filepath.Join(base, "outside")
	for _, d := range []string{root, outside, filepath.Join(root, "sub"), filepath.Join(root, "Adir")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "b.txt"), "hello")
	write(filepath.Join(root, "a.txt"), "")
	write(filepath.Join(root, "sub", "inner.txt"), "inner")
	write(filepath.Join(outside, "secret"), "secret")
	return root, outside
}

func helper(t *testing.T, root string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = runVolumeHelper(args, root, &out, &errb)
	return code, out.String(), errb.String()
}

func listing(t *testing.T, s string) helperListing {
	t.Helper()
	var l helperListing
	if err := json.Unmarshal([]byte(s), &l); err != nil {
		t.Fatalf("listing %q: %v", s, err)
	}
	return l
}

func TestHelperListSortsAndTypes(t *testing.T) {
	root, _ := volumeTree(t)
	if err := os.Symlink("b.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	code, out, errs := helper(t, root, "list", "", "0")
	if code != 0 {
		t.Fatalf("code %d stderr %q", code, errs)
	}
	l := listing(t, out)
	var got []string
	for _, e := range l.Entries {
		got = append(got, e.Name+":"+e.Type)
	}
	want := "Adir:dir sub:dir a.txt:file b.txt:file link:symlink"
	if strings.Join(got, " ") != want {
		t.Fatalf("entries %v, want %s", got, want)
	}
	for _, e := range l.Entries {
		if e.Name == "b.txt" && (e.Size != 5 || e.Mode != "-rw-r--r--" || e.ModTime.IsZero()) {
			t.Errorf("b.txt %+v", e)
		}
		if e.Name == "link" && e.Target != "b.txt" {
			t.Errorf("link target %q", e.Target)
		}
	}
	if l.Truncated {
		t.Error("truncated")
	}
	code, out, _ = helper(t, root, "list", "sub", "0")
	if code != 0 || len(listing(t, out).Entries) != 1 {
		t.Fatalf("sub: %d %s", code, out)
	}
}

func TestHelperListTruncates(t *testing.T) {
	root := t.TempDir()
	for i := range helperMaxEntries + 3 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%05d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	code, out, _ := helper(t, root, "list", "", "0")
	l := listing(t, out)
	if code != 0 || !l.Truncated || len(l.Entries) != helperMaxEntries {
		t.Fatalf("code %d truncated %t entries %d", code, l.Truncated, len(l.Entries))
	}
}

func TestHelperListSizeBudget(t *testing.T) {
	root := t.TempDir()
	target := strings.Repeat("a", 1000) // ~1.1 KB of JSON per entry, 5000 entries > 4 MiB
	for i := range helperMaxEntries {
		if err := os.Symlink(target, filepath.Join(root, fmt.Sprintf("l%05d", i))); err != nil {
			t.Fatal(err)
		}
	}
	code, out, _ := helper(t, root, "list", "", "0")
	l := listing(t, out)
	if code != 0 || !l.Truncated || len(l.Entries) == 0 || len(l.Entries) >= helperMaxEntries {
		t.Fatalf("code %d truncated %t entries %d", code, l.Truncated, len(l.Entries))
	}
	if len(out) > helperMaxListingBytes+1024 {
		t.Fatalf("listing is %d bytes", len(out))
	}
}

func TestHelperLongSymlinkTargetCut(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("x/", 1000) // 2000 bytes; Linux allows it, macOS does not
	if got := cutTarget(long); got != long[:helperMaxTarget]+"…" {
		t.Fatalf("cutTarget: %d bytes", len(got))
	}
	if got := cutTarget("short"); got != "short" {
		t.Fatalf("cutTarget(short) = %q", got)
	}
	if err := os.Symlink(long, filepath.Join(root, "l")); err != nil {
		t.Skip("this file system refuses 2000-byte symlink targets (CI on Linux runs it)")
	}
	code, out, _ := helper(t, root, "list", "", "0")
	e := listing(t, out).Entries[0]
	if code != 0 || e.Target != long[:helperMaxTarget]+"…" {
		t.Fatalf("code %d target %d bytes", code, len(e.Target))
	}
}

func TestHelperListMarksNonUTF8Names(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "bad\xffname"), nil, 0o644); err != nil {
		t.Skip("this file system refuses non-UTF-8 names (CI on Linux runs it)")
	}
	if err := os.WriteFile(filepath.Join(root, "good"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := helper(t, root, "list", "", "0")
	got := map[string]bool{}
	for _, e := range listing(t, out).Entries {
		got[e.Name] = e.UnreadableName
	}
	if code != 0 || !got["bad�name"] || got["good"] {
		t.Fatalf("code %d entries %v", code, got)
	}
}

func TestHelperListNotADirectory(t *testing.T) {
	root, _ := volumeTree(t)
	if code, out, _ := helper(t, root, "list", "b.txt", "0"); code != helperExitWrongTyp || out != "" {
		t.Fatalf("code %d out %q", code, out)
	}
	if code, _, _ := helper(t, root, "list", "missing", "0"); code != helperExitNotFound {
		t.Fatalf("code %d", code)
	}
}

func TestHelperReadFile(t *testing.T) {
	root, _ := volumeTree(t)
	code, out, errs := helper(t, root, "read", "sub/inner.txt", "100")
	if code != 0 || out != "{\"size\":5}\ninner" {
		t.Fatalf("code %d out %q stderr %q", code, out, errs)
	}
	code, out, _ = helper(t, root, "read", "a.txt", "100")
	if code != 0 || out != "{\"size\":0}\n" {
		t.Fatalf("empty file: code %d out %q", code, out)
	}
}

func TestHelperReadTooLargeExit3(t *testing.T) {
	root, _ := volumeTree(t)
	code, out, _ := helper(t, root, "read", "b.txt", "4")
	if code != helperExitTooLarge || out != "" {
		t.Fatalf("code %d out %q", code, out)
	}
	if code, _, _ := helper(t, root, "read", "b.txt", "5"); code != 0 {
		t.Fatalf("exact size: code %d", code)
	}
}

func TestHelperSymlinkEscapeRefused(t *testing.T) {
	root, outside := volumeTree(t)
	links := map[string]string{
		"abs":     "/etc/passwd",
		"rel":     "../outside/secret",
		"absdir":  outside,
		"reldir":  "../outside",
		"inlink":  "b.txt",
		"loopdir": ".",
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	code, out, _ := helper(t, root, "list", "", "0")
	if code != 0 {
		t.Fatalf("list code %d", code)
	}
	targets := map[string]string{}
	for _, e := range listing(t, out).Entries {
		if e.Type == "symlink" {
			targets[e.Name] = e.Target
		}
	}
	for name, target := range links {
		if targets[name] != target {
			t.Errorf("link %s target %q, want %q", name, targets[name], target)
		}
		// read never follows a link, even one inside the volume
		if code, out, _ := helper(t, root, "read", name, "100000"); code == 0 || strings.Contains(out, "secret") || strings.Contains(out, "root:") {
			t.Errorf("read %s: code %d out %q", name, code, out)
		}
	}
	// Listing through a link that leaves the volume fails; os.OpenRoot
	// refuses the escape.
	for _, p := range []string{"absdir", "reldir", "reldir/secret", "absdir/secret"} {
		code, out, _ := helper(t, root, "list", p, "0")
		if code == 0 || strings.Contains(out, "secret") {
			t.Errorf("list %s: code %d out %q", p, code, out)
		}
		if code, out, _ := helper(t, root, "read", p, "100"); code == 0 || strings.Contains(out, "secret") {
			t.Errorf("read %s: code %d out %q", p, code, out)
		}
	}
}

func TestHelperDotDotRefused(t *testing.T) {
	root, _ := volumeTree(t)
	for _, p := range []string{"..", "../outside", "../outside/secret", "sub/../../outside/secret", "/etc/passwd", "sub/", "./b.txt", "a//b", "x\x00y"} {
		for _, op := range []string{"list", "read"} {
			code, out, _ := helper(t, root, op, p, "100")
			if code != helperExitUsage || out != "" {
				t.Errorf("%s %q: code %d out %q", op, p, code, out)
			}
		}
	}
}

func TestHelperReadDirIs400Exit(t *testing.T) {
	root, _ := volumeTree(t)
	for _, p := range []string{"sub", ""} {
		if code, out, _ := helper(t, root, "read", p, "100"); code != helperExitWrongTyp || out != "" {
			t.Errorf("read %q: code %d out %q", p, code, out)
		}
	}
	if code, _, _ := helper(t, root, "read", "missing", "100"); code != helperExitNotFound {
		t.Errorf("missing: code %d", code)
	}
}

func TestHelperUsage(t *testing.T) {
	root, _ := volumeTree(t)
	for _, args := range [][]string{nil, {"list"}, {"list", ""}, {"delete", "b.txt", "0"}, {"read", "b.txt", "-1"}, {"read", "b.txt", "x"}} {
		if code, _, _ := helper(t, root, args...); code != helperExitUsage {
			t.Errorf("%v: code %d", args, code)
		}
	}
}

func TestRunVolumeHelperHidden(t *testing.T) {
	var out, errb bytes.Buffer
	run([]string{"nope"}, &out, &errb)
	if strings.Contains(errb.String(), "volume-helper") {
		t.Fatalf("usage mentions the helper: %q", errb.String())
	}
	// Dispatches (to /v, which does not exist here).
	if code := run([]string{"volume-helper", "list", "", "0"}, &out, &errb); code == 2 {
		t.Fatalf("not dispatched: %q", errb.String())
	}
}

func TestStartupRemovesLeftoverHelpers(t *testing.T) {
	f := &dockertest.FakeAPI{}
	keep := f.AddContainer(dockertest.Container{Name: "web", Labels: map[string]string{"app": "web"}})
	gone := f.AddContainer(dockertest.Container{Name: "boxship-helper-abc", State: "exited",
		Labels: map[string]string{docker.HelperLabel: docker.HelperLabelValue}})
	started := time.Now()
	inUse := f.AddContainer(dockertest.Container{Name: "boxship-helper-new", Created: started.Add(time.Second),
		Labels: map[string]string{docker.HelperLabel: docker.HelperLabelValue}})
	removeLeftoverHelpers(context.Background(), f, slog.New(slog.NewTextHandler(io.Discard, nil)), started)
	if _, ok := f.Container(keep); !ok {
		t.Fatal("unrelated container removed")
	}
	if _, ok := f.Container(inUse); !ok {
		t.Fatal("helper created after the start removed")
	}
	if _, ok := f.Container(gone); ok {
		t.Fatal("leftover helper kept")
	}
}

func TestHelperStatfs(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"0", "1"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := helper(t, root, "statfs", "/v/0", "/v/1")
	if code != helperExitOK || errOut != "" {
		t.Fatalf("code %d stderr %q", code, errOut)
	}
	var got []statfsAnswer
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil || len(got) != 2 {
		t.Fatalf("output %q: %v", out, err)
	}
	for _, a := range got {
		if a.Total == 0 || a.Free > a.Total || a.Avail > a.Total {
			t.Fatalf("sizes %+v", a)
		}
	}

	// Only /v/<digit> paths, 1 to MaxStatfsPaths of them.
	for _, args := range [][]string{
		{"statfs"},
		{"statfs", "/etc"},
		{"statfs", "/v"},
		{"statfs", "/v/"},
		{"statfs", "/v/10"},
		{"statfs", "/v/a"},
		{"statfs", "/v/0/.."},
		{"statfs", "/v/../0"},
		{"statfs", "v/0"},
		{"statfs", "/v/0", "/v/1", "/v/0", "/v/1", "/v/0"},
	} {
		code, out, _ := helper(t, root, args...)
		if code != helperExitUsage || out != "" {
			t.Errorf("%v: code %d out %q", args, code, out)
		}
	}
	if code, out, _ := helper(t, root, "statfs", "/v/7"); code != helperExitNotFound || out != "" {
		t.Errorf("missing mount: code %d out %q", code, out)
	}

	// The path handed to statfs is inside root.
	var seen []string
	old := fsStat
	fsStat = func(p string) (uint64, uint64, uint64, error) { seen = append(seen, p); return 10, 4, 3, nil }
	defer func() { fsStat = old }()
	code, out, _ = helper(t, "/v", "statfs", "/v/0", "/v/3")
	if code != helperExitOK || strings.TrimSpace(out) != `[{"total":10,"free":4,"avail":3},{"total":10,"free":4,"avail":3}]` ||
		fmt.Sprint(seen) != "[/v/0 /v/3]" {
		t.Fatalf("code %d out %q seen %v", code, out, seen)
	}
	// The server parses exactly this output.
	image := "sha256:" + strings.Repeat("1", 64)
	f := &dockertest.FakeAPI{}
	f.AddImage(dockertest.Image{ID: image})
	f.AddContainer(dockertest.Container{Name: "boxship", ImageID: image})
	f.HelperOutput = map[string][]byte{"statfs /v/0": []byte(out)}
	parsed, err := docker.RunStatfsHelper(context.Background(), f, image, []string{"/var/lib/docker", "/"})
	if err != nil || len(parsed) != 2 || parsed[0].Used != 6 || parsed[0].Total != 10 {
		t.Fatalf("parsed %+v %v", parsed, err)
	}
}
