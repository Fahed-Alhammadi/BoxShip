package dockertest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// ImageState is the fake's state for images (M2 plan Tasks 10-12). It is
// embedded in FakeAPI, so its exported fields are set as f.Field. Methods for
// the docker.Images interface go in this file and lock f.mu.
type ImageState struct {
	// PullLines are the raw engine JSON lines PullImage streams. A successful
	// pull (no Errs["PullImage"]) adds the image to the fake.
	PullLines []string
	// BuildLines are the raw engine JSON lines BuildImage streams. Unless a
	// line carries "errorDetail", the build then adds an image with the
	// build's tags and streams its {"aux":{"ID":…}} line.
	BuildLines []string
	// LoadLines are the raw engine JSON lines LoadImages streams. Each
	// `Loaded image: <tag>` stream line adds that image to the fake.
	LoadLines []string
	// BuildNoAux leaves out the {"aux":{"ID":…}} line of a successful build
	// (and adds no image), like an engine that reports no image ID.
	BuildNoAux bool
	// SaveData is what SaveImages streams.
	SaveData []byte
	// SaveReadErr, if set, is returned by the SaveImages stream after
	// SaveData (a save that breaks off mid-stream).
	SaveReadErr error
	// UploadStarted, if set, is called when BuildImage or LoadImages is
	// entered, before the upload is read: tests use it to prove uploads are
	// streamed rather than buffered before the engine call.
	UploadStarted func()
	// ImageHistoryResult is returned by ImageHistory for any known image
	// (nil: one layer made up from the image).
	ImageHistoryResult []docker.HistoryItem

	images     map[string]*Image // by ID
	imageOrder []string

	lastBuildOpts docker.BuildOptions
	lastBuildCtx  []byte
	lastLoad      []byte
	lastSave      []string
}

// Image is one stateful fake image.
type Image struct {
	ID          string // "sha256:<64hex>"; filled by AddImage when empty
	RepoTags    []string
	RepoDigests []string
	Created     time.Time
	Size        int64
	Labels      map[string]string
	// Manifests are what an engine with the containerd image store reports
	// for the image (nil: the classic store, which reports none).
	Manifests []docker.ImageManifest
}

// AddImage adds an image and returns its ID.
func (f *FakeAPI) AddImage(img Image) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addImage(&img)
}

func (f *FakeAPI) addImage(img *Image) string {
	if img.ID == "" {
		img.ID = "sha256:" + f.newID("image")
	}
	if img.Created.IsZero() {
		img.Created = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if f.images == nil {
		f.images = make(map[string]*Image)
	}
	if _, ok := f.images[img.ID]; !ok {
		f.imageOrder = append(f.imageOrder, img.ID)
	}
	f.images[img.ID] = img
	return img.ID
}

// ImageByRef returns a copy of the image with this ID, ID prefix or tag.
func (f *FakeAPI) ImageByRef(ref string) (Image, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	img := f.findImage(ref)
	if img == nil {
		return Image{}, false
	}
	out := *img
	out.RepoTags = slices.Clone(img.RepoTags)
	return out, true
}

// LastBuild returns the options and the context bytes of the latest build.
func (f *FakeAPI) LastBuild() (docker.BuildOptions, []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastBuildOpts, f.lastBuildCtx
}

// LastLoad returns the bytes streamed into the latest LoadImages call.
func (f *FakeAPI) LastLoad() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastLoad
}

// LastSave returns the refs of the latest SaveImages call.
func (f *FakeAPI) LastSave() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.lastSave)
}

// findImage resolves an image ID (with or without "sha256:", or a prefix of
// at least 12 hex chars) or a repo tag ("busybox" means "busybox:latest").
// Caller holds f.mu.
func (f *FakeAPI) findImage(ref string) *Image {
	if img, ok := f.images[ref]; ok {
		return img
	}
	hex := strings.TrimPrefix(ref, "sha256:")
	tagged := withLatest(ref)
	fam, famTagged := familiar(ref), familiar(tagged)
	for _, id := range f.imageOrder {
		img := f.images[id]
		if len(hex) >= 12 && strings.HasPrefix(strings.TrimPrefix(img.ID, "sha256:"), hex) {
			return img
		}
		if slices.Contains(img.RepoTags, ref) || slices.Contains(img.RepoTags, tagged) ||
			slices.Contains(img.RepoTags, famTagged) {
			return img
		}
		if strings.Contains(ref, "@") && (slices.Contains(img.RepoDigests, ref) || slices.Contains(img.RepoDigests, fam)) {
			return img
		}
	}
	return nil
}

func noSuchImage(ref string) error {
	return docker.NewError(docker.ErrNotFound, "No such image: "+ref)
}

// withLatest adds ":latest" to a reference without a tag or digest.
func withLatest(ref string) string {
	if strings.Contains(ref, "@") {
		return ref
	}
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref
	}
	return ref + ":latest"
}

// lines joins raw JSON lines into a stream.
func lines(ls []string) io.ReadCloser {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return io.NopCloser(strings.NewReader(b.String()))
}

// setTag moves tag to img, taking it off any other image (like the engine).
// Caller holds f.mu.
func (f *FakeAPI) setTag(img *Image, tag string) {
	tag = familiar(tag)
	for _, id := range f.imageOrder {
		other := f.images[id]
		if other != img {
			other.RepoTags = slices.DeleteFunc(other.RepoTags, func(t string) bool { return t == tag })
		}
	}
	if !slices.Contains(img.RepoTags, tag) {
		img.RepoTags = append(img.RepoTags, tag)
	}
}

// PullImage implements docker.API: streams PullLines (one per line) and adds
// the image under ref (":latest" added when untagged), unless
// Errs["PullImage"] is set.
func (f *FakeAPI) PullImage(_ context.Context, ref string, o docker.PullOptions) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("pull %s auth=%t", ref, o.RegistryAuth != "")
	f.pullAuths = append(f.pullAuths, o.RegistryAuth)
	if err := f.fail("PullImage"); err != nil {
		return nil, err
	}
	if strings.Contains(ref, "@") {
		f.pullByDigest(ref)
		return lines(f.PullLines), nil
	}
	tag := withLatest(ref)
	if img := f.findImage(tag); img == nil {
		f.addImage(&Image{RepoTags: []string{tag}})
	}
	return lines(f.PullLines), nil
}

// ListImages implements docker.API: the images in insertion order.
func (f *FakeAPI) ListImages(context.Context) ([]docker.ImageSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("list-images")
	if err := f.fail("ListImages"); err != nil {
		return nil, err
	}
	out := []docker.ImageSummary{}
	for _, id := range f.imageOrder {
		img := f.images[id]
		tags := slices.Clone(img.RepoTags)
		if tags == nil {
			tags = []string{}
		}
		digests := slices.Clone(img.RepoDigests)
		if digests == nil {
			digests = []string{}
		}
		out = append(out, docker.ImageSummary{
			ID: img.ID, RepoTags: tags, RepoDigests: digests, Created: img.Created,
			Size: img.Size, Labels: img.Labels, Dangling: len(tags) == 0,
		})
	}
	return out, nil
}

// InspectImage implements docker.API with a minimal engine-style document.
func (f *FakeAPI) InspectImage(_ context.Context, id string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("inspect-image %s", id)
	if err := f.fail("InspectImage"); err != nil {
		return nil, err
	}
	img := f.findImage(id)
	if img == nil {
		return nil, noSuchImage(id)
	}
	tags := img.RepoTags
	if tags == nil {
		tags = []string{}
	}
	digests := img.RepoDigests
	if digests == nil {
		digests = []string{}
	}
	return json.Marshal(map[string]any{
		"Id": img.ID, "RepoTags": tags, "RepoDigests": digests,
		"Created": img.Created.Format(time.RFC3339Nano), "Size": img.Size,
		"Architecture": "amd64", "Os": "linux",
		"Config": map[string]any{"Labels": img.Labels, "Cmd": []string{"sh"}},
	})
}

// ImageHistory implements docker.API: ImageHistoryResult, or one layer.
func (f *FakeAPI) ImageHistory(_ context.Context, id string) ([]docker.HistoryItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("history %s", id)
	if err := f.fail("ImageHistory"); err != nil {
		return nil, err
	}
	img := f.findImage(id)
	if img == nil {
		return nil, noSuchImage(id)
	}
	if f.ImageHistoryResult != nil {
		return slices.Clone(f.ImageHistoryResult), nil
	}
	return []docker.HistoryItem{{ID: img.ID, Created: img.Created, CreatedBy: "/bin/sh -c #(nop) CMD [\"sh\"]", Size: img.Size, Tags: slices.Clone(img.RepoTags)}}, nil
}

// TagImage implements docker.API.
func (f *FakeAPI) TagImage(_ context.Context, id, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("tag %s %s", id, ref)
	if err := f.fail("TagImage"); err != nil {
		return err
	}
	img := f.findImage(id)
	if img == nil {
		return noSuchImage(id)
	}
	f.setTag(img, ref)
	return nil
}

// imageUsers returns the containers using image id, running ones first.
// Caller holds f.mu.
func (f *FakeAPI) imageUsers(id string) (running, stopped []string) {
	add := func(cid, state, imageID string) {
		if imageID != id {
			return
		}
		if state == "running" || state == "paused" || state == "restarting" {
			running = append(running, cid)
		} else {
			stopped = append(stopped, cid)
		}
	}
	for _, c := range f.Containers {
		add(c.ID, c.State, c.ImageID)
	}
	for _, cid := range f.order {
		c := f.containers[cid]
		add(c.ID, c.State, c.ImageID)
	}
	return running, stopped
}

// RemoveImage implements docker.API like `docker rmi`: removing a tag also
// drops the digests of the same repository when no other tag of that
// repository is left; the image itself stays while any other tag or digest
// names it (as the engine keeps "repo@sha256:…" of another repository).
// Otherwise the image goes, refused (conflict) while a running container
// uses it, or without force while a stopped container uses it or (by ID)
// its names are not one tag at most within one repository.
func (f *FakeAPI) RemoveImage(_ context.Context, ref string, force bool) (docker.RemoveReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("remove-image %s force=%t", ref, force)
	if err := f.fail("RemoveImage"); err != nil {
		return docker.RemoveReport{}, err
	}
	img := f.findImage(ref)
	if img == nil {
		return docker.RemoveReport{}, noSuchImage(ref)
	}
	short := shortID(img.ID)
	tag := ""
	if slices.Contains(img.RepoTags, ref) {
		tag = ref
	} else if slices.Contains(img.RepoTags, withLatest(ref)) {
		tag = withLatest(ref)
	}
	if tag != "" {
		repo := refRepo(tag)
		tags := slices.DeleteFunc(slices.Clone(img.RepoTags), func(t string) bool { return t == tag })
		digests := img.RepoDigests
		if !slices.ContainsFunc(tags, func(t string) bool { return refRepo(t) == repo }) {
			digests = slices.DeleteFunc(slices.Clone(digests), func(d string) bool { return refRepo(d) == repo })
		}
		if len(tags)+len(digests) > 0 {
			img.RepoTags, img.RepoDigests = tags, digests
			return docker.RemoveReport{Untagged: []string{tag}, Deleted: []string{}}, nil
		}
	}
	running, stopped := f.imageUsers(img.ID)
	if len(running) > 0 {
		return docker.RemoveReport{}, docker.NewError(docker.ErrConflict, fmt.Sprintf(
			"conflict: unable to delete %s (cannot be forced) - image is being used by running container %s", short, shortID(running[0])))
	}
	if !force && len(stopped) > 0 {
		return docker.RemoveReport{}, docker.NewError(docker.ErrConflict, fmt.Sprintf(
			"conflict: unable to delete %s (must be forced) - image is being used by stopped container %s", short, shortID(stopped[0])))
	}
	if !force && tag == "" && !singleReference(img.RepoTags, img.RepoDigests) {
		return docker.RemoveReport{}, docker.NewError(docker.ErrConflict, fmt.Sprintf(
			"conflict: unable to delete %s (must be forced) - image is referenced in multiple repositories", short))
	}
	rep := docker.RemoveReport{Untagged: slices.Clone(img.RepoTags), Deleted: []string{img.ID}}
	if rep.Untagged == nil {
		rep.Untagged = []string{}
	}
	f.deleteImage(img.ID)
	return rep, nil
}

// refRepo is the familiar repository name of a tag or digest reference
// ("nginx" for "docker.io/library/nginx:1"), or ref itself when it does
// not parse.
func refRepo(ref string) string {
	n, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return ref
	}
	return reference.FamiliarName(n)
}

// singleReference reports whether an image's names are at most one tag,
// all within one repository: the engine then removes them all with the
// image when it is removed by ID.
func singleReference(tags, digests []string) bool {
	if len(tags) > 1 {
		return false
	}
	repo := ""
	for _, r := range slices.Concat(tags, digests) {
		switch name := refRepo(r); {
		case repo == "":
			repo = name
		case name != repo:
			return false
		}
	}
	return true
}

// shortID is the first 12 characters of an ID, without "sha256:".
func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// deleteImage drops an image from the fake. Caller holds f.mu.
func (f *FakeAPI) deleteImage(id string) {
	delete(f.images, id)
	f.imageOrder = slices.DeleteFunc(f.imageOrder, func(x string) bool { return x == id })
}

// PruneImages implements docker.API: removes unused images that have no tag
// (or every unused image when all).
func (f *FakeAPI) PruneImages(_ context.Context, all bool) (docker.PruneReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("prune-images all=%t", all)
	if err := f.fail("PruneImages"); err != nil {
		return docker.PruneReport{}, err
	}
	rep := docker.PruneReport{Deleted: []string{}}
	for _, id := range slices.Clone(f.imageOrder) {
		img := f.images[id]
		running, stopped := f.imageUsers(id)
		if len(running)+len(stopped) > 0 || (!all && len(img.RepoTags) > 0) {
			continue
		}
		rep.Deleted = append(rep.Deleted, id)
		rep.SpaceReclaimed += uint64(max(img.Size, 0))
		f.deleteImage(id)
	}
	return rep, nil
}

// BuildImage implements docker.API. The context is read completely first
// (like the engine), outside the lock, so a slow upload does not block other
// calls; a read error is returned as is.
func (f *FakeAPI) BuildImage(_ context.Context, buildCtx io.Reader, o docker.BuildOptions) (io.ReadCloser, error) {
	if f.UploadStarted != nil {
		f.UploadStarted()
	}
	var data []byte
	if buildCtx != nil {
		var err error
		if data, err = io.ReadAll(buildCtx); err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("build tags=%s remote=%s", strings.Join(o.Tags, ","), o.RemoteContext)
	o.AuthConfigs = maps.Clone(o.AuthConfigs)
	f.lastBuildOpts, f.lastBuildCtx = o, data
	if err := f.fail("BuildImage"); err != nil {
		return nil, err
	}
	out := slices.Clone(f.BuildLines)
	failed := slices.ContainsFunc(out, func(l string) bool { return strings.Contains(l, "errorDetail") })
	if !failed && !f.BuildNoAux {
		img := &Image{}
		id := f.addImage(img)
		for _, t := range o.Tags {
			f.setTag(img, t)
		}
		out = append(out, fmt.Sprintf(`{"aux":{"ID":%q}}`, id))
	}
	return lines(out), nil
}

// SaveImages implements docker.API: SaveData, if every ref is known.
func (f *FakeAPI) SaveImages(_ context.Context, refs []string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("save %s", strings.Join(refs, ","))
	f.lastSave = slices.Clone(refs)
	if err := f.fail("SaveImages"); err != nil {
		return nil, err
	}
	for _, r := range refs {
		if f.findImage(r) == nil {
			return nil, noSuchImage(r)
		}
	}
	var r io.Reader = strings.NewReader(string(f.SaveData))
	if f.SaveReadErr != nil {
		r = io.MultiReader(r, errReader{f.SaveReadErr})
	}
	return io.NopCloser(r), nil
}

// LoadImages implements docker.API: reads r completely (outside the lock),
// then streams LoadLines and adds every "Loaded image: <tag>" image.
func (f *FakeAPI) LoadImages(_ context.Context, r io.Reader) (io.ReadCloser, error) {
	if f.UploadStarted != nil {
		f.UploadStarted()
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("load %d", len(data))
	f.lastLoad = data
	if err := f.fail("LoadImages"); err != nil {
		return nil, err
	}
	for p, err := range docker.DecodeProgress(strings.NewReader(strings.Join(f.LoadLines, "\n"))) {
		if err != nil {
			break
		}
		if tag, _ := docker.LoadedImage(p.Stream); tag != "" && f.findImage(tag) == nil {
			f.addImage(&Image{RepoTags: []string{tag}})
		}
	}
	return lines(f.LoadLines), nil
}

// errReader fails every Read with err.
type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }
