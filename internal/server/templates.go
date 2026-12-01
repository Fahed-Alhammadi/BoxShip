package server

// App template handlers (Milestone 4, area B4): the catalogue, its refresh,
// and creating a stack from a stack template (fetched once, saved, never
// deployed).

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/safefetch"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/templates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// maxTemplateStackBody caps POST /hosts/{h}/templates/{id}/stack: a name and
// at most a few dozen variables of at most 4 KiB each.
const maxTemplateStackBody = 512 << 10

// templatesJSON is GET /api/templates.
type templatesJSON struct {
	Source    templates.Source     `json:"source"`
	Skipped   int                  `json:"skipped"`
	Templates []templates.Template `json:"templates"`
}

// visibleTemplates lists the catalogue as u may see it: administrator-only
// templates are hidden from users, and so are the list's full address (its
// query may carry a token) and the fetch error (it may name internal
// addresses): users see the host and a generic message.
func (s *server) visibleTemplates(r *http.Request, u store.User) templatesJSON {
	ts, skipped, src := s.templateCatalogue().List(r.Context())
	if !u.IsAdmin {
		src.URL = urlHost(src.URL)
		if src.Error != "" {
			src.Error = "the administrator's template list could not be loaded"
		}
	}
	out := templatesJSON{Source: src, Skipped: skipped, Templates: make([]templates.Template, 0, len(ts))}
	for _, t := range ts {
		if t.AdministratorOnly && !u.IsAdmin {
			continue
		}
		out.Templates = append(out.Templates, t)
	}
	return out
}

func (s *server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	writeJSON(w, http.StatusOK, s.visibleTemplates(r, u))
}

// handleTemplatesRefresh drops the cached admin list, fetches it again and
// answers like GET /api/templates.
func (s *server) handleTemplatesRefresh(w http.ResponseWriter, r *http.Request) {
	s.templateCatalogue().Refresh(r.Context())
	u, _ := currentUser(r.Context())
	writeJSON(w, http.StatusOK, s.visibleTemplates(r, u))
}

// templateStackRequest is the body of POST /hosts/{h}/templates/{id}/stack.
type templateStackRequest struct {
	Name string            `json:"name"`
	Env  map[string]string `json:"env"`
}

// handleTemplateStack creates a stack from a stack template: the variables
// are checked against the template's fields and written as .env, the
// compose file is fetched once from the template's repository, and the
// stack is saved (not deployed) for the user to review.
func (s *server) handleTemplateStack(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	u, _ := currentUser(r.Context())
	id := chi.URLParam(r, "templateID")
	if !templates.ValidID(id) {
		writeError(w, http.StatusNotFound, "unknown template")
		return
	}
	var req templateStackRequest
	if !decodeJSON(w, r, maxTemplateStackBody, &req) {
		return
	}
	t, found := s.templateCatalogue().Find(r.Context(), id)
	if !found || t.Type != templates.TypeStack || t.Repository == nil || (t.AdministratorOnly && !u.IsAdmin) {
		writeError(w, http.StatusNotFound, "unknown template")
		return
	}
	if !validate.StackName(req.Name) {
		writeError(w, http.StatusBadRequest, "stack name must be 1-63 lower-case letters, digits, _ or -, starting with a letter or digit")
		return
	}
	env, err := templateEnvFile(t, req.Env)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	v := s.settings()
	text, err := templates.FetchStackFile(r.Context(), *t.Repository, safefetch.Options{
		AllowPrivate: v.FetchPrivateNetworks,
		MaxBytes:     v.StackFileLimitBytes(),
		Timeout:      safefetch.DefaultTimeout,
	})
	if err != nil {
		s.Logger.Info("template stack fetch failed", "template", t.ID, "host", h.ID, "user", u.Username, "err", err)
		msg := err.Error()
		if !u.IsAdmin {
			// The details (addresses, refusal reasons) stay in the log.
			host := urlHost(t.Repository.URL)
			var fe *templates.FetchError
			if errors.As(err, &fe) {
				host = fe.Host
			}
			msg = "could not fetch the compose file from " + host + "; paste it into a new stack instead"
		}
		writeError(w, http.StatusBadGateway, msg)
		return
	}
	ref := t.Repository.URL
	if t.Repository.Ref != "" {
		ref += "#" + t.Repository.Ref
	}
	st, err := s.createStack(r.Context(), u, h.ID, StackInput{
		Name:       req.Name,
		Compose:    text,
		Env:        env,
		SourceKind: SourceGit,
		SourceRef:  ref,
	})
	if err != nil {
		s.writeStackError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, st)
}

// urlHost is the host[:port] of an address ("" when there is none).
func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// templateEnvFile builds the stack's .env from the user's values: only the
// template's variables, presets at the template's value, selects one of
// their options, every value one line, quoted so it reads back exactly.
func templateEnvFile(t templates.Template, in map[string]string) (string, error) {
	known := make(map[string]bool, len(t.Env))
	for _, f := range t.Env {
		known[f.Name] = true
	}
	for name := range in {
		if !known[name] {
			if !validate.EnvName(name) {
				return "", fmt.Errorf("invalid variable name")
			}
			return "", fmt.Errorf("%s is not a variable of this template", name)
		}
	}
	var b strings.Builder
	for _, f := range t.Env {
		input, given := in[f.Name]
		v, err := f.Value(input, given)
		if err != nil {
			return "", err
		}
		if !validate.TemplateEnvValue(v) {
			return "", fmt.Errorf("%s must be one line of at most %d bytes", f.Name, validate.MaxTemplateEnvValue)
		}
		q, err := compose.QuoteEnv(v)
		if err != nil {
			return "", fmt.Errorf("%s: %v", f.Name, err)
		}
		b.WriteString(f.Name + "=" + q + "\n")
	}
	return b.String(), nil
}
