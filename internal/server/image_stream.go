package server

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/distribution/reference"
	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Build limits (plan Task 11; fixed, not settings).
const (
	maxBuildOptions = 16 << 10 // the "options" JSON part
	maxDockerfile   = 1 << 20  // the "dockerfile" part
	maxBuildTags    = 10
	maxBuildArgs    = 100
)

// progressLine is one NDJSON line of a pull, build or import.
type progressLine struct {
	ID      string   `json:"id,omitempty"`
	Status  string   `json:"status,omitempty"`
	Current int64    `json:"current,omitempty"`
	Total   int64    `json:"total,omitempty"`
	Stream  string   `json:"stream,omitempty"`
	Done    bool     `json:"done,omitempty"`
	ImageID string   `json:"imageId,omitempty"`
	Tags    []string `json:"tags,omitempty"`
}

// relayProgress copies the engine's progress messages to n, calling each
// (if set) for every message. It stops at the first engine error or
// unreadable message and returns its text ("" when the stream ended
// normally). The caller sends the terminal line.
func relayProgress(n *ndjson, rc io.Reader, each func(docker.Progress)) (errMsg string) {
	for p, err := range docker.DecodeProgress(rc) {
		if err != nil {
			return err.Error()
		}
		if p.Error != "" {
			return p.Error
		}
		if each != nil {
			each(p)
		}
		line := progressLine{ID: p.ID, Status: p.Status, Current: p.Current, Total: p.Total, Stream: p.Stream}
		if line.Status == "" && line.Stream == "" {
			continue // aux-only or empty messages
		}
		if err := n.Send(line); err != nil {
			return "client went away"
		}
	}
	return ""
}

// streamGuard ends a long HTTP stream (pull, build, import, image export,
// log or file download) when the session or the host access behind it
// ends, like the WebSocket streams do: it runs watchSessionAndAccess and
// cancels the request context it hands out.
type streamGuard struct {
	cancel context.CancelFunc
	reason atomic.Pointer[string]
}

// guardStream returns r with a context that is cancelled once the session
// behind r ends, its user loses access to the host, or the host is removed
// (checked every wsSessionRecheck). Call stop when the handler returns.
func (s *server) guardStream(r *http.Request) (*http.Request, *streamGuard) {
	ctx, cancel := context.WithCancel(r.Context())
	g := &streamGuard{cancel: cancel}
	go s.watchSessionAndAccess(ctx, sessionToken(r), chi.URLParam(r, "hostID"), func(reason string) {
		g.reason.Store(&reason)
		cancel()
	})
	return r.WithContext(ctx), g
}

// stop ends the watch.
func (g *streamGuard) stop() { g.cancel() }

// ended is why the guard cancelled the stream ("" while it has not).
func (g *streamGuard) ended() string {
	if p := g.reason.Load(); p != nil {
		return *p
	}
	return ""
}

// orEnded returns the guard's reason when it ended the stream, else msg.
func (g *streamGuard) orEnded(msg string) string {
	if r := g.ended(); r != "" {
		return r
	}
	return msg
}

// uploadReader wraps an upload body and remembers whether the size cap was
// hit, because the engine client may hide the *http.MaxBytesError behind
// its own transport error. Read may run on the engine client's goroutine.
type uploadReader struct {
	r        io.Reader
	tooLarge atomic.Bool
}

func (u *uploadReader) Read(p []byte) (int, error) {
	n, err := u.r.Read(p)
	if err != nil && isTooLarge(err) {
		u.tooLarge.Store(true)
	}
	return n, err
}

// startUpload caps and times the request body (s.uploadBody) and returns
// the tracking reader over it. Call it only inside the handler.
func (s *server) startUpload(w http.ResponseWriter, r *http.Request) *uploadReader {
	body := s.uploadBody(w, r)
	u := &uploadReader{r: body}
	r.Body = struct {
		io.Reader
		io.Closer
	}{u, body}
	return u
}

// finishStream sends the terminal error line for errMsg, replacing it with
// the upload-limit text when the upload hit the cap.
func (s *server) finishStream(n *ndjson, u *uploadReader, errMsg string) {
	if u != nil && u.tooLarge.Load() {
		errMsg = fmt.Sprintf("upload larger than %d MB", s.settings().UploadLimitMB)
	}
	_ = n.SendError(errMsg)
}

func (s *server) handlePullImage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ref string `json:"ref"`
	}
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	named, err := validate.ImageRef(body.Ref)
	if err != nil {
		writeFieldError(w, "ref", err.Error())
		return
	}
	ref := reference.FamiliarString(reference.TagNameOnly(named))
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	r, g := s.guardStream(r)
	defer g.stop()
	auth, err := s.registryAuth(r.Context(), chi.URLParam(r, "hostID"), ref)
	if err != nil {
		writeError(w, http.StatusBadGateway, "registry credentials: "+err.Error())
		return
	}
	rc, err := api.PullImage(r.Context(), ref, docker.PullOptions{RegistryAuth: auth})
	if err != nil {
		writeDockerError(w, err, "image")
		return
	}
	defer rc.Close()
	n := newNDJSON(w)
	if msg := relayProgress(n, rc, nil); msg != "" || g.ended() != "" {
		s.finishStream(n, nil, g.orEnded(msg))
		return
	}
	done := progressLine{Done: true, Tags: []string{ref}}
	if info, err := inspectImageInfo(r.Context(), api, ref); err == nil {
		done.ImageID = info.ID
	}
	_ = n.Send(done)
}

// buildOptionsJSON is the build's "options" part.
type buildOptionsJSON struct {
	Mode       string             `json:"mode"` // dockerfile, tar or git
	Tags       []string           `json:"tags"`
	Dockerfile string             `json:"dockerfile"`
	BuildArgs  map[string]*string `json:"buildArgs"`
	Labels     map[string]string  `json:"labels"`
	Pull       bool               `json:"pull"`
	NoCache    bool               `json:"noCache"`
	Remote     string             `json:"remote"`
	// Registries are the saved registries a tar or Git build may pull
	// base images with (ids; Dockerfile mode uses its FROM lines instead).
	Registries []int64 `json:"registries"`
}

// buildOptions validates the options part into engine options. On failure
// it returns the JSON field and the message.
func buildOptions(o buildOptionsJSON) (docker.BuildOptions, string, string) {
	out := docker.BuildOptions{Pull: o.Pull, NoCache: o.NoCache}
	switch o.Mode {
	case "dockerfile", "tar", "git":
	default:
		return out, "mode", `mode must be "dockerfile", "tar" or "git"`
	}
	if len(o.Tags) == 0 || len(o.Tags) > maxBuildTags {
		return out, "tags", fmt.Sprintf("give 1-%d tags", maxBuildTags)
	}
	for i, t := range o.Tags {
		tag, err := tagParam(t)
		if err != nil {
			return out, fmt.Sprintf("tags[%d]", i), err.Error()
		}
		out.Tags = append(out.Tags, tag)
	}
	if len(o.BuildArgs) > maxBuildArgs {
		return out, "buildArgs", fmt.Sprintf("at most %d build arguments", maxBuildArgs)
	}
	for k, v := range o.BuildArgs {
		if !validate.BuildArgKey(k) {
			return out, "buildArgs", "invalid build argument name " + fmt.Sprintf("%q", k)
		}
		// Values need no length check: the whole options part is <= 16 KiB.
		if v != nil && strings.IndexByte(*v, 0) >= 0 {
			return out, "buildArgs." + k, "value contains a NUL byte"
		}
	}
	out.BuildArgs = o.BuildArgs
	if k, err := validate.Labels(o.Labels); err != nil {
		field := "labels"
		if k != "" {
			field = "labels." + k
		}
		return out, field, err.Error()
	}
	out.Labels = o.Labels
	switch o.Mode {
	case "dockerfile":
		out.Dockerfile = "Dockerfile" // the server writes the context itself
		if len(o.Registries) > 0 {
			return out, "registries", "a Dockerfile build signs in to the registries named by its FROM lines; registries are picked only for tar and Git builds"
		}
	case "tar":
		out.Dockerfile = o.Dockerfile
		if out.Dockerfile == "" {
			out.Dockerfile = "Dockerfile"
		}
		if !validate.RelPath(out.Dockerfile) {
			return out, "dockerfile", "Dockerfile path must be a clean relative path inside the context"
		}
	case "git":
		if err := validate.GitURL(o.Remote); err != nil {
			return out, "remote", err.Error()
		}
		// The classic builder treats an https remote as a Git repository
		// only when its path ends in ".git"; any other URL is downloaded as
		// a plain tarball or Dockerfile. Require ".git" so this stays a Git
		// feature and never becomes "fetch any URL".
		repo, _, _ := strings.Cut(o.Remote, "#")
		if !strings.HasSuffix(repo, ".git") {
			return out, "remote", "Git URL must end in .git"
		}
		out.RemoteContext = o.Remote
		if o.Dockerfile != "" {
			if !validate.RelPath(o.Dockerfile) {
				return out, "dockerfile", "Dockerfile path must be a clean relative path inside the repository"
			}
			out.Dockerfile = o.Dockerfile
		}
	}
	return out, "", ""
}

// dockerfileTar wraps a Dockerfile into a context tar with that one entry.
func dockerfileTar(content []byte) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	hdr := &tar.Header{Name: "Dockerfile", Mode: 0o644, Size: int64(len(content)), ModTime: time.Unix(0, 0), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		return nil, err
	}
	if _, err := tw.Write(content); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// nextPart returns the next multipart part, which must be named want. It
// writes the error response itself and returns nil on failure.
func (s *server) nextPart(w http.ResponseWriter, mr *multipart.Reader, want string) *multipart.Part {
	p, err := mr.NextPart()
	switch {
	case err == nil && p.FormName() == want:
		return p
	case err != nil && isTooLarge(err):
		s.writeTooLarge(w)
	case err == nil:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("expected the %q part, got %q", want, p.FormName()))
	case errors.Is(err, io.EOF):
		writeError(w, http.StatusBadRequest, fmt.Sprintf("missing the %q part", want))
	default:
		writeError(w, http.StatusBadRequest, "invalid multipart body: "+err.Error())
	}
	return nil
}

// noMoreParts checks that the multipart body has no further parts. It
// writes 400 (or 413) and returns false otherwise.
func (s *server) noMoreParts(w http.ResponseWriter, mr *multipart.Reader) bool {
	p, err := mr.NextPart()
	switch {
	case errors.Is(err, io.EOF):
		return true
	case err != nil && isTooLarge(err):
		s.writeTooLarge(w)
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid multipart body: "+err.Error())
	default:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unexpected part %q", p.FormName()))
	}
	return false
}

// readPart reads at most max bytes of p. It writes 413 tooBig (or the
// upload limit) and returns false when p is larger.
func (s *server) readPart(w http.ResponseWriter, p *multipart.Part, max int64, tooBig string) ([]byte, bool) {
	data, err := io.ReadAll(io.LimitReader(p, max+1))
	switch {
	case err != nil && isTooLarge(err):
		s.writeTooLarge(w)
		return nil, false
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid multipart body: "+err.Error())
		return nil, false
	case int64(len(data)) > max:
		writeError(w, http.StatusRequestEntityTooLarge, tooBig)
		return nil, false
	}
	return data, true
}

// handleBuildImage builds an image from a multipart body: the "options"
// JSON part first, then (mode "dockerfile") a "dockerfile" part, or (mode
// "tar") a "context" part streamed straight to the engine. Mode "git" has
// no file part. The body is read part by part, never spooled to disk.
func (s *server) handleBuildImage(w http.ResponseWriter, r *http.Request) {
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	r, g := s.guardStream(r)
	defer g.stop()
	up := s.startUpload(w, r)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "expected a multipart/form-data body")
		return
	}
	part := s.nextPart(w, mr, "options")
	if part == nil {
		return
	}
	raw, ok := s.readPart(w, part, maxBuildOptions, "build options larger than 16 KiB")
	if !ok {
		return
	}
	var in buildOptionsJSON
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid build options: "+err.Error())
		return
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid build options: unexpected data after the JSON value")
		return
	}
	opts, field, msg := buildOptions(in)
	if field != "" {
		writeFieldError(w, field, msg)
		return
	}
	u, _ := currentUser(r.Context())
	if in.Mode != "dockerfile" {
		if opts.AuthConfigs, err = s.buildAuths(r.Context(), u, in.Registries); err != nil {
			s.writeBuildAuthError(w, err)
			return
		}
	}

	var buildCtx io.Reader
	switch in.Mode {
	case "dockerfile":
		p := s.nextPart(w, mr, "dockerfile")
		if p == nil {
			return
		}
		content, ok := s.readPart(w, p, maxDockerfile, "Dockerfile larger than 1 MiB")
		if !ok {
			return
		}
		if len(bytes.TrimSpace(content)) == 0 {
			writeFieldError(w, "dockerfile", "the Dockerfile is empty")
			return
		}
		if opts.AuthConfigs, err = s.dockerfileAuths(r.Context(), u, content); err != nil {
			s.writeBuildAuthError(w, err)
			return
		}
		ctxTar, err := dockerfileTar(content)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		buildCtx = bytes.NewReader(ctxTar)
		if !s.noMoreParts(w, mr) {
			return
		}
	case "git":
		if !s.noMoreParts(w, mr) {
			return
		}
	case "tar":
		p := s.nextPart(w, mr, "context")
		if p == nil {
			return
		}
		// Streamed: the engine reads it straight from the request. It must
		// be the last part; anything after it is never read.
		buildCtx = p
	}

	rc, err := api.BuildImage(r.Context(), buildCtx, opts)
	if err != nil {
		if up.tooLarge.Load() {
			s.writeTooLarge(w)
			return
		}
		writeDockerError(w, err, "image")
		return
	}
	defer rc.Close()
	n := newNDJSON(w)
	var imageID string
	streamErr := relayProgress(n, rc, func(p docker.Progress) {
		if id := p.AuxImageID(); id != "" {
			imageID = id
		} else if v, ok := strings.CutPrefix(strings.TrimSpace(p.Stream), "Successfully built "); ok && imageID == "" {
			imageID = v // engines that send no aux message
		}
	})
	if streamErr != "" || g.ended() != "" {
		s.finishStream(n, up, g.orEnded(streamErr))
		return
	}
	if up.tooLarge.Load() {
		s.finishStream(n, up, "")
		return
	}
	if imageID == "" {
		_ = n.SendError("build finished without an image ID")
		return
	}
	_ = n.Send(progressLine{Done: true, ImageID: imageID, Tags: opts.Tags})
}

// writeBuildAuthError answers a failed registry lookup of a build: a
// refused choice is 400 on "registries", anything else 500.
func (s *server) writeBuildAuthError(w http.ResponseWriter, err error) {
	var be *buildAuthError
	if errors.As(err, &be) {
		writeFieldError(w, "registries", be.msg)
		return
	}
	s.Logger.Error("build registry logins", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// importTypes are the accepted Content-Types of an image import.
var importTypes = map[string]bool{
	"application/x-tar": true, "application/tar": true,
	"application/gzip": true, "application/x-gzip": true,
}

// handleImportImages streams a raw `docker save` tar (optionally gzipped)
// into `docker load`.
func (s *server) handleImportImages(w http.ResponseWriter, r *http.Request) {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if !importTypes[mt] {
		writeError(w, http.StatusUnsupportedMediaType, "upload a .tar or .tar.gz file (Content-Type application/x-tar or application/gzip)")
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	r, g := s.guardStream(r)
	defer g.stop()
	up := s.startUpload(w, r)
	rc, err := api.LoadImages(r.Context(), up)
	if err != nil {
		if up.tooLarge.Load() {
			s.writeTooLarge(w)
			return
		}
		writeDockerError(w, err, "image")
		return
	}
	defer rc.Close()
	n := newNDJSON(w)
	var tags, ids []string
	msg := relayProgress(n, rc, func(p docker.Progress) {
		tag, id := docker.LoadedImage(p.Stream)
		if tag != "" {
			tags = append(tags, tag)
		}
		if id != "" {
			ids = append(ids, id)
		}
	})
	if msg != "" || up.tooLarge.Load() || g.ended() != "" {
		s.finishStream(n, up, g.orEnded(msg))
		return
	}
	done := progressLine{Done: true, Tags: tags}
	if len(ids) > 0 {
		done.ImageID = ids[0]
	}
	_ = n.Send(done)
}
