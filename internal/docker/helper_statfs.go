package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/mount"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// The disk helper (Milestone 5) measures file systems of a host: Docker's
// data root and "/". It is the volume helper's container with a tighter
// lockdown: it runs as nobody (65534:65534) with no capabilities at all
// (statfs needs none), the host paths are bound read-only and
// non-recursively at /v/0, /v/1, …, and it runs only
// `boxship volume-helper statfs /v/0 …`. No path comes from a user or
// an agent message: the caller passes the engine's data root (validated
// with validate.DockerDataRoot) and "/".

// Limits of one disk helper run.
const (
	MaxStatfsPaths = 4
	statfsMaxOut   = 4 << 10
	statfsUser     = "65534:65534"
	maxStatfsBytes = 1 << 62
)

// Statfs is one file system's size as the disk helper measured it.
type Statfs struct {
	Path  string // the host path passed in
	Used  int64  // total − free, bytes
	Total int64
}

// StatfsHelperRequest is the create request of a disk helper container on
// image (BoxShip's own image ID) for hostPaths.
func StatfsHelperRequest(image string, hostPaths []string) CreateRequest {
	args := []string{"statfs"}
	mounts := make([]mount.Mount, 0, len(hostPaths)+1)
	for i, p := range hostPaths {
		target := HelperMountPoint + "/" + strconv.Itoa(i)
		args = append(args, target)
		mounts = append(mounts, mount.Mount{
			Type: mount.TypeBind, Source: p, Target: target, ReadOnly: true,
			BindOptions: &mount.BindOptions{NonRecursive: true, CreateMountpoint: false},
		})
	}
	req := helperRequest(image, args, mount.Mount{})
	req.Config.User = statfsUser
	req.Host.CapAdd = nil
	// Replace the placeholder target, keep the /data tmpfs.
	req.Host.Mounts = append(mounts, req.Host.Mounts[1:]...)
	return req
}

// statfsAnswer is one entry of the helper's output.
type statfsAnswer struct {
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	Avail uint64 `json:"avail"`
}

var (
	// ErrBadStatfsPath: a disk helper path is not an absolute clean path.
	ErrBadStatfsPath = errors.New("invalid disk helper path")
	// ErrStatfsFailed: the helper ran but exited with an error (for
	// example an image older than the "statfs" subcommand).
	ErrStatfsFailed = errors.New("disk helper failed")
)

// RunStatfsHelper runs the disk helper on image for hostPaths (1 to
// MaxStatfsPaths absolute clean host paths, "/" or a valid Docker data
// root) and returns their sizes in the same order. The helper's output is
// at most 4 KiB of JSON, strictly decoded; the container is removed
// whatever happens.
func RunStatfsHelper(ctx context.Context, api API, image string, hostPaths []string) ([]Statfs, error) {
	if len(hostPaths) == 0 || len(hostPaths) > MaxStatfsPaths {
		return nil, fmt.Errorf("%w: %d paths", ErrBadStatfsPath, len(hostPaths))
	}
	for _, p := range hostPaths {
		if p != "/" && !validate.DockerDataRoot(p) {
			return nil, ErrBadStatfsPath
		}
	}
	if image == "" {
		return nil, errors.New("no image for the disk helper")
	}
	var out bytes.Buffer
	res, err := runHelper(ctx, api, StatfsHelperRequest(image, hostPaths), &out, statfsMaxOut)
	if err != nil {
		return nil, err
	}
	if res.Exit != 0 {
		msg := res.Stderr
		if msg == "" {
			msg = "exit code " + strconv.Itoa(res.Exit)
		}
		return nil, fmt.Errorf("%w: %s", ErrStatfsFailed, cleanHelperText(msg))
	}
	return parseStatfs(out.Bytes(), hostPaths)
}

// parseStatfs decodes the helper's output: exactly one entry per path,
// free ≤ total, sizes within int64.
func parseStatfs(b []byte, hostPaths []string) ([]Statfs, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var answers []statfsAnswer
	if err := dec.Decode(&answers); err != nil {
		return nil, fmt.Errorf("disk helper output: %w", err)
	}
	if dec.More() {
		return nil, errors.New("disk helper output: trailing data")
	}
	if len(answers) != len(hostPaths) {
		return nil, fmt.Errorf("disk helper output: %d entries for %d paths", len(answers), len(hostPaths))
	}
	out := make([]Statfs, len(answers))
	for i, a := range answers {
		if a.Total > maxStatfsBytes || a.Free > a.Total || a.Avail > a.Total {
			return nil, errors.New("disk helper output: size out of range")
		}
		out[i] = Statfs{Path: hostPaths[i], Used: int64(a.Total - a.Free), Total: int64(a.Total)}
	}
	return out, nil
}

// cleanHelperText makes helper stderr safe to log and show: one line of
// printable ASCII, at most 200 bytes.
func cleanHelperText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 200 {
			break
		}
		if r < 0x20 || r > 0x7e {
			r = ' '
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
