package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/metrics"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// The hidden "volume-helper" subcommand runs inside the short-lived helper
// container the server starts to browse a volume (internal/docker/helper.go):
//
//	boxship volume-helper list <relpath> <ignored>
//	boxship volume-helper read <relpath> <maxBytes>
//	boxship volume-helper statfs /v/0 [/v/1 …]   (disk helper, see helperStatfs)
//
// The volume is mounted read-only at /v. Every access goes through
// os.OpenRoot("/v"), so neither ".." nor a symbolic link can reach a file
// outside the volume, even if the server's own path check had a bug.
// Symbolic links are listed with their target text and never followed by
// read.
//
// Output: list writes one JSON document; read writes the line
// {"size":N}\n and then exactly N bytes of the file. Errors go to stderr
// with one of the exit codes below, and nothing is written to stdout.
const (
	helperExitOK       = 0
	helperExitIO       = 1 // unexpected I/O error
	helperExitUsage    = 2 // bad arguments or path
	helperExitTooLarge = 3 // file larger than maxBytes
	helperExitNotFound = 4 // path does not exist
	helperExitWrongTyp = 5 // not a directory (list) / not a regular file (read)
)

// Listing limits: at most 5000 entries (plan) and about 4 MiB of JSON
// (5000 long symlink targets would otherwise make ~100 MB); a symlink
// target is cut at 1 KiB.
const (
	helperMaxEntries      = 5000
	helperMaxListingBytes = 4 << 20
	helperMaxTarget       = 1 << 10
)

type helperEntry struct {
	Name    string    `json:"name"`
	Type    string    `json:"type"` // file, dir, symlink, other
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"modTime"`
	Target  string    `json:"target,omitempty"`
	// UnreadableName: the name is not valid UTF-8. JSON can only carry it
	// with replacement characters, so it cannot be opened by name.
	UnreadableName bool `json:"unreadableName,omitempty"`
}

type helperListing struct {
	Entries   []helperEntry `json:"entries"`
	Truncated bool          `json:"truncated"`
}

// runVolumeHelper runs the helper on root ("/v" in the container, a temp
// dir in tests) and returns the exit code.
func runVolumeHelper(args []string, root string, stdout, stderr io.Writer) int {
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stderr, format+"\n", a...)
		return code
	}
	if len(args) > 0 && args[0] == "statfs" {
		return helperStatfs(args[1:], root, stdout, fail)
	}
	if len(args) != 3 {
		return fail(helperExitUsage, "usage: volume-helper list|read <path> <maxBytes>")
	}
	op, rel := args[0], args[1]
	if !validate.BrowsePath(rel) {
		return fail(helperExitUsage, "invalid path")
	}
	name := rel
	if name == "" {
		name = "."
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return fail(helperExitIO, "open volume: %v", err)
	}
	defer r.Close()

	switch op {
	case "list":
		return helperList(r, name, stdout, fail)
	case "read":
		if rel == "" {
			return fail(helperExitWrongTyp, "not a regular file")
		}
		max, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil || max < 0 {
			return fail(helperExitUsage, "invalid size limit")
		}
		return helperRead(r, name, max, stdout, fail)
	}
	return fail(helperExitUsage, "unknown operation %q", op)
}

type failFunc func(code int, format string, a ...any) int

// statfsAnswer is one entry of `volume-helper statfs` (bytes).
type statfsAnswer struct {
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	Avail uint64 `json:"avail"`
}

// fsStat is metrics.FSStat; tests replace it.
var fsStat = metrics.FSStat

// helperStatfs is `volume-helper statfs /v/0 [/v/1 …]` (Milestone 5 disk
// helper, internal/docker/helper_statfs.go): it prints
// [{"total":…,"free":…,"avail":…}, …] for the file systems mounted at the
// given paths. Only /v/0 … /v/9 are accepted (at most
// docker.MaxStatfsPaths), so the helper cannot be pointed anywhere else;
// root is where /v is ("/v" in the container).
func helperStatfs(paths []string, root string, stdout io.Writer, fail failFunc) int {
	if len(paths) == 0 || len(paths) > docker.MaxStatfsPaths {
		return fail(helperExitUsage, "usage: volume-helper statfs /v/0 [/v/1 …]")
	}
	out := make([]statfsAnswer, 0, len(paths))
	for _, p := range paths {
		rest, ok := strings.CutPrefix(p, docker.HelperMountPoint+"/")
		if !ok || len(rest) != 1 || rest[0] < '0' || rest[0] > '9' {
			return fail(helperExitUsage, "invalid path")
		}
		total, free, avail, err := fsStat(filepath.Join(root, rest))
		if err != nil {
			return statFail(err, fail)
		}
		out = append(out, statfsAnswer{Total: total, Free: free, Avail: avail})
	}
	if err := json.NewEncoder(stdout).Encode(out); err != nil {
		return fail(helperExitIO, "write: %v", err)
	}
	return helperExitOK
}

func statFail(err error, fail failFunc) int {
	if errors.Is(err, fs.ErrNotExist) {
		return fail(helperExitNotFound, "path not found")
	}
	return fail(helperExitIO, "%v", err)
}

func helperList(r *os.Root, name string, stdout io.Writer, fail failFunc) int {
	fi, err := r.Lstat(name)
	if err != nil {
		return statFail(err, fail)
	}
	if !fi.IsDir() {
		return fail(helperExitWrongTyp, "not a directory")
	}
	d, err := r.Open(name)
	if err != nil {
		return statFail(err, fail)
	}
	defer d.Close()

	out := helperListing{Entries: []helperEntry{}}
	size := 0 // encoded size of the entries so far
	for {
		batch, err := d.ReadDir(512)
		for _, de := range batch {
			if len(out.Entries) == helperMaxEntries {
				out.Truncated = true
				break
			}
			e := helperEntryOf(r, path.Join(name, de.Name()), de.Name())
			b, merr := json.Marshal(e)
			if merr != nil || size+len(b)+1 > helperMaxListingBytes {
				out.Truncated = true
				break
			}
			size += len(b) + 1
			out.Entries = append(out.Entries, e)
		}
		if out.Truncated || errors.Is(err, io.EOF) || len(batch) == 0 {
			break
		}
		if err != nil {
			return fail(helperExitIO, "read directory: %v", err)
		}
	}
	slices.SortFunc(out.Entries, func(a, b helperEntry) int {
		ad, bd := a.Type == "dir", b.Type == "dir"
		if ad != bd {
			if ad {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
	if err := json.NewEncoder(stdout).Encode(out); err != nil {
		return fail(helperExitIO, "write: %v", err)
	}
	return helperExitOK
}

// cutTarget shortens a symlink target to helperMaxTarget bytes.
func cutTarget(t string) string {
	if len(t) > helperMaxTarget {
		return t[:helperMaxTarget] + "…"
	}
	return t
}

// helperEntryOf describes one directory entry without following links.
func helperEntryOf(r *os.Root, full, name string) helperEntry {
	e := helperEntry{Name: name, Type: "other", UnreadableName: !utf8.ValidString(name)}
	fi, err := r.Lstat(full)
	if err != nil {
		return e
	}
	e.Mode = fi.Mode().String()
	e.ModTime = fi.ModTime().UTC()
	switch m := fi.Mode(); {
	case m.IsDir():
		e.Type = "dir"
	case m.IsRegular():
		e.Type = "file"
		e.Size = fi.Size()
	case m&fs.ModeSymlink != 0:
		e.Type = "symlink"
		if t, err := r.Readlink(full); err == nil {
			e.Target = cutTarget(t)
		}
	}
	return e
}

func helperRead(r *os.Root, name string, max int64, stdout io.Writer, fail failFunc) int {
	fi, err := r.Lstat(name)
	if err != nil {
		return statFail(err, fail)
	}
	switch m := fi.Mode(); {
	case m&fs.ModeSymlink != 0:
		return fail(helperExitWrongTyp, "symbolic links are not followed")
	case m.IsDir():
		return fail(helperExitWrongTyp, "is a directory")
	case !m.IsRegular():
		return fail(helperExitWrongTyp, "not a regular file")
	}
	if fi.Size() > max {
		return fail(helperExitTooLarge, "file too large")
	}
	f, err := r.Open(name)
	if err != nil {
		return statFail(err, fail)
	}
	defer f.Close()
	// Check the opened file again: the path may have been swapped meanwhile.
	fi2, err := f.Stat()
	if err != nil || !fi2.Mode().IsRegular() || !os.SameFile(fi, fi2) {
		return fail(helperExitWrongTyp, "file changed while opening")
	}
	size := fi2.Size()
	if size > max {
		return fail(helperExitTooLarge, "file too large")
	}
	if _, err := fmt.Fprintf(stdout, "{\"size\":%d}\n", size); err != nil {
		return fail(helperExitIO, "write: %v", err)
	}
	n, err := io.Copy(stdout, io.LimitReader(f, size))
	if err != nil {
		return fail(helperExitIO, "read: %v", err)
	}
	if n < size {
		// The file shrank while reading. The server has already promised
		// the size, so it aborts the download on this exit code.
		return fail(helperExitIO, "file changed while reading")
	}
	return helperExitOK
}
