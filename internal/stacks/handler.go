package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Error codes of the agent's stacks API (the "code" of an error answer),
// so the remote client can give back the same errors as a local runner.
const (
	codeBusy        = "busy"        // 409: ErrBusy
	codeUnavailable = "unavailable" // 503: *UnsupportedError
	codeNotFound    = "not_found"   // 404 from this API (an old agent's 404 has no code)
	codeInvalid     = "invalid"     // 400, 413
)

type apiError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

type keptJSON struct {
	Kept []string `json:"kept"`
}

// Handler serves the agent's stacks API for r:
//
//	GET    /agent/v1/stacks               → Info
//	POST   /agent/v1/stacks/{name}/deploy DeployRequest → NDJSON Lines
//	POST   /agent/v1/stacks/{name}/act    ActRequest → NDJSON Lines
//	DELETE /agent/v1/stacks/{name}/files  → {"kept":[…]}
//
// It is reached only through agent streams the server opens (the agent has
// no listener). Bodies are capped at MaxAgentBody and unknown fields are
// refused. A stream ends with the Finish line of the operation; an
// operation refused before any output (busy, stacks unavailable) gets an
// error status instead. The request's context is the operation's: when the
// server cancels, compose is stopped.
func Handler(r Runner) http.Handler {
	h := handler{r}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+AgentPath, h.info)
	mux.HandleFunc("POST "+AgentPath+"/{name}/deploy", h.deploy)
	mux.HandleFunc("POST "+AgentPath+"/{name}/act", h.act)
	mux.HandleFunc("DELETE "+AgentPath+"/{name}/files", h.files)
	mux.HandleFunc(AgentPath+"/", func(w http.ResponseWriter, _ *http.Request) {
		writeAPIError(w, http.StatusNotFound, codeNotFound, "not found")
	})
	return mux
}

type handler struct{ r Runner }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeAPIError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, apiError{Error: msg, Code: code})
}

// name returns the path's stack name, or answers 404.
func (handler) name(w http.ResponseWriter, req *http.Request) (string, bool) {
	n := req.PathValue("name")
	if !validate.StackName(n) {
		writeAPIError(w, http.StatusNotFound, codeNotFound, "unknown stack")
		return "", false
	}
	return n, true
}

// decode reads a capped JSON body with no unknown fields, or answers 400
// or 413.
func decode(w http.ResponseWriter, req *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, MaxAgentBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("unexpected data after the JSON body")
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, codeInvalid, fmt.Sprintf("request body is larger than %d MiB", MaxAgentBody>>20))
			return false
		}
		writeAPIError(w, http.StatusBadRequest, codeInvalid, "invalid request body: "+err.Error())
		return false
	}
	return true
}

func (h handler) info(w http.ResponseWriter, req *http.Request) {
	in, err := h.r.Info(req.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (h handler) deploy(w http.ResponseWriter, req *http.Request) {
	name, ok := h.name(w, req)
	if !ok {
		return
	}
	var dr DeployRequest
	if !decode(w, req, &dr) {
		return
	}
	stream(w, req, func(ctx context.Context, out LineWriter) error { return h.r.Deploy(ctx, name, dr, out) })
}

func (h handler) act(w http.ResponseWriter, req *http.Request) {
	name, ok := h.name(w, req)
	if !ok {
		return
	}
	var ar ActRequest
	if !decode(w, req, &ar) {
		return
	}
	if !ar.Action.Valid() {
		writeAPIError(w, http.StatusBadRequest, codeInvalid, fmt.Sprintf("unknown stack action %q", ar.Action))
		return
	}
	stream(w, req, func(ctx context.Context, out LineWriter) error { return h.r.Act(ctx, name, ar, out) })
}

func (h handler) files(w http.ResponseWriter, req *http.Request) {
	name, ok := h.name(w, req)
	if !ok {
		return
	}
	kept, err := h.r.RemoveFiles(req.Context(), name)
	if err != nil {
		status, code := errorStatus(err)
		writeAPIError(w, status, code, err.Error())
		return
	}
	if kept == nil {
		kept = []string{}
	}
	writeJSON(w, http.StatusOK, keptJSON{Kept: kept})
}

// errorStatus maps a runner error refused before any work to a status.
func errorStatus(err error) (int, string) {
	var ue *UnsupportedError
	switch {
	case errors.Is(err, ErrBusy):
		return http.StatusConflict, codeBusy
	case errors.As(err, &ue):
		return http.StatusServiceUnavailable, codeUnavailable
	case errors.Is(err, errBadName):
		return http.StatusNotFound, codeNotFound
	}
	return http.StatusInternalServerError, ""
}

// stream runs op with an NDJSON writer that sends the 200 header with the
// first line. If op fails before writing anything with a refusal (busy,
// unavailable), the answer is that error status; otherwise the stream ends
// with op's Finish line.
func stream(w http.ResponseWriter, req *http.Request, op func(context.Context, LineWriter) error) {
	s := &lazyStream{w: w}
	err := op(req.Context(), s)
	if !s.started {
		if status, code := errorStatus(err); err != nil && code != "" {
			writeAPIError(w, status, code, err.Error())
			return
		}
	}
	_ = s.WriteLine(Finish(err))
}

// lazyStream is an NDJSON LineWriter that starts the response on its first
// line.
type lazyStream struct {
	w       http.ResponseWriter
	started bool
	lw      LineWriter
}

func (s *lazyStream) WriteLine(l Line) error {
	if !s.started {
		s.started = true
		h := s.w.Header()
		h.Set("Content-Type", "application/x-ndjson")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		s.w.WriteHeader(http.StatusOK)
		rc := http.NewResponseController(s.w)
		s.lw = NDJSONWriter(s.w, func() { _ = rc.Flush() })
	}
	return s.lw.WriteLine(l)
}
