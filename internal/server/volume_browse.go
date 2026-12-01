package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Read-only volume file browser (M2 plan Task 15). Paths are checked here
// (validate.BrowsePath) and again inside the helper, which resolves them
// with os.OpenRoot so neither ".." nor a symbolic link can leave the volume.
// The helper container itself is built by docker.HelperRequest.

// helperStartTimeout bounds a listing, and a download until its first byte
// arrives. A variable so tests can shorten it.
var helperStartTimeout = 30 * time.Second

// downloadIdleTimeout aborts a download that makes no progress for this
// long (the client stopped reading).
const downloadIdleTimeout = 60 * time.Second

const (
	// maxListingBytes caps the helper's JSON listing (5000 entries).
	maxListingBytes = 16 << 20
	// maxHeaderLine caps the helper's {"size":N} line before a download.
	maxHeaderLine = 64

	notInContainerMessage = "volume browsing needs BoxShip to run as a container"
)

// Helper exit codes (cmd/boxship/volumehelper.go).
const (
	helperExitUsage    = 2
	helperExitTooLarge = 3
	helperExitNotFound = 4
	helperExitWrongTyp = 5
)

// wrongTypeMessages are the helper's own messages for exit code 5; anything
// else is replaced by a generic text.
var wrongTypeMessages = map[string]bool{
	"not a directory": true, "is a directory": true, "not a regular file": true,
	"symbolic links are not followed": true, "file changed while opening": true,
}

type browseEntry struct {
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"modTime"`
	Target  string    `json:"target,omitempty"`
	// UnreadableName: the real name is not valid UTF-8, so this entry
	// cannot be opened by the name shown.
	UnreadableName bool `json:"unreadableName,omitempty"`
}

type browseListing struct {
	Path      string        `json:"path"`
	Entries   []browseEntry `json:"entries"`
	Truncated bool          `json:"truncated"`
}

// browseTarget is what both browse handlers need, resolved and checked.
type browseTarget struct {
	api    docker.API
	image  string // BoxShip's own image ID
	volume string
	path   string // relative, "" = the volume root
}

// browseSetup validates the request and finds the helper image. On failure
// it writes the response and returns false.
func (s *server) browseSetup(w http.ResponseWriter, r *http.Request) (browseTarget, bool) {
	name, ok := volumeParam(w, r)
	if !ok {
		return browseTarget{}, false
	}
	rel := r.URL.Query().Get("path")
	if !validate.BrowsePath(rel) {
		writeError(w, http.StatusBadRequest, "invalid path")
		return browseTarget{}, false
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return browseTarget{}, false
	}
	h, _, err := s.Hosts.Get(r.Context(), chi.URLParam(r, "hostID"))
	if err != nil || h.SelfContainerID == "" {
		writeError(w, http.StatusNotImplemented, notInContainerMessage)
		return browseTarget{}, false
	}
	self, err := api.InspectContainer(r.Context(), h.SelfContainerID)
	if err != nil || self.Summary.ImageID == "" {
		msg := "cannot find BoxShip's own image"
		if err != nil {
			msg += ": " + err.Error()
		}
		writeError(w, http.StatusBadGateway, msg)
		return browseTarget{}, false
	}
	// The engine would create a missing volume for the helper's mount.
	// Known, accepted race: if the volume is removed between this check and
	// the helper's create (a window of milliseconds), the engine creates an
	// empty local volume of that name. The Engine API has no "mount only if
	// it exists" option, so closing the window would need a lock across
	// every client of the engine; the result is harmless (an empty volume
	// the admin can remove) and nothing is lost.
	if _, err := api.InspectVolume(r.Context(), name); err != nil {
		writeDockerError(w, err, "volume")
		return browseTarget{}, false
	}
	return browseTarget{api: api, image: self.Summary.ImageID, volume: name, path: rel}, true
}

// writeHelperFailure maps a failed helper run (err, or a non-zero exit) to
// a response.
func (s *server) writeHelperFailure(w http.ResponseWriter, res docker.HelperResult, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "the volume helper did not finish in time")
		return
	case errors.Is(err, docker.ErrHelperOutputTooLarge):
		writeError(w, http.StatusBadGateway, "the volume helper sent too much data")
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	switch res.Exit {
	case helperExitUsage:
		writeError(w, http.StatusBadRequest, "invalid path")
	case helperExitTooLarge:
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("file larger than %d MB", s.settings().VolumeDownloadLimitMB))
	case helperExitNotFound:
		writeError(w, http.StatusNotFound, "path not found")
	case helperExitWrongTyp:
		msg := res.Stderr
		if !wrongTypeMessages[msg] {
			msg = "not a regular file"
		}
		writeError(w, http.StatusBadRequest, msg)
	default:
		msg := fmt.Sprintf("volume helper failed (exit code %d)", res.Exit)
		if res.Stderr != "" {
			msg += ": " + truncate(res.Stderr, 200)
		}
		writeError(w, http.StatusBadGateway, msg)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func (s *server) handleBrowseList(w http.ResponseWriter, r *http.Request) {
	t, ok := s.browseSetup(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), helperStartTimeout)
	defer cancel()
	var out bytes.Buffer
	res, err := docker.RunVolumeHelper(ctx, t.api, t.image, t.volume, []string{"list", t.path, "0"}, &out, maxListingBytes)
	if err != nil || res.Exit != 0 {
		s.writeHelperFailure(w, res, err)
		return
	}
	// Re-encode through our own type, so only the expected fields leave.
	var l browseListing
	if err := json.Unmarshal(out.Bytes(), &l); err != nil {
		writeError(w, http.StatusBadGateway, "the volume helper sent an invalid listing")
		return
	}
	l.Path = t.path
	if l.Entries == nil {
		l.Entries = []browseEntry{}
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *server) handleBrowseContent(w http.ResponseWriter, r *http.Request) {
	t, ok := s.browseSetup(w, r)
	if !ok {
		return
	}
	if t.path == "" {
		writeError(w, http.StatusBadRequest, "is a directory")
		return
	}
	limit := s.settings().VolumeDownloadLimitBytes()
	r, g := s.guardStream(r)
	defer g.stop()
	// The helper gets 30 s to start sending; the transfer itself then runs
	// for as long as the client stays.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	timer := time.AfterFunc(helperStartTimeout, cancel)
	defer timer.Stop()
	// A client that stops reading must not hold the helper forever: every
	// write pushes the write deadline downloadIdleTimeout ahead, so a
	// transfer without progress for that long fails and the helper is
	// removed. The server has no WriteTimeout, so the deadline is cleared
	// again for the next request on a kept-alive connection.
	rc := http.NewResponseController(w)
	dw := &downloadWriter{
		w: w, limit: limit, onStart: func() { timer.Stop() },
		filename: validate.Filename(path.Base(t.path), "download"),
		extend:   func() { _ = rc.SetWriteDeadline(time.Now().Add(downloadIdleTimeout)) },
	}
	defer func() {
		if dw.started {
			_ = rc.SetWriteDeadline(time.Time{})
		}
	}()
	res, err := docker.RunVolumeHelper(ctx, t.api, t.image, t.volume,
		[]string{"read", t.path, strconv.FormatInt(limit, 10)}, dw, limit+maxHeaderLine)
	if dw.started {
		// Headers (with Content-Length) are out: on any failure the
		// response stays short and net/http drops the connection, so the
		// client never mistakes a partial file for a complete one.
		return
	}
	if reason := g.ended(); reason != "" {
		code := http.StatusForbidden
		if reason == reasonSessionEnded {
			code = http.StatusUnauthorized
		}
		writeError(w, code, reason)
		return
	}
	if err == nil && res.Exit == 0 {
		err = errors.New("the volume helper sent no data")
	}
	if dw.err != nil && errors.Is(err, docker.ErrHelperOutputTooLarge) {
		err = dw.err
	}
	if ctx.Err() != nil && r.Context().Err() == nil {
		err = context.DeadlineExceeded // our start timer fired
	}
	s.writeHelperFailure(w, res, err)
}

// downloadWriter receives the helper's read output: a {"size":N} line,
// then N bytes. On the line it sends the download headers; then it passes
// exactly N bytes through.
type downloadWriter struct {
	w        http.ResponseWriter
	limit    int64
	filename string
	onStart  func()
	extend   func() // called before each write to w (idle deadline)

	head    []byte
	started bool
	left    int64
	err     error
}

func (d *downloadWriter) extendDeadline() {
	if d.extend != nil {
		d.extend()
	}
}

func (d *downloadWriter) Write(p []byte) (int, error) {
	n := len(p)
	if !d.started {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			d.head = append(d.head, p...)
			if len(d.head) > maxHeaderLine {
				d.err = errors.New("the volume helper sent an invalid header")
				return 0, d.err
			}
			return n, nil
		}
		d.head = append(d.head, p[:i]...)
		p = p[i+1:]
		var h struct {
			Size *int64 `json:"size"`
		}
		if err := json.Unmarshal(d.head, &h); err != nil || h.Size == nil || *h.Size < 0 || *h.Size > d.limit {
			d.err = errors.New("the volume helper sent an invalid header")
			return 0, d.err
		}
		d.left = *h.Size
		hd := d.w.Header()
		hd.Set("Content-Type", "application/octet-stream")
		hd.Set("Content-Disposition", `attachment; filename="`+d.filename+`"`)
		hd.Set("Content-Length", strconv.FormatInt(d.left, 10))
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Cache-Control", "no-store")
		d.extendDeadline()
		d.w.WriteHeader(http.StatusOK)
		d.started = true
		if d.onStart != nil {
			d.onStart()
		}
	}
	if int64(len(p)) > d.left {
		d.err = errors.New("the volume helper sent more than announced")
		if d.left > 0 {
			d.extendDeadline()
			_, _ = d.w.Write(p[:d.left])
			d.left = 0
		}
		return 0, d.err
	}
	if len(p) > 0 {
		d.extendDeadline()
		if _, err := d.w.Write(p); err != nil {
			return 0, err
		}
		d.left -= int64(len(p))
	}
	return n, nil
}
