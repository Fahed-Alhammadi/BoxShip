package selfupdate

// The pre-update database backups in DataDir/backups: listed, opened for
// download and deleted by an admin (Settings → BoxShip updates). Only
// regular files whose names BackupTo could have written are ever touched;
// every access goes through an os.Root on the backups folder.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

// ErrBackupNotFound: no backup of that name (or not a valid name).
var ErrBackupNotFound = errors.New("no such backup")

// Backup is one database backup file.
type Backup struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

// BackupList is GET /api/system/backups.
type BackupList struct {
	// Folder is where the files are, as configured (/data/backups in the image).
	Folder  string   `json:"folder"`
	Backups []Backup `json:"backups"`
}

// backupDir is DataDir/backups as an absolute path (a relative
// BOXSHIP_DATA_DIR is taken from the working folder, as store.Open does).
func (o *Orchestrator) backupDir() (string, error) {
	if o.cfg.DataDir == "" {
		return "", errors.New("no data folder")
	}
	dir, err := filepath.Abs(o.cfg.DataDir)
	if err != nil {
		return "", fmt.Errorf("data folder: %w", err)
	}
	return filepath.Join(dir, "backups"), nil
}

// openBackupRoot opens the backups folder; ok is false when it does not
// exist yet (no backup was ever made).
func (o *Orchestrator) openBackupRoot() (root *os.Root, ok bool, err error) {
	dir, err := o.backupDir()
	if err != nil {
		return nil, false, err
	}
	root, err = os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("open the backup folder: %w", err)
	}
	return root, true, nil
}

// Backups lists the backups, newest first.
func (o *Orchestrator) Backups() (BackupList, error) {
	dir, err := o.backupDir()
	if err != nil {
		return BackupList{}, err
	}
	// The folder as configured (/data/backups in the image), not resolved.
	out := BackupList{Folder: filepath.Join(o.cfg.DataDir, "backups"), Backups: []Backup{}}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return BackupList{}, fmt.Errorf("read the backup folder: %w", err)
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !store.ValidBackupName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out.Backups = append(out.Backups, Backup{Name: e.Name(), Size: info.Size(), CreatedAt: info.ModTime().UTC()})
	}
	slices.SortFunc(out.Backups, func(a, b Backup) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.Name, a.Name)
	})
	return out, nil
}

// OpenBackup opens a backup for reading. The caller closes the file.
func (o *Orchestrator) OpenBackup(name string) (*os.File, fs.FileInfo, error) {
	if !store.ValidBackupName(name) {
		return nil, nil, ErrBackupNotFound
	}
	root, ok, err := o.openBackupRoot()
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, ErrBackupNotFound
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return nil, nil, ErrBackupNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrBackupNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	// The file that was opened must still be the one that was checked.
	got, err := f.Stat()
	if err != nil || !got.Mode().IsRegular() || !os.SameFile(info, got) {
		f.Close()
		return nil, nil, ErrBackupNotFound
	}
	return f, got, nil
}

// DeleteBackup removes one backup.
func (o *Orchestrator) DeleteBackup(name string) error {
	if !store.ValidBackupName(name) {
		return ErrBackupNotFound
	}
	root, ok, err := o.openBackupRoot()
	if err != nil {
		return err
	}
	if !ok {
		return ErrBackupNotFound
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return ErrBackupNotFound
	}
	if err != nil {
		return err
	}
	if err := root.Remove(name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrBackupNotFound
		}
		return fmt.Errorf("delete the backup: %w", err)
	}
	return nil
}
