package stacks

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// errBadName: a stack name that is not a valid compose project name. Only
// validate.StackName names ever become a path component.
var errBadName = errors.New("invalid stack name")

// tmpPrefix starts the temporary names of files being written; a crash can
// leave one behind, the next removal deletes it.
const tmpPrefix = ".dp-tmp-"

// dir is the stacks folder. Every access goes through an os.Root opened on
// it, so no name, symlink or "..", even one a container planted in its own
// stack folder, reaches outside it.
type dir struct {
	path string
	// failWrite, when set (tests), is called before each file's data is
	// written; an error aborts that write.
	failWrite func(file string) error
}

// stackRoot opens the stack's own folder as a root, creating it (0750) when
// create is set. A stack folder that is a symlink is refused.
func (d dir) stackRoot(name string, create bool) (*os.Root, error) {
	if !validate.StackName(name) {
		return nil, errBadName
	}
	root, err := os.OpenRoot(d.path)
	if err != nil {
		return nil, fmt.Errorf("open the stacks folder: %w", err)
	}
	defer root.Close()
	if create {
		if err := root.Mkdir(name, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("create the stack folder: %w", err)
		}
	}
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s in the stacks folder is not a folder", name)
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return nil, fmt.Errorf("open the stack folder: %w", err)
	}
	return sub, nil
}

// write writes the stack's compose.yaml and .env (0600, as the process
// user). Each file is written to a new temporary name (O_EXCL) and renamed
// over the old one, so a symlink in its place is replaced, never followed.
func (d dir) write(name, compose, env string) error {
	sub, err := d.stackRoot(name, true)
	if err != nil {
		return err
	}
	defer sub.Close()
	if err := d.writeFile(sub, ComposeFile, compose); err != nil {
		return err
	}
	return d.writeFile(sub, EnvFile, env)
}

func (d dir) writeFile(sub *os.Root, file, data string) (err error) {
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmp := tmpPrefix + strings.TrimPrefix(file, ".") + "-" + hex.EncodeToString(rnd[:])
	f, err := sub.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}
	defer func() {
		if err != nil {
			_ = sub.Remove(tmp)
		}
	}()
	if d.failWrite != nil {
		if err := d.failWrite(file); err != nil {
			f.Close()
			return fmt.Errorf("write %s: %w", file, err)
		}
	}
	if _, err := f.WriteString(data); err != nil {
		f.Close()
		return fmt.Errorf("write %s: %w", file, err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("write %s: %w", file, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}
	if err := sub.Rename(tmp, file); err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}
	return nil
}

// remove deletes the stack's compose.yaml and .env (the names only: a
// symlink is removed, not its target) and leftover temporary files, then
// the stack folder if it is empty. kept lists, as host paths, what remains
// in it (data folders the stack's containers created). A stack without a
// folder is not an error.
func (d dir) remove(name string) (kept []string, err error) {
	sub, err := d.stackRoot(name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer sub.Close()
	for _, f := range []string{ComposeFile, EnvFile} {
		if err := sub.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("remove %s: %w", f, err)
		}
	}
	names, err := readNames(sub)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if strings.HasPrefix(n, tmpPrefix) {
			_ = sub.Remove(n)
			continue
		}
		kept = append(kept, filepath.Join(d.path, name, n))
	}
	if len(kept) > 0 {
		return kept, nil
	}
	root, err := os.OpenRoot(d.path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("remove the stack folder: %w", err)
	}
	return nil, nil
}

func readNames(r *os.Root) ([]string, error) {
	f, err := r.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	return names, nil
}
