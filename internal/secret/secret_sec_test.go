package secret

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Many processes (here goroutines) starting at once on an empty data
// directory all end up with the one key that won, and no temporary file
// is left behind.
func TestLoadConcurrentFirstStartAgreesOnOneKey(t *testing.T) {
	for round := 0; round < 20; round++ {
		dir := t.TempDir()
		const n = 16
		boxes := make([]*Box, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				boxes[i], errs[i] = Load(dir)
			}()
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("round %d, load %d: %v", round, i, err)
			}
		}
		sealed := boxes[0].Seal([]byte("x"), nil)
		for i, b := range boxes {
			if got, err := b.Open(sealed, nil); err != nil || string(got) != "x" {
				t.Fatalf("round %d: box %d has another key (%v)", round, i, err)
			}
		}
		assertOnlyKeyFile(t, dir)
	}
}

// A crash while writing a new key leaves only a temporary file (possibly
// short or empty). It is never taken for the key, and the next start
// creates a proper one.
func TestLoadIgnoresLeftoverTempFile(t *testing.T) {
	for _, leftover := range [][]byte{nil, {1, 2, 3}, bytes.Repeat([]byte{9}, keySize)} {
		dir := t.TempDir()
		stray := filepath.Join(dir, tempPrefix+"123456")
		if err := os.WriteFile(stray, leftover, 0o600); err != nil {
			t.Fatal(err)
		}
		b, err := Load(dir)
		if err != nil {
			t.Fatalf("leftover %d bytes: %v", len(leftover), err)
		}
		key, err := os.ReadFile(filepath.Join(dir, KeyFile))
		if err != nil || len(key) != keySize {
			t.Fatalf("key file %d bytes, %v", len(key), err)
		}
		if bytes.Equal(key, leftover) {
			t.Fatal("the leftover temporary file became the key")
		}
		// The loaded box uses the key on disk.
		disk, _ := New(key)
		if got, err := disk.Open(b.Seal([]byte("y"), nil), nil); err != nil || string(got) != "y" {
			t.Fatalf("loaded key differs from the file: %v", err)
		}
		// The stray file is someone else's (or a dead process's): untouched.
		if _, err := os.Stat(stray); err != nil {
			t.Fatalf("stray temp file: %v", err)
		}
	}
}

// A failed create leaves no temporary file behind.
func TestCreateKeyFailureLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	// The key path is a directory: Link fails with EEXIST, and reading it
	// is refused as not a 32-byte file.
	if err := os.Mkdir(filepath.Join(dir, KeyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := createKey(filepath.Join(dir, KeyFile)); err == nil {
		t.Fatal("a directory accepted as the key")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			t.Fatalf("temporary file left: %s", e.Name())
		}
	}
}

func assertOnlyKeyFile(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != KeyFile {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("directory holds %v, want only %s", names, KeyFile)
	}
	fi, err := os.Stat(filepath.Join(dir, KeyFile))
	if err != nil || fi.Mode().Perm() != 0o600 || fi.Size() != keySize {
		t.Fatalf("key file %v %v", fi, err)
	}
}
