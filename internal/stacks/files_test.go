package stacks

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func b1ReadFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func b1Names(t *testing.T, p string) []string {
	t.Helper()
	es, err := os.ReadDir(p)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func TestFilesWriteAndOverwrite(t *testing.T) {
	d := dir{path: t.TempDir()}
	if err := d.write("web", "services: {}\n", "A=1\n"); err != nil {
		t.Fatal(err)
	}
	if err := d.write("web", "services:\n  a: {image: x}\n", "A=2\n"); err != nil {
		t.Fatal(err)
	}
	sd := filepath.Join(d.path, "web")
	if got := b1ReadFile(t, filepath.Join(sd, ComposeFile)); got != "services:\n  a: {image: x}\n" {
		t.Errorf("compose %q", got)
	}
	if got := b1ReadFile(t, filepath.Join(sd, EnvFile)); got != "A=2\n" {
		t.Errorf("env %q", got)
	}
	for _, f := range []string{ComposeFile, EnvFile} {
		fi, _ := os.Stat(filepath.Join(sd, f))
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", f, fi.Mode())
		}
	}
	fi, _ := os.Stat(sd)
	if fi.Mode().Perm()&0o007 != 0 {
		t.Errorf("stack dir mode %v", fi.Mode())
	}
	if names := b1Names(t, sd); !slices.Equal(names, []string{EnvFile, ComposeFile}) {
		t.Errorf("left files %v", names)
	}
}

func TestFilesSymlinkReplacedNotFollowed(t *testing.T) {
	d := dir{path: t.TempDir()}
	outside := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(outside, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	sd := filepath.Join(d.path, "web")
	if err := os.Mkdir(sd, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{ComposeFile, EnvFile} {
		if err := os.Symlink(outside, filepath.Join(sd, f)); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.write("web", "new compose", "new env"); err != nil {
		t.Fatal(err)
	}
	if got := b1ReadFile(t, outside); got != "original" {
		t.Fatalf("symlink target changed: %q", got)
	}
	fi, err := os.Lstat(filepath.Join(sd, ComposeFile))
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || b1ReadFile(t, filepath.Join(sd, ComposeFile)) != "new compose" {
		t.Fatalf("compose.yaml not replaced: %v %v", fi, err)
	}
	// Removal removes the link, not its target.
	if err := os.Symlink(outside, filepath.Join(sd, EnvFile+"x")); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(sd, EnvFile))
	_ = os.Symlink(outside, filepath.Join(sd, EnvFile))
	if _, err := d.remove("web"); err != nil {
		t.Fatal(err)
	}
	if b1ReadFile(t, outside) != "original" {
		t.Fatal("target removed or changed")
	}
}

func TestFilesSymlinkedStackDirRefused(t *testing.T) {
	d := dir{path: t.TempDir()}
	target := t.TempDir()
	if err := os.Symlink("/", filepath.Join(d.path, "evil")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(d.path, "evil2")); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"evil", "evil2"} {
		if err := d.write(n, "x", "y"); err == nil {
			t.Errorf("%s: write through a symlinked stack folder", n)
		}
		if _, err := d.remove(n); err == nil {
			t.Errorf("%s: remove through a symlinked stack folder", n)
		}
	}
	if names := b1Names(t, target); len(names) != 0 {
		t.Fatalf("wrote into the link target: %v", names)
	}
}

func TestFilesBadNamesRefused(t *testing.T) {
	d := dir{path: t.TempDir()}
	for _, n := range []string{"", "..", "../x", "a/b", "Web", ".hidden", "/abs", strings.Repeat("a", 64)} {
		if err := d.write(n, "x", "y"); !errors.Is(err, errBadName) {
			t.Errorf("write %q: %v", n, err)
		}
		if _, err := d.remove(n); !errors.Is(err, errBadName) {
			t.Errorf("remove %q: %v", n, err)
		}
	}
}

func TestFilesRemoveKeepsData(t *testing.T) {
	d := dir{path: t.TempDir()}
	if err := d.write("db", "c", "e"); err != nil {
		t.Fatal(err)
	}
	sd := filepath.Join(d.path, "db")
	if err := os.Mkdir(filepath.Join(sd, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(sd, tmpPrefix+"compose.yaml-dead"), nil, 0o600)
	kept, err := d.remove("db")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(kept, []string{filepath.Join(sd, "data")}) {
		t.Fatalf("kept %v", kept)
	}
	if names := b1Names(t, sd); !slices.Equal(names, []string{"data"}) {
		t.Fatalf("left %v", names)
	}
}

func TestFilesRemoveEmptyDirAndMissing(t *testing.T) {
	d := dir{path: t.TempDir()}
	if err := d.write("web", "c", "e"); err != nil {
		t.Fatal(err)
	}
	kept, err := d.remove("web")
	if err != nil || kept != nil {
		t.Fatalf("kept %v err %v", kept, err)
	}
	if _, err := os.Stat(filepath.Join(d.path, "web")); !os.IsNotExist(err) {
		t.Fatal("empty stack folder not removed")
	}
	if kept, err := d.remove("never"); err != nil || kept != nil {
		t.Fatalf("missing stack: %v %v", kept, err)
	}
}

func TestFilesNoTempLeftOnWriteError(t *testing.T) {
	boom := errors.New("disk full")
	for _, failOn := range []string{ComposeFile, EnvFile} {
		d := dir{path: t.TempDir(), failWrite: func(f string) error {
			if f == failOn {
				return boom
			}
			return nil
		}}
		if err := d.write("web", "c", "e"); !errors.Is(err, boom) {
			t.Fatalf("%s: err %v", failOn, err)
		}
		for _, n := range b1Names(t, filepath.Join(d.path, "web")) {
			if strings.HasPrefix(n, tmpPrefix) {
				t.Errorf("%s: temp file left: %s", failOn, n)
			}
		}
	}
}

func TestFilesMissingStacksDir(t *testing.T) {
	d := dir{path: filepath.Join(t.TempDir(), "nope")}
	if err := d.write("web", "c", "e"); err == nil {
		t.Fatal("wrote without a stacks folder")
	}
	if _, err := os.Stat(d.path); !os.IsNotExist(err) {
		t.Fatal("stacks folder created")
	}
}
