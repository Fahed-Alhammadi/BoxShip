package docker

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
)

// CurrentRequest returns the create request that rebuilds container ref as
// it is now, plus its inspect details. Compared with CreateRequestOf it:
//   - names the primary network by its endpoint key when it was given by ID;
//   - drops what the engine generated for this container (hostname = short
//     ID, the short ID alias, endpoint runtime data);
//   - pins anonymous volumes: each anonymous volume the container uses
//     becomes a named volume mount of the same volume, so a recreated
//     container keeps its data;
//   - leaves out values equal to the image's own defaults (ENV entries, CMD,
//     ENTRYPOINT, WORKDIR, USER, labels, EXPOSE, VOLUME, healthcheck…), so a
//     new image brings its new defaults. When the image is gone these stay.
func CurrentRequest(ctx context.Context, api API, ref string) (CreateRequest, ContainerDetails, error) {
	d, err := api.InspectContainer(ctx, ref)
	if err != nil {
		return CreateRequest{}, ContainerDetails{}, err
	}
	req, err := api.CreateRequestOf(ctx, d.Summary.ID)
	if err != nil {
		return CreateRequest{}, ContainerDetails{}, err
	}
	req = CloneRequest(req)
	req.Name = d.Summary.Name
	if req.Host == nil {
		req.Host = &container.HostConfig{}
	}
	if req.Config == nil {
		req.Config = &container.Config{}
	}
	normalizePrimaryNetwork(&req)
	mode := string(req.Host.NetworkMode)
	short := shortID(d.Summary.ID)
	// The engine sets the hostname to the short ID, or to the host's or the
	// other container's hostname in host / container: network mode.
	if (short != "" && req.Config.Hostname == short) || mode == "host" || strings.HasPrefix(mode, "container:") {
		req.Config.Hostname = ""
	}
	if req.Networking != nil {
		for k, ep := range req.Networking.EndpointsConfig {
			if ep == nil {
				delete(req.Networking.EndpointsConfig, k)
				continue
			}
			clean := &network.EndpointSettings{
				IPAMConfig: ep.IPAMConfig,
				Links:      ep.Links,
				Aliases: nilIfEmpty(slices.DeleteFunc(slices.Clone(ep.Aliases), func(a string) bool {
					return len(a) >= 12 && strings.HasPrefix(d.Summary.ID, a)
				})),
				DriverOpts: ep.DriverOpts,
				GwPriority: ep.GwPriority,
			}
			if k != "host" && k != "none" {
				// Kept so macvlan setups with DHCP reservations keep their address.
				clean.MacAddress = ep.MacAddress
			}
			req.Networking.EndpointsConfig[k] = clean
		}
	}
	pinAnonymousVolumes(&req, d.Summary.Mounts)
	if d.Summary.ImageID != "" {
		if img, err := api.ImageConfig(ctx, d.Summary.ImageID); err == nil && img != nil {
			stripImageDefaults(req.Config, img)
		}
	}
	return req, d, nil
}

// normalizePrimaryNetwork replaces a network mode given as a network ID by
// the name its endpoint is listed under.
func normalizePrimaryNetwork(req *CreateRequest) {
	mode := string(req.Host.NetworkMode)
	if req.Networking == nil || mode == "" || mode == "default" || strings.HasPrefix(mode, "container:") {
		return
	}
	if _, ok := req.Networking.EndpointsConfig[mode]; ok {
		return
	}
	for k, ep := range req.Networking.EndpointsConfig {
		if ep != nil && ep.NetworkID != "" && (ep.NetworkID == mode || (len(mode) >= 12 && strings.HasPrefix(ep.NetworkID, mode))) {
			req.Host.NetworkMode = container.NetworkMode(k)
			return
		}
	}
}

// stripImageDefaults removes from cfg every value that only repeats the
// image's own configuration.
func stripImageDefaults(cfg, img *container.Config) {
	if len(img.Env) > 0 {
		cfg.Env = nilIfEmpty(slices.DeleteFunc(cfg.Env, func(e string) bool { return slices.Contains(img.Env, e) }))
	}
	// CMD repeats the image's only when ENTRYPOINT does too: with a custom
	// entrypoint the engine ignores the image's CMD, so an equal CMD was
	// set on purpose.
	if slices.Equal(cfg.Entrypoint, img.Entrypoint) {
		cfg.Entrypoint = nil
		if slices.Equal(cfg.Cmd, img.Cmd) {
			cfg.Cmd = nil
		}
	}
	if cfg.WorkingDir == img.WorkingDir {
		cfg.WorkingDir = ""
	}
	if cfg.User == img.User {
		cfg.User = ""
	}
	if cfg.StopSignal == img.StopSignal {
		cfg.StopSignal = ""
	}
	if img.Healthcheck != nil && reflect.DeepEqual(cfg.Healthcheck, img.Healthcheck) {
		cfg.Healthcheck = nil
	}
	if slices.Equal(cfg.Shell, img.Shell) {
		cfg.Shell = nil
	}
	for p := range img.ExposedPorts {
		delete(cfg.ExposedPorts, p)
	}
	if len(cfg.ExposedPorts) == 0 {
		cfg.ExposedPorts = nil
	}
	for v := range img.Volumes {
		delete(cfg.Volumes, v)
	}
	if len(cfg.Volumes) == 0 {
		cfg.Volumes = nil
	}
	for k, v := range img.Labels {
		if cur, ok := cfg.Labels[k]; ok && cur == v {
			delete(cfg.Labels, k)
		}
	}
	if len(cfg.Labels) == 0 {
		cfg.Labels = nil
	}
}

func shortID(id string) string {
	if len(id) < 12 {
		return id
	}
	return id[:12]
}

// pinAnonymousVolumes turns the container's anonymous volumes into named
// volume mounts: an anonymous HostConfig.Mounts entry gets the volume's
// name as source, and a volume from Config.Volumes (`-v /data` or the
// image's VOLUME) that nothing else mounts gets a new named mount.
func pinAnonymousVolumes(req *CreateRequest, actual []MountPoint) {
	covered := map[string]bool{}
	for _, raw := range req.Host.Binds {
		if b, ok := parseBind(raw); ok {
			covered[b.dst] = true
		}
	}
	anon := map[string]int{} // target → index in Host.Mounts
	for i, m := range req.Host.Mounts {
		if m.Type == mount.TypeVolume && m.Source == "" {
			anon[m.Target] = i
		} else {
			covered[m.Target] = true
		}
	}
	declared := map[string]bool{}
	for v := range req.Config.Volumes {
		declared[v] = true
	}
	for _, mp := range actual {
		if mp.Type != string(mount.TypeVolume) || mp.Name == "" || covered[mp.Destination] {
			continue
		}
		if i, ok := anon[mp.Destination]; ok {
			req.Host.Mounts[i].Source = mp.Name
		} else if declared[mp.Destination] {
			req.Host.Mounts = append(req.Host.Mounts, mount.Mount{
				Type: mount.TypeVolume, Source: mp.Name, Target: mp.Destination, ReadOnly: !mp.RW,
			})
		} else {
			continue
		}
		covered[mp.Destination] = true
	}
}

// RecreateError is a failed recreate. The old container was restored
// (renamed back, and started and paused again as it was) unless RestoreErr
// is set; then it is kept under KeptAs.
type RecreateError struct {
	Step       string // what failed: "check", "pull …", "unpause", "stop", "rename", "create", "connect <net>", "start", "verify"
	Err        error
	RestoreErr error  // nil when the old container was restored (or never touched)
	KeptAs     string // the old container's name when RestoreErr != nil
	touched    bool
	unknown    bool // RestoreErr says why the old container's state is not known
}

func (e *RecreateError) Error() string {
	msg := e.Step + " failed: " + e.Err.Error()
	switch {
	case e.unknown:
		return msg + "; it is not known whether the old container still runs (" + e.RestoreErr.Error() +
			"): check " + e.KeptAs + " and start it if it is stopped"
	case e.RestoreErr != nil:
		return msg + "; restoring the old container also failed (" + e.RestoreErr.Error() + "); it is kept as " + e.KeptAs
	case e.touched:
		return msg + "; the old container was restored"
	default:
		return msg + "; the old container was not changed"
	}
}

func (e *RecreateError) Unwrap() error { return e.Err }

// DependantsError: other containers use the container's network namespace,
// volumes or links; recreating it gives it a new ID, which breaks them.
type DependantsError struct{ Names []string }

func (e *DependantsError) Error() string {
	return "other containers depend on this one (its network, volumes or links) and would break: " +
		strings.Join(e.Names, ", ") + "; recreate anyway with force"
}

// Is makes a DependantsError a conflict (errors.Is(err, ErrConflict)).
func (e *DependantsError) Is(target error) bool { return target == ErrConflict }

// RecreateOptions tunes Recreate.
type RecreateOptions struct {
	// Pull, when set, pulls the image before the old container is touched.
	Pull func(ctx context.Context, ref string) error
	// Force recreates even when other containers depend on this one; they
	// are named in a warning instead.
	Force bool
	// Verify, when set, checks the new container after it started (only
	// when the old one ran; before it is paused again when the old one was
	// paused), while the old container still exists under its temporary
	// name. An error takes the rollback path: the new container is removed
	// and the old one renamed back and started again (RecreateError.Step
	// "verify"). Milestone 6: image updates wait for the new container to
	// run and be healthy.
	Verify func(ctx context.Context, newID string) error
}

// recreateMarker is inserted into the old container's name while recreate
// runs: "<name>-bs-old-<8hex>".
const recreateMarker = "-bs-old-"

// Recreate replaces container id with one built from spec on top of the
// container's current configuration (CurrentRequest), keeping its name
// unless spec.Name sets a new one:
//
//  1. refuse a running auto-remove (--rm) container (stopping deletes it)
//     and, unless opts.Force, a container others depend on; pull (if
//     opts.Pull) before touching the old container;
//  2. unpause (if paused) and stop the old container (if running), rename it
//     "<name>-bs-old-<8hex>";
//  3. create the new one, reconnect its extra networks with their full
//     endpoint settings, start it if the old one was running, check it with
//     opts.Verify (if set; only when it was started), and pause it if the
//     old one was paused;
//  4. remove the old one (force, never its volumes).
//
// Any failure in 2-3 (Verify included) removes the new container (never its volumes), renames
// the old one back and starts (and pauses) it again as it was. Once the old
// container is touched the steps run detached from ctx's cancellation, so a
// client that goes away cannot leave the work half done. Errors other than
// loading the container are *RecreateError.
func Recreate(ctx context.Context, api API, id string, spec ContainerSpec, opts RecreateOptions) (string, []string, error) {
	base, d, err := CurrentRequest(ctx, api, id)
	if err != nil {
		return "", nil, err
	}
	if errs := spec.ValidateFor(base); len(errs) > 0 {
		return "", nil, NewError(ErrInvalid, errs[0].Error())
	}
	oldID, oldName := d.Summary.ID, d.Summary.Name
	req := spec.Apply(base)
	req.Name = oldName
	if n := strings.TrimPrefix(spec.Name, "/"); n != "" {
		req.Name = n
	}

	// Create with the primary endpoint only; the others are connected
	// afterwards with their full endpoint settings.
	primary := primaryNetwork(req.Host.NetworkMode)
	var extra map[string]*network.EndpointSettings
	if req.Networking != nil {
		extra = req.Networking.EndpointsConfig
		req.Networking = nil
		if ep, ok := extra[primary]; ok {
			req.Networking = &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{primary: ep}}
			delete(extra, primary)
		}
	}

	state := d.Summary.State
	wasPaused := state == "paused"
	wasRunning := state == "running" || wasPaused || state == "restarting"
	if wasRunning && base.Host.AutoRemove {
		// Stopping an auto-remove (--rm) container deletes it and its
		// anonymous volumes, so there would be nothing to roll back to.
		return "", nil, &RecreateError{Step: "check", Err: NewError(ErrConflict,
			"the container was started with auto-remove (--rm): stopping it would delete it, so it cannot be edited while it runs")}
	}
	var warnings []string
	deps, err := dependants(ctx, api, oldID, oldName)
	if err != nil {
		return "", nil, &RecreateError{Step: "check", Err: err}
	}
	if len(deps) > 0 {
		if !opts.Force {
			return "", nil, &RecreateError{Step: "check", Err: &DependantsError{Names: deps}}
		}
		warnings = append(warnings, "these containers depend on the old container and need to be recreated or restarted: "+strings.Join(deps, ", "))
	}

	if opts.Pull != nil {
		if err := opts.Pull(ctx, spec.Image); err != nil {
			return "", nil, &RecreateError{Step: "pull " + spec.Image, Err: err}
		}
	}

	ctx = context.WithoutCancel(ctx)
	// restoreState starts (and pauses) the old container again as it was.
	restoreState := func() error {
		var errs []error
		if wasRunning {
			if err := api.ContainerAction(ctx, oldID, Start); err != nil {
				return fmt.Errorf("start: %w", err)
			}
		}
		if wasPaused {
			if err := api.ContainerAction(ctx, oldID, Pause); err != nil {
				errs = append(errs, fmt.Errorf("pause: %w", err))
			}
		}
		return errors.Join(errs...)
	}

	if wasPaused {
		if err := api.ContainerAction(ctx, oldID, Unpause); err != nil {
			return "", nil, &RecreateError{Step: "unpause", Err: err}
		}
	}
	if wasRunning {
		if err := api.ContainerAction(ctx, oldID, Stop); err != nil {
			e := &RecreateError{Step: "stop", Err: err, touched: true}
			// The engine may finish the stop anyway (a timeout, or a lost
			// connection to an agent host), so wait until it has, then start
			// the container again; starting one that runs changes nothing.
			if serr := settleStop(ctx, api, oldID, stopTimeoutOf(base)); serr != nil {
				e.RestoreErr, e.KeptAs, e.unknown = serr, oldName, true
			} else if rerr := restoreState(); rerr != nil {
				e.RestoreErr, e.KeptAs = rerr, oldName
			}
			return "", nil, e
		}
	}
	tmpName := oldName + recreateMarker + randomHex(4)
	if err := api.RenameContainer(ctx, oldID, tmpName); err != nil {
		e := &RecreateError{Step: "rename", Err: err, touched: true}
		if rerr := restoreState(); rerr != nil {
			e.RestoreErr, e.KeptAs = rerr, oldName
		}
		return "", nil, e
	}

	rollback := func(step, newID string, err error) error {
		e := &RecreateError{Step: step, Err: err, touched: true}
		var errs []error
		if newID != "" {
			if rerr := api.RemoveContainer(ctx, newID, true, false); rerr != nil {
				errs = append(errs, fmt.Errorf("remove new container: %w", rerr))
			}
		}
		if rerr := api.RenameContainer(ctx, oldID, oldName); rerr != nil {
			errs = append(errs, fmt.Errorf("rename back: %w", rerr))
			e.KeptAs = tmpName
		} else {
			e.KeptAs = oldName
		}
		if serr := restoreState(); serr != nil {
			errs = append(errs, serr)
		}
		e.RestoreErr = errors.Join(errs...)
		return e
	}

	newID, createWarnings, err := api.CreateContainer(ctx, req)
	if err != nil {
		return "", nil, rollback("create", "", err)
	}
	warnings = append(warnings, createWarnings...)
	nets := make([]string, 0, len(extra))
	for k := range extra {
		nets = append(nets, k)
	}
	sort.Strings(nets)
	for _, k := range nets {
		if err := api.ConnectEndpoint(ctx, k, newID, extra[k]); err != nil {
			return "", nil, rollback("connect "+k, newID, err)
		}
	}
	if wasRunning {
		if err := api.ContainerAction(ctx, newID, Start); err != nil {
			return "", nil, rollback("start", newID, err)
		}
		if opts.Verify != nil {
			if err := opts.Verify(ctx, newID); err != nil {
				return "", nil, rollback("verify", newID, err)
			}
		}
	}
	if wasPaused {
		if err := api.ContainerAction(ctx, newID, Pause); err != nil {
			warnings = append(warnings, "the old container was paused, but the new one could not be paused and is running: "+err.Error())
		}
	}
	if err := api.RemoveContainer(ctx, oldID, true, false); err != nil {
		warnings = append(warnings, fmt.Sprintf("the old container could not be removed and is kept as %s: %v", tmpName, err))
	}
	return newID, warnings, nil
}

// How long settleStop waits beyond the container's own stop timeout, at
// most, and how often it asks. Variables for tests.
var (
	stopSettleMargin = 5 * time.Second
	stopSettleMax    = 2 * time.Minute
	stopSettlePoll   = 500 * time.Millisecond
)

// stopTimeoutOf is how long the engine waits before it kills the container
// of req on a stop (negative: for ever).
func stopTimeoutOf(req CreateRequest) time.Duration {
	if req.Config != nil && req.Config.StopTimeout != nil {
		return time.Duration(*req.Config.StopTimeout) * time.Second
	}
	return 10 * time.Second // the engine's default
}

// settleStop waits after a failed stop until the container has stopped, or
// until a stop still in progress must have ended (its timeout and a
// margin). An error means the state is not known: the engine did not answer
// at the end, or the stop may take longer than stopSettleMax.
func settleStop(ctx context.Context, api API, id string, timeout time.Duration) error {
	wait := timeout + stopSettleMargin
	bounded := timeout >= 0 && wait <= stopSettleMax
	if !bounded {
		wait = stopSettleMax
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	tick := time.NewTicker(stopSettlePoll)
	defer tick.Stop()
	for {
		d, err := api.InspectContainer(ctx, id)
		switch {
		case errors.Is(err, ErrNotFound):
			return err
		case err == nil && (d.Summary.State == "exited" || d.Summary.State == "dead" || d.Summary.State == "created"):
			return nil
		}
		select {
		case <-tick.C:
			continue
		case <-ctx.Done():
		}
		switch {
		case err != nil:
			return fmt.Errorf("inspect: %w", err)
		case !bounded:
			return errors.New("the engine may still be stopping it")
		}
		return nil // it runs, and no stop is in progress any more
	}
}

// dependants lists the other containers that use container (id, name)
// through a container: network mode, VolumesFrom or links.
func dependants(ctx context.Context, api API, id, name string) ([]string, error) {
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	refersTo := func(ref string) bool {
		ref = strings.TrimPrefix(ref, "/")
		return ref != "" && (ref == name || ref == id || (len(ref) >= 12 && strings.HasPrefix(id, ref)))
	}
	var out []string
	for _, c := range list {
		if c.ID == id {
			continue
		}
		req, err := api.CreateRequestOf(ctx, c.ID)
		if err != nil || req.Host == nil {
			continue // gone in the meantime, or not inspectable: not a dependant we can name
		}
		h := req.Host
		dep := false
		if m := string(h.NetworkMode); strings.HasPrefix(m, "container:") && refersTo(strings.TrimPrefix(m, "container:")) {
			dep = true
		}
		for _, v := range h.VolumesFrom {
			if src, _, _ := strings.Cut(v, ":"); refersTo(src) {
				dep = true
			}
		}
		for _, l := range h.Links {
			if src, _, _ := strings.Cut(l, ":"); refersTo(src) {
				dep = true
			}
		}
		if dep {
			out = append(out, cmp.Or(c.Name, shortID(c.ID)))
		}
	}
	sort.Strings(out)
	return out, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}
