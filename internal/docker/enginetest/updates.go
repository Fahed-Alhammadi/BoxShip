package enginetest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// Milestone 6 additions: the registry's digest through the engine,
// image inspect and tag, pull by digest, a small container lifecycle
// (create, start, stop, rename, remove) and scripted logs, so updates and
// self-update run through the real SDK client and an agent tunnel.

// DistributionAnswer scripts GET /distribution/{ref}/json. A non-zero
// Status answers that status with Message; otherwise a descriptor with
// Digest (and Platforms "os/arch"). Body, when set, is sent as is (200).
type DistributionAnswer struct {
	Status    int
	Message   string
	Digest    string
	MediaType string
	Platforms []string
	Body      string
}

// DistCall is one recorded distribution request.
type DistCall struct {
	Ref  string // the reference in the path
	Auth string // the X-Registry-Auth header ("" = anonymous)
}

// Image is one image the engine knows.
type Image struct {
	ID          string // "sha256:…"
	RepoTags    []string
	RepoDigests []string
	Labels      map[string]string
}

// AddImage adds (or replaces, by ID) an image.
func (e *Engine) AddImage(img Image) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.images = slices.DeleteFunc(e.images, func(i Image) bool { return i.ID == img.ID })
	e.images = append(e.images, img)
}

// Images returns a copy of the images.
func (e *Engine) Images() []Image {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Image, 0, len(e.images))
	for _, i := range e.images {
		i.RepoTags = slices.Clone(i.RepoTags)
		i.RepoDigests = slices.Clone(i.RepoDigests)
		out = append(out, i)
	}
	return out
}

// Containers returns a copy of the containers.
func (e *Engine) Containers() []Container {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.containers)
}

// DistCalls returns every distribution request.
func (e *Engine) DistCalls() []DistCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.distCalls)
}

// Pulls returns every pull as "fromImage:tag" or "fromImage@digest".
func (e *Engine) Pulls() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.pulls)
}

// Tags returns every tag request as "<image> <repo>:<tag>".
func (e *Engine) Tags() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.tags)
}

func (e *Engine) updateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /distribution/{rest...}", e.distribution)
	mux.HandleFunc("GET /images/{rest...}", e.imageInspect)
	mux.HandleFunc("POST /images/{rest...}", e.imageTag)
	mux.HandleFunc("POST /containers/create", e.createContainer)
	mux.HandleFunc("POST /containers/{id}/{action}", e.containerAction)
	mux.HandleFunc("DELETE /containers/{id}", e.removeContainer)
}

func (e *Engine) distribution(w http.ResponseWriter, r *http.Request) {
	ref, ok := strings.CutSuffix(r.PathValue("rest"), "/json")
	if !ok {
		notFound(w, "route")
		return
	}
	e.mu.Lock()
	e.distCalls = append(e.distCalls, DistCall{Ref: ref, Auth: r.Header.Get("X-Registry-Auth")})
	a, scripted := e.Distribution[ref]
	e.mu.Unlock()
	switch {
	case !scripted:
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "manifest unknown: " + ref})
	case a.Status != 0:
		writeJSON(w, a.Status, map[string]string{"message": a.Message})
	case a.Body != "":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, a.Body)
	default:
		platforms := []map[string]string{}
		for _, p := range a.Platforms {
			os, arch, _ := strings.Cut(p, "/")
			platforms = append(platforms, map[string]string{"os": os, "architecture": arch})
		}
		mt := a.MediaType
		if mt == "" {
			mt = "application/vnd.oci.image.index.v1+json"
		}
		writeJSON(w, 200, map[string]any{
			"Descriptor": map[string]any{"mediaType": mt, "digest": a.Digest, "size": 1234},
			"Platforms":  platforms,
		})
	}
}

// findImage resolves an ID, a tag ("x" means "x:latest") or "repo@digest".
// Caller holds e.mu.
func (e *Engine) findImage(ref string) int {
	tagged := ref
	if !strings.Contains(ref, "@") && strings.LastIndex(ref, ":") <= strings.LastIndex(ref, "/") {
		tagged = ref + ":latest"
	}
	for i, img := range e.images {
		if img.ID == ref || strings.TrimPrefix(img.ID, "sha256:") == ref ||
			slices.Contains(img.RepoTags, tagged) || slices.Contains(img.RepoDigests, ref) {
			return i
		}
	}
	return -1
}

func (e *Engine) imageInspect(w http.ResponseWriter, r *http.Request) {
	ref, ok := strings.CutSuffix(r.PathValue("rest"), "/json")
	if !ok {
		notFound(w, "route")
		return
	}
	e.mu.Lock()
	i := e.findImage(ref)
	var img Image
	if i >= 0 {
		img = e.images[i]
	}
	e.mu.Unlock()
	if i < 0 {
		notFound(w, "image: "+ref)
		return
	}
	writeJSON(w, 200, map[string]any{
		"Id": img.ID, "RepoTags": orEmpty(img.RepoTags), "RepoDigests": orEmpty(img.RepoDigests),
		"Os": "linux", "Architecture": "amd64", "Config": map[string]any{"Labels": img.Labels},
	})
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (e *Engine) imageTag(w http.ResponseWriter, r *http.Request) {
	ref, ok := strings.CutSuffix(r.PathValue("rest"), "/tag")
	if !ok {
		notFound(w, "route")
		return
	}
	q := r.URL.Query()
	tag := q.Get("repo") + ":" + q.Get("tag")
	if q.Get("tag") == "" {
		tag = q.Get("repo") + ":latest"
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.findImage(ref)
	if i < 0 {
		notFound(w, "image: "+ref)
		return
	}
	e.tags = append(e.tags, e.images[i].ID+" "+tag)
	for j := range e.images {
		e.images[j].RepoTags = slices.DeleteFunc(e.images[j].RepoTags, func(t string) bool { return t == tag })
	}
	e.images[i].RepoTags = append(e.images[i].RepoTags, tag)
	w.WriteHeader(http.StatusCreated)
}

// recordPull records a pull and, for a pull by digest of a scripted
// RegistryImages entry, adds the image with "repo@digest".
func (e *Engine) recordPull(from, tag string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if strings.HasPrefix(tag, "sha256:") {
		ref := from + "@" + tag
		e.pulls = append(e.pulls, ref)
		img, ok := e.RegistryImages[tag]
		if !ok {
			return
		}
		if i := e.findImage(img.ID); i >= 0 {
			if !slices.Contains(e.images[i].RepoDigests, ref) {
				e.images[i].RepoDigests = append(e.images[i].RepoDigests, ref)
			}
			return
		}
		img.RepoTags = nil
		img.RepoDigests = append(slices.Clone(img.RepoDigests), ref)
		e.images = append(e.images, img)
		return
	}
	e.pulls = append(e.pulls, from+":"+tag)
}

func (e *Engine) createContainer(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	var cfg struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	}
	hostConfig := body["HostConfig"]
	delete(body, "HostConfig")
	delete(body, "NetworkingConfig")
	rawCfg, _ := json.Marshal(body)
	_ = json.Unmarshal(rawCfg, &cfg)
	name := strings.TrimPrefix(r.URL.Query().Get("name"), "/")
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.findImage(cfg.Image)
	if i < 0 {
		notFound(w, "image: "+cfg.Image)
		return
	}
	for _, c := range e.containers {
		if name != "" && c.Name == name {
			writeJSON(w, http.StatusConflict, map[string]string{"message": "Conflict. The container name \"/" + name + "\" is already in use"})
			return
		}
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s-%d-%d", name, len(e.containers), e.Requests.Load()))
	id := hex.EncodeToString(sum[:])
	if name == "" {
		name = "c" + id[:8]
	}
	e.containers = append(e.containers, Container{
		ID: id, Name: name, Image: cfg.Image, ImageID: e.images[i].ID, State: "created", Labels: cfg.Labels,
		HostConfig: hostConfig, Config: rawCfg,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"Id": id, "Warnings": []string{}})
}

// containerIndex resolves a container like find. Caller holds e.mu.
func (e *Engine) containerIndex(id string) int {
	for i, c := range e.containers {
		if c.ID == id || c.Name == id || (len(id) >= 4 && strings.HasPrefix(c.ID, id)) {
			return i
		}
	}
	return -1
}

func (e *Engine) containerAction(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.containerIndex(r.PathValue("id"))
	if i < 0 {
		notFound(w, "container")
		return
	}
	c := &e.containers[i]
	switch r.PathValue("action") {
	case "start", "restart", "unpause":
		c.State = "running"
	case "stop", "kill":
		c.State = "exited"
	case "pause":
		c.State = "paused"
	case "rename":
		c.Name = strings.TrimPrefix(r.URL.Query().Get("name"), "/")
	case "wait":
		writeJSON(w, 200, map[string]any{"StatusCode": c.ExitCode})
		return
	default:
		notFound(w, "route")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Engine) removeContainer(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.containerIndex(r.PathValue("id"))
	if i < 0 {
		notFound(w, "container")
		return
	}
	if e.containers[i].State == "running" && r.URL.Query().Get("force") != "1" && r.URL.Query().Get("force") != "true" {
		writeJSON(w, http.StatusConflict, map[string]string{"message": "container is running: stop the container before removing or force remove"})
		return
	}
	e.containers = slices.Delete(e.containers, i, i+1)
	w.WriteHeader(http.StatusNoContent)
}

// scriptedLogs returns the scripted log text of c (by ID or name).
func (e *Engine) scriptedLogs(c Container) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if t, ok := e.Logs[c.ID]; ok {
		return t, true
	}
	t, ok := e.Logs[c.Name]
	return t, ok
}
