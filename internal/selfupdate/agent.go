package selfupdate

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Agent updates: the server orchestrates them through the agent host's
// engine (the tunnel's docker stream), with the same updater helper as the
// server's, started on that host. No agent endpoint is involved except
// /agent/v1/info for the socket's group.

// Agent update timings; tests shorten them.
var (
	agentPoll = 2 * time.Second // between two looks while the agent restarts
	// agentWait is how long the server waits for the helper on an agent
	// host: the health wait plus a minute.
	agentWait = func(health time.Duration) time.Duration { return health + time.Minute }
)

// Reasons an agent cannot be updated (AgentUpdate.Reason).
const (
	reasonOffline     = "offline"
	reasonUpToDate    = "already on the target version"
	reasonNoContainer = "the agent does not run in a container (or its container could not be identified)"
)

// agentSocketDefault is the agent's Docker socket when BOXSHIP_DOCKER_HOST is
// not set (the Dockerfile's default).
const agentSocketDefault = "unix:///var/run/docker.sock"

// agentPlan is what an agent update needs to know about one agent host.
type agentPlan struct {
	row     AgentUpdate
	api     docker.API
	selfID  string
	imageID string
	ref     reference.NamedTagged
	source  string // the agent image's source label
	socket  string // host path of the agent's socket bind
	digest  string // the target digest
	oldCLI  bool   // a 0.x agent: its image has no self-update command
}

// agentRows is SystemUpdate.Agents: every agent host, by name.
func (o *Orchestrator) agentRows(ctx context.Context, si selfInfo) []AgentUpdate {
	hs := o.agentHosts(ctx)
	rows := make([]AgentUpdate, len(hs))
	ok := make([]bool, len(hs))
	sem := make(chan struct{}, 4) // agents looked at in parallel
	var wg sync.WaitGroup
	for i, h := range hs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			_, api, err := o.cfg.Hosts.Get(ctx, h.ID)
			if err != nil {
				return
			}
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			p := o.agentPlan(pctx, h, api, si)
			cancel()
			p.row.LastJob = o.lastJob(ctx, updates.JobAgent, h.ID)
			rows[i], ok[i] = p.row, true
		}()
	}
	wg.Wait()
	out := []AgentUpdate{}
	for i := range rows {
		if ok[i] {
			out = append(out, rows[i])
		}
	}
	return out
}

// agentHosts returns the agent hosts, sorted by name.
func (o *Orchestrator) agentHosts(ctx context.Context) []hosts.Host {
	var out []hosts.Host
	for _, h := range o.cfg.Hosts.List(ctx) {
		if h.Kind == hosts.KindAgent {
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b hosts.Host) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID)) })
	return out
}

// agentPlan finds out whether and to what the agent of h can be updated.
func (o *Orchestrator) agentPlan(ctx context.Context, h hosts.Host, api docker.API, si selfInfo) agentPlan {
	p := agentPlan{api: api, row: AgentUpdate{HostID: h.ID, Name: h.Name, Status: string(h.Status)}}
	if h.Agent != nil {
		p.row.Version = h.Agent.Version
	}
	no := func(reason string) agentPlan {
		p.row.CanUpdate, p.row.Reason = false, reason
		return p
	}
	if h.Status != hosts.Online {
		return no(reasonOffline)
	}
	if h.SelfContainerID == "" {
		return no(reasonNoContainer)
	}
	d, err := api.InspectContainer(ctx, h.SelfContainerID)
	if err != nil || d.Summary.ID != h.SelfContainerID {
		return no("the agent's container could not be inspected")
	}
	p.selfID, p.imageID = d.Summary.ID, d.Summary.ImageID
	p.row.ImageID = p.imageID

	// The agent's socket: BOXSHIP_DOCKER_HOST from its environment (nothing
	// else is read from it), and the bind that provides it.
	dockerHost := agentSocketDefault
	if req, err := api.CreateRequestOf(ctx, p.selfID); err == nil && req.Config != nil {
		for _, e := range req.Config.Env {
			if v, ok := strings.CutPrefix(e, "BOXSHIP_DOCKER_HOST="); ok && strings.TrimSpace(v) != "" {
				dockerHost = strings.TrimSpace(v)
			}
		}
	}
	path, ok := strings.CutPrefix(dockerHost, "unix://")
	if !ok || path == "" {
		return no("the agent reaches its Docker engine over TCP: there is no socket to give the updater")
	}
	for _, m := range d.Summary.Mounts {
		if m.Type == "bind" && m.Destination == path && validate.AbsPath(m.Source) {
			p.socket = m.Source
		}
	}
	if p.socket == "" {
		return no("the Docker socket is not mounted into the agent's container")
	}

	ref, err := validate.UpdateRef(d.ImageRef)
	if err != nil {
		return no("the agent was started from an image ID or a digest, not from a tag")
	}
	p.ref = ref
	meta, err := api.ImageMeta(ctx, p.imageID)
	if err != nil || meta.ID != p.imageID {
		return no("the agent's image could not be inspected")
	}
	if !IsBoxShipImage(meta.Labels) {
		return no("the agent does not run a BoxShip image")
	}
	p.source = meta.Labels[LabelImageSource]

	// The target: the server's own image when the agent runs the same
	// repository (normal case); otherwise the agent tag's own newer image.
	if si.ref != nil && ref.Name() == si.ref.Name() {
		if si.digest == "" {
			return no("the server's own image has no registry digest to install on agents")
		}
		p.digest = si.digest
	} else {
		var c updates.Check
		var found bool
		if o.cfg.Checker != nil {
			c, found = o.cfg.Checker.Result(h.ID, ref.String(), p.imageID)
		}
		if !found || !c.Status.HasUpdate() || !validate.Digest(c.RemoteDigest) {
			return no("the agent runs a different image repository than the server, and no newer image of its own was found")
		}
		p.digest = c.RemoteDigest
	}
	if av, sv := strings.TrimPrefix(p.row.Version, "v"), o.version(); validVersion(av) && validVersion(sv) {
		if c, ok := validate.CompareVersions(av, sv); ok && c > 0 {
			return no("the agent is newer than the server: update the server first")
		}
	}
	if repoDigest(meta.RepoDigests, ref.Name()) == p.digest {
		return no(reasonUpToDate)
	}
	if m, err := api.ImageMeta(ctx, ref.Name()+"@"+p.digest); err == nil && repoDigest(m.RepoDigests, ref.Name()) == p.digest {
		p.row.TargetImageID = m.ID
		if m.ID == p.imageID {
			return no(reasonUpToDate)
		}
	}
	av := strings.TrimPrefix(p.row.Version, "v")
	c, ok := validate.CompareVersions(av, "1.0.0")
	p.oldCLI = !ok || c < 0
	p.row.CanUpdate = true
	return p
}

// UpdateAgent updates the agent of hostID to digest ("" = the target the
// status shows: normally the server's own image). The job ends when the
// helper on the agent host has finished and its result was read.
func (o *Orchestrator) UpdateAgent(ctx context.Context, j *updates.JobHandle, hostID, digest string) error {
	status, err := o.updateAgent(ctx, j, hostID, digest)
	j.Finish(status, err)
	return err
}

// UpdateAllAgents updates every online agent whose image differs from its
// target, by name, one at a time, and stops at the first failure.
func (o *Orchestrator) UpdateAllAgents(ctx context.Context, j *updates.JobHandle) error {
	si := o.self(ctx)
	var items []updates.JobItem
	var reasons []string
	for _, h := range o.agentHosts(ctx) {
		it := updates.JobItem{Kind: updates.JobAgent, Target: h.Name, HostID: h.ID}
		reason := reasonOffline
		if h.Status == hosts.Online {
			_, api, err := o.cfg.Hosts.Get(ctx, h.ID)
			if err != nil {
				continue
			}
			p := o.agentPlan(ctx, h, api, si)
			if p.row.Reason == reasonUpToDate {
				continue
			}
			reason = p.row.Reason
		}
		if reason != "" {
			it.Status = updates.JobSkipped
		}
		items = append(items, it)
		reasons = append(reasons, reason)
	}
	j.SetItems(items)
	for i, r := range reasons {
		if r != "" {
			j.SetItem(i, updates.JobSkipped, errors.New(r))
		}
	}
	pending := 0
	for _, r := range reasons {
		if r == "" {
			pending++
		}
	}
	if pending == 0 {
		j.Log(updates.LevelInfo, "No agent needs an update")
		j.Finish(updates.JobDone, nil)
		return nil
	}
	j.Log(updates.LevelInfo, "Updating %d agent(s), one at a time; the first failure stops the rest", pending)
	for i, it := range items {
		if reasons[i] != "" {
			continue
		}
		j.SetItem(i, updates.JobRunning, nil)
		j.Log(updates.LevelInfo, "Agent %s", it.Target)
		status, err := o.updateAgent(ctx, j, it.HostID, "")
		j.SetItem(i, status, err)
		if status != updates.JobDone {
			for k := i + 1; k < len(items); k++ {
				if reasons[k] == "" {
					j.SetItem(k, updates.JobSkipped, errors.New("not started after the failure of "+it.Target))
				}
			}
			err = fmt.Errorf("%s: %w", it.Target, cmp.Or(err, errors.New("failed")))
			j.Finish(status, err)
			return err
		}
	}
	j.Finish(updates.JobDone, nil)
	return nil
}

// updateAgent runs one agent update and returns its final status (it does
// not finish j).
func (o *Orchestrator) updateAgent(ctx context.Context, j *updates.JobHandle, hostID, digest string) (updates.JobStatus, error) {
	fail := func(err error) (updates.JobStatus, error) {
		j.Log(updates.LevelError, "%s", err.Error())
		return updates.JobFailed, err
	}
	if digest != "" && !validate.Digest(digest) {
		return fail(errors.New("invalid digest"))
	}
	h, api, err := o.cfg.Hosts.Get(ctx, hostID)
	if err != nil {
		return fail(fmt.Errorf("host %s: %w", hostID, err))
	}
	if h.Kind != hosts.KindAgent {
		return fail(errors.New("not an agent host"))
	}
	si := o.self(ctx)
	p := o.agentPlan(ctx, h, api, si)
	if !p.row.CanUpdate {
		if p.row.Reason == reasonUpToDate {
			j.Log(updates.LevelInfo, "The agent on %s is already up to date", h.Name)
			return updates.JobDone, nil
		}
		return fail(fmt.Errorf("the agent on %s cannot be updated: %s", h.Name, p.row.Reason))
	}
	if digest != "" && digest != p.digest {
		return fail(errors.New("only the version shown for this agent can be installed: check again"))
	}
	j.Log(updates.LevelInfo, "Updating the agent on %s (%s) to %s", h.Name, p.ref.String(), p.digest)
	meta, err := o.fetch(ctx, j, api, hostID, p.ref, p.digest, p.source)
	if err != nil {
		return fail(err)
	}
	if meta.ID == p.imageID {
		j.Log(updates.LevelInfo, "The agent already runs this image")
		return updates.JobDone, nil
	}
	newVersion, _ := validate.VersionLabel(meta.Labels[LabelImageVersion])
	if cur := strings.TrimPrefix(p.row.Version, "v"); validVersion(cur) {
		if c, ok := validate.CompareVersions(newVersion, cur); !ok || c <= 0 {
			return fail(fmt.Errorf("the new image is version %s, which is not newer than the agent's %s", newVersion, cur))
		}
	} else {
		j.Log(updates.LevelWarn, "The agent's version (%s) is not a release version: installing %s without a version comparison",
			cmp.Or(p.row.Version, "unknown"), newVersion)
	}
	args := Args{
		Kind: KindAgent, Target: p.selfID, OldImage: p.imageID, NewImage: meta.ID, Ref: p.ref.String(),
		RollbackTag: validate.RollbackTag(KindAgent, "", ""), Job: j.ID(), Timeout: o.helperTimeout(),
	}
	if err := args.Validate(); err != nil {
		return fail(fmt.Errorf("updater arguments: %w", err))
	}
	helperImage := p.imageID
	if p.oldCLI {
		// 0.x agents have no self-update command: the new image runs the
		// helper.
		helperImage = meta.ID
	}
	gid := o.agentSocketGID(ctx, hostID)
	if err := CheckHelperInputs(helperImage, p.socket, gid); err != nil {
		return fail(err)
	}
	if err := checkNoHelper(ctx, api, p.selfID); err != nil {
		return fail(err)
	}
	if err := api.TagImage(ctx, p.imageID, args.RollbackTag); err != nil {
		return fail(fmt.Errorf("keep the current image as %s: %w", args.RollbackTag, err))
	}
	helperID, err := o.startHelper(ctx, api, args, helperImage, p.socket, gid)
	if err != nil {
		return fail(err)
	}
	j.Log(updates.LevelInfo, "The updater runs on %s; the agent restarts and reconnects", h.Name)

	res, err := o.waitAgentHelper(ctx, hostID, helperID, agentWait(args.Timeout))
	if err == nil && (res.Job != j.ID() || res.OldID != p.selfID) {
		err = errors.New("the updater's result is for another update")
	}
	status, text := resultStatus(res, err)
	if err != nil && errors.Is(err, errAgentGone) {
		status, text = updates.JobFailed, "the agent has not reconnected; check the host (the updater restores the previous agent on its own when the new one is not healthy)"
	} else if status != updates.JobDone && ctx.Err() == nil {
		// The helper has exited: make sure the tag is not left on the
		// unverified image (a helper that died half way).
		if hh, hapi, gerr := o.cfg.Hosts.Get(ctx, hostID); gerr == nil && hh.Status == hosts.Online {
			text += ensureTag(ctx, hapi, args)
		}
	}
	switch status {
	case updates.JobDone:
		prev := o.putRollback(ctx, hostID, store.RollbackAgent, args, p.digest)
		if hh, hapi, gerr := o.cfg.Hosts.Get(ctx, hostID); gerr == nil && hh.Status == hosts.Online {
			o.dropUnkept(ctx, hapi, hostID, store.RollbackAgent, prev)
		}
		j.Log(updates.LevelInfo, "The agent on %s runs the new version", h.Name)
		return updates.JobDone, nil
	case updates.JobRolledBack:
		j.Log(updates.LevelWarn, "%s", text)
	default:
		j.Log(updates.LevelError, "%s", text)
	}
	return status, errors.New(text)
}

// errAgentGone: the agent did not come back in time.
var errAgentGone = errors.New("the agent has not reconnected")

// waitAgentHelper waits until the helper on hostID has exited (the agent
// restarts in between, so the host's API is looked up again each time),
// reads its result and removes it.
func (o *Orchestrator) waitAgentHelper(ctx context.Context, hostID, helperID string, limit time.Duration) (Result, error) {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	for {
		h, api, err := o.cfg.Hosts.Get(ctx, hostID)
		if err == nil && h.Status == hosts.Online {
			d, ierr := api.InspectContainer(ctx, helperID)
			if ierr == nil {
				st := cmp.Or(d.State.Status, d.Summary.State)
				if st == "exited" || st == "dead" {
					res, rerr := readResult(ctx, api, helperID)
					if err := api.RemoveContainer(context.WithoutCancel(ctx), helperID, true, false); err != nil {
						o.cfg.Logger.Warn("remove updater container", "host", hostID, "err", err)
					}
					return res, rerr
				}
			} else if errors.Is(ierr, docker.ErrNotFound) {
				return Result{}, errors.New("the updater container is gone")
			}
		}
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-deadline.C:
			return Result{}, errAgentGone
		case <-time.After(agentPoll):
		}
	}
}

// agentSocketGID asks the agent (GET /agent/v1/info) for its socket's
// group; 0 when unknown (older agents do not report it).
func (o *Orchestrator) agentSocketGID(ctx context.Context, hostID string) int {
	if o.agentHTTP == nil {
		return 0
	}
	client, ok := o.agentHTTP(hostID)
	if !ok {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://agent/agent/v1/info", nil)
	if err != nil {
		return 0
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0
	}
	var info struct {
		SocketGID int64 `json:"socketGid"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info) != nil ||
		info.SocketGID < 0 || info.SocketGID > math.MaxInt32 {
		return 0
	}
	return int(info.SocketGID)
}
