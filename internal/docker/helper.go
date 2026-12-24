package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
)

// The volume browser reads a volume through a short-lived helper container
// that runs BoxShip's own image and binary ("boxship
// volume-helper …", see cmd/boxship/volumehelper.go). The container is
// locked down: no network, no capabilities but DAC_READ_SEARCH (read files
// of any owner), read-only root filesystem and volume mount, small memory
// and PID limits. It is always removed afterwards, and leftovers (from a
// crash) are removed at startup by RemoveLeftoverHelpers.
const (
	// HelperLabel and HelperLabelValue mark helper containers; startup
	// cleanup removes containers carrying exactly this label value.
	HelperLabel      = "boxship.helper"
	HelperLabelValue = "volume-browse"
	// HelperBinary is the BoxShip binary inside its image.
	HelperBinary = "/usr/local/bin/boxship"
	// HelperMountPoint is where the helper sees the volume.
	HelperMountPoint = "/v"
	helperMemory     = 64 << 20
	helperPids       = 16
	// HelperDataDir is the image's declared VOLUME, covered by a tmpfs.
	HelperDataDir    = "/data"
	helperTmpfsBytes = 1 << 20
	// helperStderrMax caps how much of the helper's stderr is kept.
	helperStderrMax = 4 << 10
)

// ErrHelperOutputTooLarge: the helper wrote more than the caller allowed.
var ErrHelperOutputTooLarge = errors.New("volume helper output too large")

// HelperResult is the outcome of one helper run.
type HelperResult struct {
	Exit   int
	Stderr string
}

// HelperRequest is the create request of a helper container that runs
// `boxship volume-helper <args…>` on volume, with image (BoxShip's
// own image ID).
func HelperRequest(image, volume string, args []string) CreateRequest {
	return helperRequest(image, args, mount.Mount{
		Type: mount.TypeVolume, Source: volume, Target: HelperMountPoint, ReadOnly: true,
		VolumeOptions: &mount.VolumeOptions{NoCopy: true},
	})
}

// BindHelperRequest is HelperRequest for a folder of the host instead of a
// volume (Milestone 4, Adopt reads an external stack's compose files):
// hostDir is bind-mounted read-only at HelperMountPoint, with the same
// lockdown and label (so leftover cleanup covers it). A missing hostDir is
// not created: the engine refuses the container.
func BindHelperRequest(image, hostDir string, args []string) CreateRequest {
	return helperRequest(image, args, mount.Mount{
		Type: mount.TypeBind, Source: hostDir, Target: HelperMountPoint, ReadOnly: true,
		BindOptions: &mount.BindOptions{CreateMountpoint: false},
	})
}

func helperRequest(image string, args []string, target mount.Mount) CreateRequest {
	pids := int64(helperPids)
	cmd := append([]string{"volume-helper"}, args...)
	return CreateRequest{
		Name: "boxship-helper-" + randomHex(6),
		Config: &container.Config{
			Image:           image,
			Entrypoint:      []string{HelperBinary}, // bypasses the image's entrypoint.sh
			Cmd:             cmd,
			User:            "0:0",
			Env:             []string{},
			WorkingDir:      "/",
			Labels:          map[string]string{HelperLabel: HelperLabelValue},
			NetworkDisabled: true,
			AttachStdout:    true,
			AttachStderr:    true,
			// No healthcheck from the image: the helper exits in seconds.
			Healthcheck: &container.HealthConfig{Test: []string{"NONE"}},
		},
		Host: &container.HostConfig{
			NetworkMode:    "none",
			ReadonlyRootfs: true,
			CapDrop:        []string{"ALL"},
			CapAdd:         []string{"DAC_READ_SEARCH"},
			SecurityOpt:    []string{"no-new-privileges:true"},
			LogConfig:      container.LogConfig{Type: "none"},
			Resources:      container.Resources{Memory: helperMemory, PidsLimit: &pids},
			Mounts: []mount.Mount{
				target,
				// The image declares VOLUME /data. A tiny tmpfs there keeps
				// the engine from creating an anonymous volume for every
				// helper (which removal with volumes=false would leave behind).
				{
					Type: mount.TypeTmpfs, Target: HelperDataDir, ReadOnly: true,
					TmpfsOptions: &mount.TmpfsOptions{SizeBytes: helperTmpfsBytes},
				},
			},
		},
	}
}

// RunVolumeHelper runs the helper with args on volume and copies its stdout
// to stdout, at most maxOut bytes (beyond that the run fails with
// ErrHelperOutputTooLarge). It returns the exit code and stderr. The
// container is removed whatever happens, also when ctx ends first.
//
// The caller must make sure the volume exists: the engine would create a
// missing named volume for the mount.
func RunVolumeHelper(ctx context.Context, api API, image, volume string, args []string, stdout io.Writer, maxOut int64) (HelperResult, error) {
	return runHelper(ctx, api, HelperRequest(image, volume, args), stdout, maxOut)
}

// bindSourceMissing is the engine's error text for a bind mount whose host
// path does not exist.
const bindSourceMissing = "bind source path does not exist"

// RunBindHelper is RunVolumeHelper on the host folder hostDir (absolute).
// A hostDir that does not exist on the host returns an error for which
// errors.Is(err, ErrNotFound) holds.
func RunBindHelper(ctx context.Context, api API, image, hostDir string, args []string, stdout io.Writer, maxOut int64) (HelperResult, error) {
	res, err := runHelper(ctx, api, BindHelperRequest(image, hostDir, args), stdout, maxOut)
	if err != nil && !errors.Is(err, ErrNotFound) && strings.Contains(err.Error(), bindSourceMissing) {
		return res, NewError(ErrNotFound, err.Error())
	}
	return res, err
}

func runHelper(ctx context.Context, api API, req CreateRequest, stdout io.Writer, maxOut int64) (HelperResult, error) {
	id, _, err := api.CreateContainer(ctx, req)
	if err != nil {
		removeUnseenHelper(ctx, api, req.Name, err)
		return HelperResult{}, fmt.Errorf("create volume helper: %w", err)
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		// volumes=false: the browsed volume must survive whatever happens.
		// The helper has no anonymous volume to clean up (tmpfs at /data).
		_ = api.RemoveContainer(rctx, id, true, false)
	}()

	// Attach before start so no output is lost (and the log driver is none).
	stream, err := api.AttachContainer(ctx, id)
	if err != nil {
		return HelperResult{}, fmt.Errorf("attach volume helper: %w", err)
	}
	defer stream.Close()
	stop := context.AfterFunc(ctx, func() { stream.Close() })
	defer stop()

	if err := api.ContainerAction(ctx, id, Start); err != nil {
		return HelperResult{}, fmt.Errorf("start volume helper: %w", err)
	}

	out := &limitWriter{w: stdout, n: maxOut}
	errBuf := &capWriter{max: helperStderrMax}
	_, cerr := demuxCopy(out, errBuf, stream)
	if out.over {
		return HelperResult{}, ErrHelperOutputTooLarge
	}
	if ctx.Err() != nil {
		return HelperResult{}, ctx.Err()
	}
	if cerr != nil {
		return HelperResult{}, fmt.Errorf("read volume helper output: %w", cerr)
	}
	code, err := api.WaitContainer(ctx, id)
	if err != nil {
		return HelperResult{}, fmt.Errorf("wait for volume helper: %w", err)
	}
	return HelperResult{Exit: code, Stderr: strings.TrimSpace(errBuf.b.String())}, nil
}

// unseenHelperWaits are the pauses before each try of removeUnseenHelper: the
// engine may still be creating the container. A variable for tests.
var unseenHelperWaits = []time.Duration{0, time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}

// removeUnseenHelper cleans up after a create whose answer never came
// (createErr): the engine may have made the container all the same, or may
// still do so. It is found by its unique random name, in the background so
// a caller that left is not held up. An engine that answered with a refusal
// made nothing.
func removeUnseenHelper(ctx context.Context, api API, name string, createErr error) {
	if name == "" || errors.Is(createErr, ErrNotFound) || errors.Is(createErr, ErrConflict) || errors.Is(createErr, ErrInvalid) {
		return
	}
	answered := ctx.Err() == nil // else the engine may still be at it
	ctx = context.WithoutCancel(ctx)
	go func() {
		for _, wait := range unseenHelperWaits {
			time.Sleep(wait)
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := api.RemoveContainer(rctx, name, true, false)
			cancel()
			if err == nil || (answered && errors.Is(err, ErrNotFound)) {
				return
			}
		}
	}()
}

// RemoveLeftoverHelpers removes the containers labelled as a volume helper
// that were created before createdBefore (left behind by a crash) and
// returns how many it removed. Pass the process start time: helpers created
// since then (in use by this process, or by another BoxShip on the
// same engine) are kept. The engine reports creation in whole seconds, so
// the cutoff is truncated to the second. Containers without exactly that
// label are never touched.
func RemoveLeftoverHelpers(ctx context.Context, api API, createdBefore time.Time) (int, error) {
	cutoff := createdBefore.Truncate(time.Second)
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, c := range list {
		if c.Labels[HelperLabel] != HelperLabelValue || !c.Created.Before(cutoff) {
			continue
		}
		if err := api.RemoveContainer(ctx, c.ID, true, false); err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}

// limitWriter passes at most n bytes to w, then fails.
type limitWriter struct {
	w    io.Writer
	n    int64
	over bool
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.n {
		l.over = true
		return 0, ErrHelperOutputTooLarge
	}
	l.n -= int64(len(p))
	return l.w.Write(p)
}

// capWriter keeps the first max bytes and discards the rest.
type capWriter struct {
	b   strings.Builder
	max int
}

func (c *capWriter) Write(p []byte) (int, error) {
	if room := c.max - c.b.Len(); room > 0 {
		c.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
