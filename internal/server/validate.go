package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Request body caps (plan: "JSON body size").
const (
	maxSpecBody  = 256 << 10 // container specs
	maxSmallBody = 4 << 10   // every other JSON body
)

// pathRef returns the URL parameter param if ok(value), else writes 400
// "invalid <what> id" and returns false.
func pathRef(w http.ResponseWriter, r *http.Request, param string, ok func(string) bool, what string) (string, bool) {
	v, err := urlParam(r, param)
	if err != nil || !ok(v) {
		writeError(w, http.StatusBadRequest, "invalid "+what+" id")
		return "", false
	}
	return v, true
}

// urlParam returns a path parameter with %-escapes decoded. chi routes on the
// escaped path when the request has one (e.g. the UI encodes the colon of
// "sha256:<hex>" as %3A), so the raw parameter can still hold escapes. The
// decoded value is validated by the caller.
func urlParam(r *http.Request, name string) (string, error) {
	return url.PathUnescape(chi.URLParam(r, name))
}

// containerParam validates {id} as a container ID, ID prefix or name.
func containerParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	return pathRef(w, r, "id", validate.ContainerRef, "container")
}

// imageParam validates {imageID} (12-64 hex, optional "sha256:").
func imageParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	return pathRef(w, r, "imageID", validate.ImageID, "image")
}

// networkParam validates {netID} as a network ID or name.
func networkParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	return pathRef(w, r, "netID", validate.NetworkRef, "network")
}

// volumeParam validates {name} as a volume name. The error text is
// "invalid volume name".
func volumeParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	v, err := urlParam(r, "name")
	if err != nil || !validate.VolumeName(v) {
		writeError(w, http.StatusBadRequest, "invalid volume name")
		return "", false
	}
	return v, true
}

// decodeJSON reads one JSON value of at most max bytes into v, rejecting
// unknown fields and trailing data. On failure it writes 413 "request body
// too large" or 400 "invalid request body: …" and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, max int64, v any) bool {
	return decodeJSONFrom(w, http.MaxBytesReader(w, r.Body, max), max, v)
}

func decodeJSONFrom(w http.ResponseWriter, body io.Reader, max int64, v any) bool {
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	var tooBig *http.MaxBytesError
	if err == nil {
		if _, terr := dec.Token(); terr != io.EOF {
			err = errors.New("unexpected data after the JSON value")
			if errors.As(terr, &tooBig) {
				err = terr
			}
		}
	}
	if err == nil {
		return true
	}
	if errors.As(err, &tooBig) {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body too large (limit %d KiB)", max>>10))
		return false
	}
	writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
	return false
}
