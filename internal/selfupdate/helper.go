package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// The updater helper: `boxship self-update …` runs RunHelper inside
// its locked-down container (HelperRequest), with the host's Docker socket
// as its only mount. It recreates the BoxShip container (server or
// agent) on the new image and restores the old one when the new one is
// not healthy. STABILITY PROMISE: see selfupdate.go.

// Helper timings; tests shorten them.
var (
	// helperStartDelay lets the caller's HTTP answer leave before the
	// server is stopped.
	helperStartDelay = 2 * time.Second
	// helperHealthPoll is the time between two health execs.
	helperHealthPoll = 2 * time.Second
)

// helperHealthOK is how many health execs in a row must succeed.
const helperHealthOK = 3

// imageTitles are the title labels of BoxShip images: the Dockerfile
// sets "BoxShip"; the release workflow's metadata action sets the
// repository name.
var imageTitles = map[string]bool{ImageTitle: true, "boxship": true}

// IsBoxShipImage reports whether labels carry a BoxShip image
// title.
func IsBoxShipImage(labels map[string]string) bool { return imageTitles[labels[LabelImageTitle]] }

// HealthCmd is the health command exec'd in a new BoxShip container:
// `boxship healthcheck`, with --connected for agents.
func HealthCmd(kind string) []string {
	if kind == KindAgent {
		return []string{"boxship", "healthcheck", "--connected"}
	}
	return []string{"boxship", "healthcheck"}
}

// refusedError is a check that failed before anything changed.
type refusedError struct{ msg string }

func (e *refusedError) Error() string { return e.msg }

func refuse(format string, args ...any) error { return &refusedError{fmt.Sprintf(format, args...)} }

// RunHelper is the updater helper's work, in order: refuse when another
// helper works on the same target; wait helperStartDelay; check the target
// (it exists, runs, runs a.OldImage, which is a BoxShip image, and
// for kind server is the image the helper itself runs) and the new image
// (it exists, is a BoxShip image with the same source label); tag
// a.OldImage as a.RollbackTag and a.NewImage as a.Ref; recreate the target
// on a.Ref with the same configuration (compose labels kept,
// com.docker.compose.image rewritten for a.NewImage when present), verified
// by exec'ing the health command in the new container; on any failure
// after the tag move, tag a.Ref back to a.OldImage. selfImage is the image
// ID the helper runs. The Result is also written to out as one JSON line.
// Call a.Validate first (ParseArgv does).
func RunHelper(ctx context.Context, api docker.API, a Args, selfImage string, out io.Writer) Result {
	res := runHelper(ctx, api, a, selfImage)
	b, _ := json.Marshal(res)
	_, _ = fmt.Fprintf(out, "%s\n", b)
	return res
}

func runHelper(ctx context.Context, api docker.API, a Args, selfImage string) Result {
	res := Result{Job: a.Job, OldID: a.Target}
	refused := func(err error) Result {
		res.Outcome, res.Error = OutcomeRefused, err.Error()
		return res
	}
	if err := a.Validate(); err != nil {
		return refused(err)
	}
	if err := checkOnlyHelper(ctx, api, a); err != nil {
		return refused(err)
	}
	select {
	case <-ctx.Done():
		return refused(ctx.Err())
	case <-time.After(helperStartDelay):
	}
	if err := checkHelperTarget(ctx, api, a, selfImage); err != nil {
		return refused(err)
	}

	// From here on the work must not be cut half way by the caller.
	work := context.WithoutCancel(ctx)
	if err := api.TagImage(work, a.OldImage, a.RollbackTag); err != nil {
		return refused(fmt.Errorf("keep the current image as %s: %w", a.RollbackTag, err))
	}
	tagBack := func() error {
		if err := api.TagImage(work, a.OldImage, a.Ref); err != nil {
			return fmt.Errorf("move %s back to the current image: %w", a.Ref, err)
		}
		return nil
	}
	// Everything that can be prepared is prepared before the tag moves, so
	// the tag names the unverified image for as short a time as possible.
	// Recreate creates the container from the tag (its reference must stay
	// a tag: later self-updates and docker compose read it), so the tag
	// moves right before it. When the helper dies in that window, the
	// server's collector moves the tag back (ensureTag).
	base, _, err := docker.CurrentRequest(work, api, a.Target)
	if err != nil {
		return refused(fmt.Errorf("read the container's configuration: %w", err))
	}
	spec := docker.SpecOf(base)
	spec.Image = a.Ref
	if _, ok := spec.Labels[ComposeImageLabel]; ok {
		value := a.NewImage
		if d, err := api.InspectContainer(work, a.Target); err == nil {
			value = docker.ComposeImageValue(work, api, d, a.NewImage)
		}
		spec.Labels[ComposeImageLabel] = value
	}
	if err := api.TagImage(work, a.NewImage, a.Ref); err != nil {
		err = fmt.Errorf("tag the new image as %s: %w", a.Ref, err)
		return refused(errors.Join(err, tagBack()))
	}
	if m, err := api.ImageMeta(work, a.Ref); err != nil || m.ID != a.NewImage {
		return refused(errors.Join(fmt.Errorf("%s does not point to the new image after tagging", a.Ref), tagBack()))
	}
	// The hard deadline (the caller's ctx) bounds the health wait; the
	// rollback inside Recreate runs detached from it.
	verify := func(vctx context.Context, newID string) error {
		return verifySelf(ctx, vctx, api, a, newID)
	}
	newID, _, err := docker.Recreate(work, api, a.Target, spec, docker.RecreateOptions{Force: true, Verify: verify})
	if err == nil {
		res.Outcome, res.NewID = OutcomeUpdated, newID
		return res
	}
	tagErr := tagBack()
	var re *docker.RecreateError
	switch {
	case !errors.As(err, &re) || re.Step == "check":
		res.Outcome = OutcomeRefused
		res.Error = errors.Join(err, tagErr).Error()
	case re.RestoreErr != nil:
		res.Outcome, res.KeptAs = OutcomeFailed, truncate(re.KeptAs, 256)
		res.Error = errors.Join(err, tagErr).Error()
	default:
		res.Outcome = OutcomeRolledBack
		res.Error = errors.Join(err, tagErr).Error()
	}
	res.Error = truncate(res.Error, 4<<10)
	return res
}

// checkOnlyHelper refuses when another running helper works on the same
// target (one helper per target).
func checkOnlyHelper(ctx context.Context, api docker.API, a Args) error {
	list, err := api.ListContainers(ctx, false)
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	for _, c := range list {
		if c.Labels[docker.HelperLabel] == HelperLabelValue && c.Labels[LabelTarget] == a.Target &&
			c.Labels[LabelJob] != a.Job {
			return refuse("another updater (%s) is already working on this container", c.Name)
		}
	}
	return nil
}

// checkHelperTarget checks the target container and both images before
// anything changes.
func checkHelperTarget(ctx context.Context, api docker.API, a Args, selfImage string) error {
	switch a.Kind {
	case KindServer:
		if selfImage != a.OldImage {
			return refuse("the updater must run the image the server runs now")
		}
	case KindAgent:
		// 1.x agents: the agent's current image; 0.x agents (no
		// self-update command): the new image.
		if selfImage != a.OldImage && selfImage != a.NewImage {
			return refuse("the updater must run the agent's current or new image")
		}
	}
	d, err := api.InspectContainer(ctx, a.Target)
	if err != nil {
		return refuse("the container to update was not found: %v", err)
	}
	if d.Summary.ID != a.Target {
		return refuse("the container to update was not found")
	}
	if d.Summary.ImageID != a.OldImage {
		return refuse("the container does not run the expected image (it was changed meanwhile)")
	}
	state := d.State.Status
	if state == "" {
		state = d.Summary.State
	}
	if state != "running" {
		return refuse("the container is not running (%s)", state)
	}
	old, err := api.ImageMeta(ctx, a.OldImage)
	if err != nil {
		return refuse("the current image was not found: %v", err)
	}
	if old.ID != a.OldImage || !IsBoxShipImage(old.Labels) {
		return refuse("the container does not run a BoxShip image")
	}
	nw, err := api.ImageMeta(ctx, a.NewImage)
	if err != nil {
		return refuse("the new image was not found: %v", err)
	}
	if nw.ID != a.NewImage || !IsBoxShipImage(nw.Labels) {
		return refuse("the new image is not a BoxShip image")
	}
	if nw.Labels[LabelImageSource] != old.Labels[LabelImageSource] {
		return refuse("the new image comes from another source (%q, not %q)",
			nw.Labels[LabelImageSource], old.Labels[LabelImageSource])
	}
	return nil
}

// verifySelf checks the new container: it must run a.NewImage, then the
// health command must exit 0 helperHealthOK times in a row within
// a.Timeout (the engine's own health turning unhealthy, an exit or a
// restart fail at once). deadline is the helper's hard deadline; vctx is
// Recreate's detached context.
func verifySelf(deadline, vctx context.Context, api docker.API, a Args, newID string) error {
	ctx, cancel := context.WithCancel(vctx)
	defer cancel()
	stop := context.AfterFunc(deadline, cancel)
	defer stop()
	d, err := api.InspectContainer(ctx, newID)
	if err != nil {
		return fmt.Errorf("inspect the new container: %w", err)
	}
	if d.Summary.ImageID != a.NewImage {
		return errors.New("the new container does not run the new image")
	}
	err = docker.WaitHealthy(ctx, api, newID, docker.WaitOptions{
		Timeout: a.Timeout, Poll: helperHealthPoll, Exec: HealthCmd(a.Kind), ExecOK: helperHealthOK,
	})
	if err != nil && ctx.Err() != nil && vctx.Err() == nil {
		return errors.New("the updater's deadline passed before the new container was healthy")
	}
	return err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
