package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// reBackupName is the only name BackupTo writes: a plain file name in dir.
var reBackupName = regexp.MustCompile(`^backup-[A-Za-z0-9._-]{1,200}\.db$`)

// ValidBackupName reports whether name is a file name BackupTo could
// have written ("backup-….db", no path, no "..").
func ValidBackupName(name string) bool {
	return reBackupName.MatchString(name) && !strings.Contains(name, "..") && filepath.Base(name) == name
}

// BackupTo writes a consistent copy of the database to dir/name with
// VACUUM INTO (Milestone 6: before every server self-update). name must be
// a plain "backup-….db" file name (nothing outside dir is written) that
// does not exist yet. The copy is created with mode 0600 before SQLite
// writes it, and dir with 0700 when missing. Afterwards only the newest
// keep files named backup-*.db in dir are kept (keep < 1 keeps all).
func (s *Store) BackupTo(ctx context.Context, dir, name string, keep int) (string, error) {
	if !ValidBackupName(name) {
		return "", fmt.Errorf("invalid backup name %q", name)
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("backup folder must be an absolute path")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create backup folder: %w", err)
	}
	path := filepath.Join(dir, name)
	if filepath.Dir(path) != filepath.Clean(dir) {
		return "", fmt.Errorf("invalid backup name %q", name)
	}
	// An empty file with the final mode: VACUUM INTO accepts an empty file,
	// and the copy is never readable by others, not even for a moment.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create backup file: %w", err)
	}
	f.Close()
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		os.Remove(path)
		return "", fmt.Errorf("back up the database: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return "", err
	}
	if keep > 0 {
		if err := pruneBackups(dir, keep); err != nil {
			return path, fmt.Errorf("remove old backups: %w", err)
		}
	}
	return path, nil
}

// pruneBackups keeps the newest keep backup-*.db files in dir (by
// modification time, then name).
func pruneBackups(dir string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	type file struct {
		name string
		mod  int64
	}
	var files []file
	for _, e := range entries {
		if !e.Type().IsRegular() || !reBackupName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, file{e.Name(), info.ModTime().UnixNano()})
	}
	slices.SortFunc(files, func(a, b file) int {
		if a.mod != b.mod {
			if a.mod > b.mod {
				return -1
			}
			return 1
		}
		return strings.Compare(b.name, a.name)
	})
	var errs []error
	for _, f := range files[min(keep, len(files)):] {
		if err := os.Remove(filepath.Join(dir, f.name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
