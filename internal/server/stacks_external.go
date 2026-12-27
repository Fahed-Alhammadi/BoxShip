package server

// External stacks (Milestone 4, area B2): compose projects on a host that
// BoxShip does not manage. They are read, started, stopped and
// removed through the engine API (containers, networks and volumes with the
// project label), so they need no files and work with any agent version.
// BoxShip's own project is protected.

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// ExternalStackDetailJSON is GET /api/hosts/{h}/external-stacks/{project}.
type ExternalStackDetailJSON struct {
	ExternalStackJSON
	ConfigFiles []string                  `json:"configFiles"`
	EnvFile     string                    `json:"envFile"`
	Containers  []docker.ContainerSummary `json:"containers"`
}

// externalFailure is one container, network or volume an operation could
// not handle.
type externalFailure struct {
	Kind  string `json:"kind"` // container, network, volume
	Name  string `json:"name"`
	Error string `json:"error"`
}

type externalResult struct {
	Failed []externalFailure `json:"failed"`
}

// externalTarget is a resolved external project.
type externalTarget struct {
	h          hosts.Host
	api        docker.API
	project    string
	containers []docker.ContainerSummary // oldest first
	protected  bool
}

// externalSetup resolves {project} on an online host: it must have
// containers and no stack record. On failure the answer is written.
func (s *server) externalSetup(w http.ResponseWriter, r *http.Request) (externalTarget, bool) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return externalTarget{}, false
	}
	project, err := urlParam(r, "project")
	if err != nil || !validate.StackName(project) {
		writeError(w, http.StatusNotFound, "external stack not found")
		return externalTarget{}, false
	}
	if h.Status != hosts.Online {
		writeError(w, http.StatusServiceUnavailable, h.Error)
		return externalTarget{}, false
	}
	if _, err := s.Store.StackByName(r.Context(), h.ID, project); err == nil {
		writeError(w, http.StatusNotFound, "external stack not found: "+project+" is a BoxShip stack")
		return externalTarget{}, false
	} else if !errors.Is(err, store.ErrNotFound) {
		s.writeStackError(w, err)
		return externalTarget{}, false
	}
	list, err := api.ListContainers(r.Context(), true)
	if err != nil {
		writeDockerError(w, err, "host")
		return externalTarget{}, false
	}
	var cs []docker.ContainerSummary
	for _, c := range list {
		if c.ComposeProject == project {
			cs = append(cs, c)
		}
	}
	if len(cs) == 0 {
		writeError(w, http.StatusNotFound, "external stack not found")
		return externalTarget{}, false
	}
	slices.SortStableFunc(cs, func(a, b docker.ContainerSummary) int { return a.Created.Compare(b.Created) })
	return externalTarget{h: h, api: api, project: project, containers: cs, protected: ownProjects(h, list)[project]}, true
}

// refuseProtected writes 409 for BoxShip's own project.
func refuseProtected(w http.ResponseWriter, t externalTarget) bool {
	if t.protected {
		writeError(w, http.StatusConflict, stackOwnProjectMessage)
		return true
	}
	return false
}

// projectLabels returns the working dir, config files and env file that
// compose recorded on the project's containers (first container that has
// them).
func projectLabels(cs []docker.ContainerSummary) (workingDir string, configFiles []string, envFile string) {
	for _, c := range cs {
		if workingDir == "" {
			workingDir = c.Labels[stacks.LabelWorkingDir]
		}
		if configFiles == nil {
			if v := c.Labels[stacks.LabelConfigFiles]; v != "" {
				for _, f := range strings.Split(v, ",") {
					if f = strings.TrimSpace(f); f != "" {
						configFiles = append(configFiles, f)
					}
				}
			}
		}
		if envFile == "" {
			envFile = c.Labels[stacks.LabelEnvFile]
		}
	}
	if configFiles == nil {
		configFiles = []string{}
	}
	return workingDir, configFiles, envFile
}

func (s *server) handleExternalGet(w http.ResponseWriter, r *http.Request) {
	t, ok := s.externalSetup(w, r)
	if !ok {
		return
	}
	wd, files, envFile := projectLabels(t.containers)
	sum := externalJSON(t.project, t.containers, t.protected)
	sum.WorkingDir = wd
	writeJSON(w, http.StatusOK, ExternalStackDetailJSON{
		ExternalStackJSON: sum, ConfigFiles: files, EnvFile: envFile, Containers: t.containers,
	})
}

// handleExternalAction starts (oldest container first) or stops (newest
// first) the project's containers.
func (s *server) handleExternalAction(a docker.Action) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := s.externalSetup(w, r)
		if !ok || refuseProtected(w, t) {
			return
		}
		cs := slices.Clone(t.containers)
		if a == docker.Stop {
			slices.Reverse(cs)
		}
		res := externalResult{Failed: []externalFailure{}}
		for _, c := range cs {
			if (a == docker.Start && c.State == "running") || (a == docker.Stop && c.State != "running" && c.State != "paused" && c.State != "restarting") {
				continue
			}
			if err := t.api.ContainerAction(r.Context(), c.ID, a); err != nil {
				res.Failed = append(res.Failed, externalFailure{Kind: "container", Name: c.Name, Error: err.Error()})
			}
		}
		s.Logger.Info("external stack "+string(a), "project", t.project, "host", t.h.ID, "failed", len(res.Failed))
		writeExternalResult(w, res, len(cs))
	}
}

// writeExternalResult answers 200 with the failures, or 502 when nothing
// worked.
func writeExternalResult(w http.ResponseWriter, res externalResult, attempted int) {
	if attempted > 0 && len(res.Failed) >= attempted {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": fmt.Sprintf("the engine refused: %s", res.Failed[0].Error), "failed": res.Failed,
		})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleExternalDelete force-removes the project's containers, then its
// networks, then (volumes=1) its volumes: only objects carrying the
// project's label.
func (s *server) handleExternalDelete(w http.ResponseWriter, r *http.Request) {
	t, ok := s.externalSetup(w, r)
	if !ok || refuseProtected(w, t) {
		return
	}
	release, ok := s.lockStack(t.h.ID, t.project)
	if !ok {
		writeStackBusy(w, s.stackBusyReason(t.h.ID, t.project))
		return
	}
	defer release()
	// Again under the lock: it may have been adopted and deployed, or one of
	// its containers replaced.
	if t, ok = s.externalSetup(w, r); !ok || refuseProtected(w, t) {
		return
	}
	ctx := r.Context()
	res := externalResult{Failed: []externalFailure{}}
	for _, c := range t.containers {
		if err := t.api.RemoveContainer(ctx, c.ID, true, false); err != nil && !errors.Is(err, docker.ErrNotFound) {
			res.Failed = append(res.Failed, externalFailure{Kind: "container", Name: c.Name, Error: err.Error()})
		}
	}
	attempted := len(t.containers)
	if nets, err := t.api.ListNetworks(ctx); err != nil {
		res.Failed = append(res.Failed, externalFailure{Kind: "network", Name: "*", Error: err.Error()})
	} else {
		for _, n := range nets {
			if n.Labels[stacks.LabelProject] != t.project || n.Predefined {
				continue
			}
			attempted++
			if err := t.api.RemoveNetwork(ctx, n.ID); err != nil && !errors.Is(err, docker.ErrNotFound) {
				res.Failed = append(res.Failed, externalFailure{Kind: "network", Name: n.Name, Error: err.Error()})
			}
		}
	}
	if r.URL.Query().Get("volumes") == "1" {
		if vols, err := t.api.ListVolumes(ctx); err != nil {
			res.Failed = append(res.Failed, externalFailure{Kind: "volume", Name: "*", Error: err.Error()})
		} else {
			for _, v := range vols {
				if v.Labels[stacks.LabelProject] != t.project {
					continue
				}
				attempted++
				if err := t.api.RemoveVolume(ctx, v.Name, false); err != nil && !errors.Is(err, docker.ErrNotFound) {
					res.Failed = append(res.Failed, externalFailure{Kind: "volume", Name: v.Name, Error: err.Error()})
				}
			}
		}
	}
	s.Logger.Info("external stack removed", "project", t.project, "host", t.h.ID, "failed", len(res.Failed))
	writeExternalResult(w, res, attempted)
}
