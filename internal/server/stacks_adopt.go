package server

// Adopt (Milestone 4, area B2): turn an external compose project into a
// BoxShip stack. The preview reads the project's files on its host
// with the locked-down helper container (read-only bind mount of each
// file's folder, no network, no capabilities but reading), makes relative
// paths absolute, merges several files, or rebuilds a file from the
// containers when nothing can be read. The user reviews the result, then
// creates the stack with adopt:true and deploys it like any other: compose
// matches the running containers by project name.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Adopt preview sources.
const (
	adoptFromHost      = "host"
	adoptMerged        = "merged"
	adoptReconstructed = "reconstructed"
)

// AdoptPreviewJSON is the answer of POST …/external-stacks/{project}/adopt-preview.
type AdoptPreviewJSON struct {
	Compose    string          `json:"compose"`
	Env        string          `json:"env"`
	Source     string          `json:"source"`
	Warnings   []compose.Issue `json:"warnings"`
	Unreadable []string        `json:"unreadable"`
}

// errHostFileMissing: the file (or its folder) does not exist on the host.
var errHostFileMissing = errors.New("not found on the host")

// readHostFile reads one file of the host through the bind helper: the
// file's folder is mounted read-only and the helper prints {"size":N} and
// the bytes (cmd/boxship/volumehelper.go). At most limit bytes, UTF-8.
func readHostFile(ctx context.Context, api docker.API, image, file string, limit int64) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, helperStartTimeout)
	defer cancel()
	var out bytes.Buffer
	res, err := docker.RunBindHelper(ctx, api, image, path.Dir(file),
		[]string{"read", path.Base(file), strconv.FormatInt(limit, 10)}, &out, limit+maxHeaderLine)
	switch {
	case errors.Is(err, docker.ErrNotFound):
		return "", errHostFileMissing
	case errors.Is(err, docker.ErrHelperOutputTooLarge):
		return "", fmt.Errorf("larger than %d KiB", limit>>10)
	case err != nil:
		return "", err
	}
	switch res.Exit {
	case 0:
	case helperExitNotFound:
		return "", errHostFileMissing
	case helperExitTooLarge:
		return "", fmt.Errorf("larger than %d KiB", limit>>10)
	default:
		msg := res.Stderr
		if msg == "" {
			msg = fmt.Sprintf("the helper failed (exit code %d)", res.Exit)
		}
		return "", errors.New(truncate(msg, 200))
	}
	all := out.Bytes()
	nl := bytes.IndexByte(all, '\n')
	if nl < 0 || nl >= maxHeaderLine {
		return "", errors.New("the helper sent an invalid answer")
	}
	head, body := all[:nl], all[nl+1:]
	var h struct {
		Size *int64 `json:"size"`
	}
	if json.Unmarshal(head, &h) != nil || h.Size == nil || *h.Size < 0 || *h.Size > limit {
		return "", errors.New("the helper sent an invalid answer")
	}
	if int64(len(body)) != *h.Size {
		return "", errors.New("the file changed while it was read")
	}
	text := string(body)
	if err := validate.StackText(text, limit); err != nil {
		return "", err
	}
	return text, nil
}

// helperImage is BoxShip's own image on the host ("" when it does not
// run in a container there).
func helperImage(ctx context.Context, t externalTarget) (string, error) {
	if t.h.SelfContainerID == "" {
		return "", nil
	}
	self, err := t.api.InspectContainer(ctx, t.h.SelfContainerID)
	if err != nil {
		return "", fmt.Errorf("cannot find BoxShip's own image: %w", err)
	}
	return self.Summary.ImageID, nil
}

func (s *server) handleAdoptPreview(w http.ResponseWriter, r *http.Request) {
	t, ok := s.externalSetup(w, r)
	if !ok || refuseProtected(w, t) {
		return
	}
	ctx := r.Context()
	limit := s.settings().StackFileLimitBytes()
	out := AdoptPreviewJSON{Warnings: []compose.Issue{}, Unreadable: []string{}}
	warn := func(code, format string, a ...any) {
		out.Warnings = append(out.Warnings, compose.Issue{Code: code, Message: fmt.Sprintf(format, a...)})
	}

	wd, files, envFile := projectLabels(t.containers)
	if wd != "" && !validate.AdoptPath(wd) {
		warn("invalid-path", "the project's working directory label is not a usable absolute path: %q", truncate(wd, 200))
		wd = ""
	}
	if len(files) > validate.MaxAdoptConfigFiles {
		warn("too-many-files", "the project uses %d compose files; at most %d are read", len(files), validate.MaxAdoptConfigFiles)
		out.Unreadable = append(out.Unreadable, files[validate.MaxAdoptConfigFiles:]...)
		files = files[:validate.MaxAdoptConfigFiles]
	}

	image, err := helperImage(ctx, t)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if image == "" {
		warn("no-helper", "BoxShip does not run in a container on this host, so it cannot read the project's files: paste the compose file and .env, or start from the reconstruction below")
	}

	var contents []string
	for _, f := range files {
		if !validate.AdoptPath(f) {
			warn("invalid-path", "%q is not a usable absolute path", truncate(f, 200))
			out.Unreadable = append(out.Unreadable, f)
			continue
		}
		if image == "" {
			out.Unreadable = append(out.Unreadable, f)
			continue
		}
		text, err := readHostFile(ctx, t.api, image, f, limit)
		if err != nil {
			warn("unreadable", "%s: %s", f, err.Error())
			out.Unreadable = append(out.Unreadable, f)
			continue
		}
		contents = append(contents, text)
	}

	// The .env: the label's file, or <working dir>/.env when it exists.
	envPath, envOptional := envFile, false
	if envPath == "" && wd != "" {
		envPath, envOptional = path.Join(wd, ".env"), true
	}
	if envPath != "" {
		switch {
		case !validate.AdoptPath(envPath):
			warn("invalid-path", "%q is not a usable absolute path", truncate(envPath, 200))
			out.Unreadable = append(out.Unreadable, envPath)
		case image == "":
			if !envOptional {
				out.Unreadable = append(out.Unreadable, envPath)
			}
		default:
			text, err := readHostFile(ctx, t.api, image, envPath, limit)
			switch {
			case err == nil:
				out.Env = text
			case errors.Is(err, errHostFileMissing) && envOptional:
			default:
				warn("unreadable", "%s: %s", envPath, err.Error())
				out.Unreadable = append(out.Unreadable, envPath)
			}
		}
	}

	if len(files) > 0 && len(contents) == len(files) && wd != "" {
		var text string
		var issues []compose.Issue
		var err error
		if len(contents) == 1 {
			out.Source = adoptFromHost
			text, issues, err = compose.RewriteRelative(contents[0], wd)
		} else {
			out.Source = adoptMerged
			text, issues, err = compose.Merge(contents, wd)
		}
		if err == nil {
			out.Compose = text
			out.Warnings = append(out.Warnings, issues...)
			writeJSON(w, http.StatusOK, out)
			return
		}
		warn("unreadable", "the compose file could not be prepared: %s", err.Error())
	} else if len(files) > 0 && len(contents) == len(files) {
		warn("invalid-path", "the project's working directory is unknown, so relative paths cannot be made absolute")
	}

	// Nothing usable: rebuild from the containers.
	out.Source = adoptReconstructed
	details := make([]docker.ContainerDetails, 0, len(t.containers))
	defaults := map[string]compose.ImageDefaults{}
	for _, c := range t.containers {
		d, err := t.api.InspectContainer(ctx, c.ID)
		if err != nil {
			warn("unreadable", "container %s: %s", c.Name, err.Error())
			continue
		}
		details = append(details, d)
		var in struct {
			Config struct{ Image string }
		}
		if json.Unmarshal(d.Raw, &in) == nil && in.Config.Image != "" {
			if _, seen := defaults[in.Config.Image]; !seen {
				if cfg, err := t.api.ImageConfig(ctx, in.Config.Image); err == nil && cfg != nil {
					defaults[in.Config.Image] = compose.ImageDefaults{Env: cfg.Env, Cmd: cfg.Cmd, Entrypoint: cfg.Entrypoint}
				}
			}
		}
	}
	text, _, issues := compose.Reconstruct(t.project, details, defaults)
	out.Compose = text
	out.Warnings = append(issues, out.Warnings...)
	writeJSON(w, http.StatusOK, out)
}
