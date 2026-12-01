package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// rawEngineJSON returns the engine's own JSON for an "Inspect" view, or
// null when there is none.
func rawEngineJSON(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("null")
	}
	return b
}

// volumeUsers maps volume names to the names of the containers (running or
// not) that mount them.
func volumeUsers(ctx context.Context, api docker.API) (map[string][]string, error) {
	list, err := api.ListContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	users := map[string][]string{}
	for _, c := range list {
		for _, m := range c.Mounts {
			if m.Type == "volume" && m.Name != "" && !slices.Contains(users[m.Name], c.Name) {
				users[m.Name] = append(users[m.Name], c.Name)
			}
		}
	}
	for _, names := range users {
		slices.Sort(names)
	}
	return users, nil
}

func (s *server) handleListVolumes(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	list, err := api.ListVolumes(r.Context())
	if err != nil {
		writeDockerError(w, err, "volume")
		return
	}
	users, err := volumeUsers(r.Context(), api)
	if err != nil {
		writeDockerError(w, err, "volume")
		return
	}
	if list == nil {
		list = []docker.VolumeSummary{}
	}
	for i := range list {
		list[i].UsedBy = usedBy(users, list[i].Name)
	}
	writeJSON(w, http.StatusOK, list)
}

func usedBy(users map[string][]string, name string) []string {
	if u := users[name]; u != nil {
		return u
	}
	return []string{}
}

type volumeDetailJSON struct {
	docker.VolumeSummary
	Raw json.RawMessage `json:"raw"`
}

func (s *server) handleInspectVolume(w http.ResponseWriter, r *http.Request) {
	name, ok := volumeParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	d, err := api.InspectVolume(r.Context(), name)
	if err != nil {
		writeDockerError(w, err, "volume")
		return
	}
	users, err := volumeUsers(r.Context(), api)
	if err != nil {
		writeDockerError(w, err, "volume")
		return
	}
	d.Summary.UsedBy = usedBy(users, d.Summary.Name)
	writeJSON(w, http.StatusOK, volumeDetailJSON{VolumeSummary: d.Summary, Raw: rawEngineJSON(d.Raw)})
}

func (s *server) handleCreateVolume(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	var c docker.VolumeCreate
	if !decodeJSON(w, r, maxSpecBody, &c) {
		return
	}
	if c.Name != "" && !validate.VolumeName(c.Name) {
		writeFieldError(w, "name", "name must start with a letter or digit and use only letters, digits, '_', '.' and '-' (at most 255)")
		return
	}
	if c.Driver == "" {
		c.Driver = "local"
	}
	if !validate.VolumeDriver(c.Driver) {
		writeFieldError(w, "driver", "invalid driver name")
		return
	}
	if k, err := validate.Labels(c.DriverOpts); err != nil {
		writeFieldError(w, "driverOpts."+k, err.Error())
		return
	}
	if k, err := validate.Labels(c.Labels); err != nil {
		writeFieldError(w, "labels."+k, err.Error())
		return
	}
	v, err := api.CreateVolume(r.Context(), c)
	if err != nil {
		writeDockerError(w, err, "volume")
		return
	}
	if v.UsedBy == nil {
		v.UsedBy = []string{}
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *server) handleRemoveVolume(w http.ResponseWriter, r *http.Request) {
	name, ok := volumeParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	if err := api.RemoveVolume(r.Context(), name, truthy(r.URL.Query().Get("force"))); err != nil {
		writeDockerError(w, err, "volume")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handlePruneVolumes(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	var body struct {
		All bool `json:"all"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	rep, err := api.PruneVolumes(r.Context(), body.All)
	if err != nil {
		writeDockerError(w, err, "volume")
		return
	}
	if rep.Deleted == nil {
		rep.Deleted = []string{}
	}
	writeJSON(w, http.StatusOK, rep)
}
