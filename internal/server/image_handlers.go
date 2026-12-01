package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

func (s *server) handleListImages(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	images, err := api.ListImages(r.Context())
	if err != nil {
		writeDockerError(w, err, "image")
		return
	}
	// "In use" counts containers in any state, by image ID.
	containers, err := api.ListContainers(r.Context(), true)
	if err != nil {
		writeDockerError(w, err, "container")
		return
	}
	uses := make(map[string]int)
	for _, c := range containers {
		if c.ImageID != "" {
			uses[c.ImageID]++
		}
	}
	for i := range images {
		img := &images[i]
		img.Containers = uses[img.ID]
		img.InUse = img.Containers > 0
		img.Dangling = len(img.RepoTags) == 0
		if img.RepoTags == nil {
			img.RepoTags = []string{}
		}
		if img.RepoDigests == nil {
			img.RepoDigests = []string{}
		}
	}
	if images == nil {
		images = []docker.ImageSummary{}
	}
	writeJSON(w, http.StatusOK, images)
}

func (s *server) handleInspectImage(w http.ResponseWriter, r *http.Request) {
	id, ok := imageParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	raw, err := api.InspectImage(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "image")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *server) handleImageHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := imageParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	items, err := api.ImageHistory(r.Context(), id)
	if err != nil {
		writeDockerError(w, err, "image")
		return
	}
	if items == nil {
		items = []docker.HistoryItem{}
	}
	writeJSON(w, http.StatusOK, items)
}

// tagParam parses a tag reference from a body or query into the engine's
// short form ("nginx" → "nginx:latest", "docker.io/library/x:1" → "x:1").
func tagParam(s string) (string, error) {
	ref, err := validate.TagRef(s)
	if err != nil {
		return "", err
	}
	return reference.FamiliarString(ref), nil
}

func (s *server) handleTagImage(w http.ResponseWriter, r *http.Request) {
	id, ok := imageParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Ref string `json:"ref"`
	}
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	tag, err := tagParam(body.Ref)
	if err != nil {
		writeFieldError(w, "ref", err.Error())
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	if err := api.TagImage(r.Context(), id, tag); err != nil {
		writeDockerError(w, err, "image")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// imageInfo is the part of the engine's inspect JSON the handlers need.
type imageInfo struct {
	ID       string   `json:"Id"`
	RepoTags []string `json:"RepoTags"`
}

func inspectImageInfo(ctx context.Context, api docker.API, id string) (imageInfo, error) {
	raw, err := api.InspectImage(ctx, id)
	if err != nil {
		return imageInfo{}, err
	}
	var info imageInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return imageInfo{}, err
	}
	info.RepoTags = slices.DeleteFunc(info.RepoTags, func(t string) bool { return strings.HasPrefix(t, "<none>") })
	return info, nil
}

// handleRemoveImage removes the image, or with ?ref=<tag> only that tag
// (which must be one of the image's tags; removing the last tag removes the
// image, like `docker rmi <tag>`).
func (s *server) handleRemoveImage(w http.ResponseWriter, r *http.Request) {
	id, ok := imageParam(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var tag string
	if q.Has("ref") {
		var err error
		if tag, err = tagParam(q.Get("ref")); err != nil {
			writeFieldError(w, "ref", err.Error())
			return
		}
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	target := id
	if tag != "" {
		info, err := inspectImageInfo(r.Context(), api, id)
		if err != nil {
			writeDockerError(w, err, "image")
			return
		}
		if !slices.ContainsFunc(info.RepoTags, func(t string) bool { f, err := tagParam(t); return err == nil && f == tag }) {
			writeFieldError(w, "ref", "this image has no tag "+tag)
			return
		}
		target = tag
	}
	rep, err := api.RemoveImage(r.Context(), target, tag == "" && truthy(q.Get("force")))
	if err != nil {
		writeDockerError(w, err, "image")
		return
	}
	if rep.Untagged == nil {
		rep.Untagged = []string{}
	}
	if rep.Deleted == nil {
		rep.Deleted = []string{}
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *server) handlePruneImages(w http.ResponseWriter, r *http.Request) {
	var body struct {
		All bool `json:"all"`
	}
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	rep, err := api.PruneImages(r.Context(), body.All)
	if err != nil {
		writeDockerError(w, err, "image")
		return
	}
	if rep.Deleted == nil {
		rep.Deleted = []string{}
	}
	writeJSON(w, http.StatusOK, rep)
}

// shortImageID is the first 12 hex characters of an image ID.
func shortImageID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		id = id[:12]
	}
	return id
}

// handleExportImage streams `docker save` of the image as a tar download.
// All repo tags are saved, so they come back on import; an untagged image
// is saved by ID.
func (s *server) handleExportImage(w http.ResponseWriter, r *http.Request) {
	id, ok := imageParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	info, err := inspectImageInfo(r.Context(), api, id)
	if err != nil {
		writeDockerError(w, err, "image")
		return
	}
	short := shortImageID(info.ID)
	refs, name := info.RepoTags, short
	if len(refs) == 0 {
		refs = []string{info.ID}
	} else {
		name = validate.Filename(refs[0], short)
	}
	r, g := s.guardStream(r)
	defer g.stop()
	rc, err := api.SaveImages(r.Context(), refs)
	if err != nil {
		writeDockerError(w, err, "image")
		return
	}
	defer rc.Close()
	h := w.Header()
	h.Set("Content-Type", "application/x-tar")
	h.Set("Content-Disposition", `attachment; filename="`+name+`.tar"`)
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, rc); err != nil {
		if r.Context().Err() == nil {
			s.Logger.Warn("image export", "image", info.ID, "err", err)
		}
		// Reset the connection so the browser sees a failed download, not
		// a complete-looking truncated .tar.
		panic(http.ErrAbortHandler)
	}
}
