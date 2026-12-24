package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// pullPolicy says when create/recreate pulls the image first: "missing"
// (the default), "always" or "never". JSON true/false are accepted as
// "always"/"never".
type pullPolicy string

const (
	pullMissing pullPolicy = "missing"
	pullAlways  pullPolicy = "always"
	pullNever   pullPolicy = "never"
)

func (p *pullPolicy) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch v := v.(type) {
	case nil:
		*p = pullMissing
		return nil
	case bool:
		*p = pullNever
		if v {
			*p = pullAlways
		}
		return nil
	case string:
		switch pullPolicy(v) {
		case pullMissing, pullAlways, pullNever:
			*p = pullPolicy(v)
			return nil
		case "":
			*p = pullMissing
			return nil
		}
	}
	return errors.New(`pull must be "missing", "always" or "never"`)
}

type createBody struct {
	Spec  *docker.ContainerSpec `json:"spec"`
	Pull  pullPolicy            `json:"pull"`
	Start *bool                 `json:"start"` // default true
}

type recreateBody struct {
	Spec *docker.ContainerSpec `json:"spec"`
	// Pull: "missing" (default) pulls only when the image is not on the host.
	Pull pullPolicy `json:"pull"`
	// Force recreates even when other containers depend on this one.
	Force bool `json:"force"`
}

type createResponse struct {
	ID       string   `json:"id"`
	Warnings []string `json:"warnings"`
}

// validSpec writes a 400 field error and returns false when spec is
// missing or invalid.
func validSpec(w http.ResponseWriter, spec *docker.ContainerSpec) bool {
	if spec == nil {
		writeFieldError(w, "spec", "spec is required")
		return false
	}
	if errs := spec.Validate(); len(errs) > 0 {
		writeFieldError(w, errs[0].Field, errs[0].Message)
		return false
	}
	return true
}

// writeEngineError is writeDockerError keeping the engine's text for not
// found too ("No such image: …", "network x not found").
func writeEngineError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, docker.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, docker.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, docker.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

func isNoSuchImage(err error) bool {
	return errors.Is(err, docker.ErrNotFound) && strings.Contains(strings.ToLower(err.Error()), "no such image")
}

// pullImage pulls ref through the host's registry credentials and waits
// for the pull to finish; an error reported inside the progress stream is
// returned as an error.
func (s *server) pullImage(ctx context.Context, api docker.API, hostID, ref string) error {
	auth, err := s.registryAuth(ctx, hostID, ref)
	if err != nil {
		return fmt.Errorf("registry credentials: %w", err)
	}
	rc, err := api.PullImage(ctx, ref, docker.PullOptions{RegistryAuth: auth})
	if err != nil {
		return err
	}
	defer rc.Close()
	return pullStreamError(rc)
}

// pullStreamError reads an engine pull stream to the end and returns its
// first error message, if any.
func pullStreamError(r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var m struct {
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if msg := m.ErrorDetail.Message; msg != "" {
			return errors.New(msg)
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
	}
	return sc.Err()
}

func (s *server) handleCreateContainer(w http.ResponseWriter, r *http.Request) {
	var body createBody
	if !decodeJSON(w, r, maxSpecBody, &body) || !validSpec(w, body.Spec) {
		return
	}
	base := docker.CreateRequest{Config: &container.Config{}, Host: &container.HostConfig{}}
	if errs := body.Spec.ValidateFor(base); len(errs) > 0 {
		writeFieldError(w, errs[0].Field, errs[0].Message)
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	ctx, hostID, spec := r.Context(), chi.URLParam(r, "hostID"), *body.Spec
	policy := body.Pull
	if policy == "" {
		policy = pullMissing
	}
	canPull := !docker.IsImageID(spec.Image)
	pull := func() bool {
		if err := s.pullImage(ctx, api, hostID, spec.Image); err != nil {
			writeEngineError(w, fmt.Errorf("pull %s: %w", spec.Image, err))
			return false
		}
		return true
	}

	if policy == pullAlways && canPull && !pull() {
		return
	}
	req := spec.Apply(base)
	id, warnings, err := api.CreateContainer(ctx, req)
	if err != nil && policy == pullMissing && canPull && isNoSuchImage(err) {
		if !pull() {
			return
		}
		id, warnings, err = api.CreateContainer(ctx, req)
	}
	if err != nil {
		writeEngineError(w, err)
		return
	}
	if body.Start == nil || *body.Start {
		if err := api.ContainerAction(ctx, id, docker.Start); err != nil {
			// Leave nothing half made: the user fixes the form and retries.
			msg := "the container was created but did not start: " + err.Error()
			if rerr := api.RemoveContainer(context.WithoutCancel(ctx), id, true, false); rerr != nil {
				msg += "; it is kept (not started)"
			} else {
				msg += "; it was removed again"
			}
			writeEngineError(w, wrapMessage(err, msg))
			return
		}
	}
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, http.StatusCreated, createResponse{ID: id, Warnings: warnings})
}

// wrapMessage keeps err's kind with a new text.
func wrapMessage(err error, msg string) error { return &messageError{msg: msg, err: err} }

type messageError struct {
	msg string
	err error
}

func (e *messageError) Error() string { return e.msg }
func (e *messageError) Unwrap() error { return e.err }

func (s *server) handleContainerSpec(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	req, _, err := docker.CurrentRequest(r.Context(), api, id)
	if err != nil {
		writeDockerError(w, err, "container")
		return
	}
	writeJSON(w, http.StatusOK, docker.SpecOf(req))
}

// recreateLocks holds the host+container IDs being recreated, so two edits
// of one container cannot interleave.
var recreateLocks = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// lockRecreate claims key; the returned func releases it. ok is false when
// another recreate of the same container is running.
func lockRecreate(key string) (unlock func(), ok bool) {
	recreateLocks.Lock()
	defer recreateLocks.Unlock()
	if recreateLocks.m[key] {
		return nil, false
	}
	recreateLocks.m[key] = true
	return func() {
		recreateLocks.Lock()
		delete(recreateLocks.m, key)
		recreateLocks.Unlock()
	}, true
}

func (s *server) handleRecreateContainer(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	var body recreateBody
	if !decodeJSON(w, r, maxSpecBody, &body) || !validSpec(w, body.Spec) {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	if s.refuseSelf(w, r, api, id) {
		return
	}
	ctx, hostID, spec := r.Context(), chi.URLParam(r, "hostID"), *body.Spec
	d, err := api.InspectContainer(ctx, id)
	if err != nil {
		writeDockerError(w, err, "container")
		return
	}
	unlock, ok := lockRecreate(hostID + "/" + d.Summary.ID)
	if !ok {
		writeError(w, http.StatusConflict, "an edit of this container is already running")
		return
	}
	defer unlock()

	policy := body.Pull
	if policy == "" {
		policy = pullMissing
	}
	opts := docker.RecreateOptions{Force: body.Force}
	pull := func(ctx context.Context, ref string) error { return s.pullImage(ctx, api, hostID, ref) }
	if !docker.IsImageID(spec.Image) {
		switch policy {
		case pullAlways:
			opts.Pull = pull
		case pullMissing:
			// Pull only when the image is not on the host yet.
			if _, err := api.ImageConfig(ctx, spec.Image); errors.Is(err, docker.ErrNotFound) {
				opts.Pull = pull
			}
		}
	}
	// The edit keeps a plan like an update: a server stop or a lost
	// connection in the middle is recovered, and no BoxShip update starts
	// meanwhile.
	engine, oldID, end := api, d.Summary.ID, func(error) bool { return false }
	if s.Updater != nil && s.Jobs != nil {
		u, _ := currentUser(ctx)
		edit, err := s.Updater.BeginEdit(ctx, hostID, oldID, spec.Name, u.ID)
		if err != nil {
			s.writeUpdateError(w, err, "container")
			return
		}
		defer edit.Close()
		engine, end = edit.API(), func(err error) bool { return edit.End(ctx, err) }
	}
	newID, warnings, err := docker.Recreate(ctx, engine, oldID, spec, opts)
	unfinished := end(err)
	if err != nil {
		var re *docker.RecreateError
		if !errors.As(err, &re) {
			writeDockerError(w, err, "container")
			return
		}
		if re.RestoreErr != nil {
			s.Logger.Error("recreate: restoring the old container failed", "container", id, "kept_as", re.KeptAs, "err", re.RestoreErr)
		}
		if unfinished {
			writeEngineError(w, wrapMessage(err, err.Error()+". BoxShip looks at the container again as soon as the host answers; see the host's update history"))
			return
		}
		var dep *docker.DependantsError
		if errors.As(err, &dep) {
			// field "force" tells the UI to offer "recreate anyway".
			writeJSON(w, http.StatusConflict, map[string]string{"error": dep.Error(), "field": "force"})
			return
		}
		writeEngineError(w, err)
		return
	}
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, http.StatusOK, createResponse{ID: newID, Warnings: warnings})
}
