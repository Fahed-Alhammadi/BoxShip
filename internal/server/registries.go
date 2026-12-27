package server

// Saved registry logins (Milestone 4, area B3): the admin API. Passwords
// are sealed with Deps.Secrets, bound to the row's id, address and user
// name, and never leave the server: answers carry hasPassword only.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// maxRegistryMessage caps the engine's login answer shown by Test.
const maxRegistryMessage = 512

// registryJSON is a Registry in web/src/api/types.ts. It has no password
// field on purpose.
type registryJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Address     string `json:"address"`
	Username    string `json:"username"`
	Shared      bool   `json:"shared"`
	HasPassword bool   `json:"hasPassword"`
	// PasswordVersion changes whenever a password is saved and says nothing
	// about it; the form sends it back in base.
	PasswordVersion string    `json:"passwordVersion"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

func toRegistryJSON(r store.RegistryRow) registryJSON {
	return registryJSON{
		ID: r.ID, Name: r.Name, Kind: r.Kind, Address: r.Address, Username: r.Username,
		Shared: r.Shared, HasPassword: len(r.Secret) > 0, PasswordVersion: sealedVersion(r.Secret), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// registryAAD binds a sealed registry password to its row, address and
// user name: a secret copied to another row, or a row whose address or
// user name was edited in the database, no longer opens.
func registryAAD(id int64, address, username string) []byte {
	return []byte(fmt.Sprintf("registry:%d|%s|%s", id, address, username))
}

// sealRegistry returns a seal callback for the store (nil Secrets: error).
func (s *server) sealRegistry(address, username, password string) func(id int64) ([]byte, error) {
	return func(id int64) ([]byte, error) {
		if s.Secrets == nil {
			return nil, errNoSecrets
		}
		return s.Secrets.Seal([]byte(password), registryAAD(id, address, username)), nil
	}
}

var errNoSecrets = errors.New("the server has no secret key")

// openRegistry opens a row's sealed password.
func (s *server) openRegistry(r store.RegistryRow) (string, error) {
	if s.Secrets == nil {
		return "", errNoSecrets
	}
	if len(r.Secret) == 0 {
		return "", errors.New("no password saved")
	}
	p, err := s.Secrets.Open(r.Secret, registryAAD(r.ID, r.Address, r.Username))
	if err != nil {
		return "", errors.New("the saved password does not open (sealed for another registry or key)")
	}
	return string(p), nil
}

// registryKind reports whether k is a known registry kind.
func registryKind(k string) bool {
	return k == validate.RegistryKindDockerHub || k == validate.RegistryKindGHCR || k == validate.RegistryKindV2
}

// registryParam parses {registryID}; 404 when it is not a positive number.
func registryParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "registryID"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "registry not found")
		return 0, false
	}
	return id, true
}

// registryTaken checks name and address ("" = not changing, not checked)
// against the other registries (except id) and writes 409 with the field
// when one is in use.
func (s *server) registryTaken(w http.ResponseWriter, ctx context.Context, id int64, name, address string) bool {
	all, err := s.Store.ListRegistries(ctx)
	if err != nil {
		s.Logger.Error("list registries", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return true
	}
	for _, o := range all {
		if o.ID == id {
			continue
		}
		if name != "" && strings.EqualFold(o.Name, name) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "a registry with this name exists", "field": "name"})
			return true
		}
		if address != "" && o.Address == address {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "a login for " + address + " is already saved (one per registry)", "field": "address"})
			return true
		}
	}
	return false
}

// writeRegistryStoreError maps store errors of a registry change.
func (s *server) writeRegistryStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "registry not found")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "a registry with this name or address exists")
	case errors.Is(err, store.ErrResealRequired):
		writeFieldError(w, "password", reauthMessage)
	case errors.Is(err, errNoSecrets):
		writeError(w, http.StatusServiceUnavailable, "registry logins need the server's secret key, which is not loaded")
	default:
		s.Logger.Error("save registry", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

const reauthMessage = "enter the password again to change the address or user name"

// handleListRegistries: admins see every registry, users the shared ones.
func (s *server) handleListRegistries(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	all, err := s.Store.ListRegistries(r.Context())
	if err != nil {
		s.Logger.Error("list registries", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := []registryJSON{}
	for _, reg := range all {
		if u.IsAdmin || reg.Shared {
			out = append(out, toRegistryJSON(reg))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type registryCreateJSON struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Address  string `json:"address"`
	Username string `json:"username"`
	Password string `json:"password"`
	Shared   bool   `json:"shared"`
}

// credentialField maps a RegistryCredential error to its field.
func credentialField(user, pass string) (string, string) {
	err := validate.RegistryCredential(user, pass)
	if err == nil {
		return "", ""
	}
	if strings.HasPrefix(err.Error(), "user name") {
		return "username", err.Error()
	}
	return "password", err.Error()
}

func (s *server) handleCreateRegistry(w http.ResponseWriter, r *http.Request) {
	var in registryCreateJSON
	if !decodeJSON(w, r, maxSmallBody, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !validate.RegistryName(in.Name) {
		writeFieldError(w, "name", "name must be 1-64 letters, digits, spaces, dots, dashes or underscores, starting with a letter or digit")
		return
	}
	if !registryKind(in.Kind) {
		writeFieldError(w, "kind", `kind must be "dockerhub", "ghcr" or "v2"`)
		return
	}
	addr, err := validate.RegistryAddress(in.Kind, in.Address)
	if err != nil {
		writeFieldError(w, "address", err.Error())
		return
	}
	if f, msg := credentialField(in.Username, in.Password); f != "" {
		writeFieldError(w, f, msg)
		return
	}
	if s.registryTaken(w, r.Context(), 0, in.Name, addr) {
		return
	}
	row, err := s.Store.CreateRegistry(r.Context(), store.RegistryRow{
		Name: in.Name, Kind: in.Kind, Address: addr, Username: in.Username, Shared: in.Shared,
	}, s.sealRegistry(addr, in.Username, in.Password))
	if err != nil {
		s.writeRegistryStoreError(w, err)
		return
	}
	u, _ := currentUser(r.Context())
	s.Logger.Info("registry added", "registry", row.ID, "address", row.Address, "shared", row.Shared, "by", u.Username)
	writeJSON(w, http.StatusCreated, toRegistryJSON(row))
}

type registryPatchJSON struct {
	Name     *string  `json:"name"`
	Shared   *bool    `json:"shared"`
	Password *string  `json:"password"`
	Address  *string  `json:"address"`
	Username *string  `json:"username"`
	Base     formBase `json:"base"` // optional: form_base.go
}

// registryForm is what the registry form changes, without the password.
type registryForm struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Username string `json:"username"`
	Shared   bool   `json:"shared"`
}

func (s *server) handleUpdateRegistry(w http.ResponseWriter, r *http.Request) {
	id, ok := registryParam(w, r)
	if !ok {
		return
	}
	var in registryPatchJSON
	if !decodeJSON(w, r, maxSmallBody, &in) {
		return
	}
	s.formMu.Lock()
	defer s.formMu.Unlock()
	// The kind never changes, so this read only serves validation (address
	// normalisation) and early answers; the change itself is applied to the
	// current row inside the store's transaction, with only the sent fields.
	row, err := s.Store.RegistryByID(r.Context(), id)
	if err != nil {
		s.writeRegistryStoreError(w, err)
		return
	}
	var ch store.RegistryChange
	var name, address string
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
		if !validate.RegistryName(name) {
			writeFieldError(w, "name", "name must be 1-64 letters, digits, spaces, dots, dashes or underscores, starting with a letter or digit")
			return
		}
		ch.Name = &name
	}
	ch.Shared = in.Shared
	if in.Address != nil {
		if address, err = validate.RegistryAddress(row.Kind, *in.Address); err != nil {
			writeFieldError(w, "address", err.Error())
			return
		}
		ch.Address = &address
	}
	ch.Username = in.Username
	stored := registryForm{row.Name, row.Address, row.Username, row.Shared}
	next := stored
	if ch.Name != nil {
		next.Name = name
	}
	if ch.Address != nil {
		next.Address = address
	}
	if ch.Username != nil {
		next.Username = *ch.Username
	}
	if ch.Shared != nil {
		next.Shared = *ch.Shared
	}
	changed, err := in.Base.changed(stored, next)
	if err != nil {
		s.writeRegistryStoreError(w, err)
		return
	}
	if in.Password != nil {
		changed = in.Base.withPassword(changed, *in.Password, row.Secret, map[string]string{"address": row.Address, "username": row.Username})
	}
	if refuseChanged(w, changed) {
		return
	}
	var reseal func(store.RegistryRow) ([]byte, error)
	switch {
	case in.Password != nil:
		user := row.Username
		if in.Username != nil {
			user = *in.Username
		}
		if f, msg := credentialField(user, *in.Password); f != "" {
			writeFieldError(w, f, msg)
			return
		}
		pass := *in.Password
		reseal = func(next store.RegistryRow) ([]byte, error) {
			return s.sealRegistry(next.Address, next.Username, pass)(next.ID)
		}
	case (in.Address != nil && address != row.Address) || (in.Username != nil && *in.Username != row.Username):
		writeFieldError(w, "password", reauthMessage)
		return
	}
	if s.registryTaken(w, r.Context(), id, name, address) {
		return
	}
	// A change of address or user name made meanwhile by someone else still
	// needs the password: the store re-checks against the current row.
	row, err = s.Store.UpdateRegistry(r.Context(), id, ch, reseal)
	if err != nil {
		s.writeRegistryStoreError(w, err)
		return
	}
	s.registryState.forget(id)
	u, _ := currentUser(r.Context())
	s.Logger.Info("registry changed", "registry", row.ID, "address", row.Address, "shared", row.Shared,
		"password", reseal != nil, "by", u.Username)
	writeJSON(w, http.StatusOK, toRegistryJSON(row))
}

func (s *server) handleDeleteRegistry(w http.ResponseWriter, r *http.Request) {
	id, ok := registryParam(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteRegistry(r.Context(), id); err != nil {
		s.writeRegistryStoreError(w, err)
		return
	}
	s.registryState.forget(id)
	u, _ := currentUser(r.Context())
	s.Logger.Info("registry removed", "registry", id, "by", u.Username)
	w.WriteHeader(http.StatusNoContent)
}

// registryTestJSON is POST /registries/test: a saved registry (id) or the
// form's values (kind, address, username, password), tried on hostId.
type registryTestJSON struct {
	HostID   string `json:"hostId"`
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Address  string `json:"address"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type registryTestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// handleTestRegistry asks the chosen host's engine to sign in (POST /auth):
// the server itself never contacts a registry. Host access applies like
// hostFor (denied or unknown → 404 "unknown host"), and the host must be
// online.
func (s *server) handleTestRegistry(w http.ResponseWriter, r *http.Request) {
	var in registryTestJSON
	if !decodeJSON(w, r, maxSmallBody, &in) {
		return
	}
	var login docker.AuthConfig
	switch {
	case in.ID != 0:
		if in.Kind != "" || in.Address != "" || in.Username != "" || in.Password != "" {
			writeError(w, http.StatusBadRequest, "give either id or kind, address, username and password")
			return
		}
		row, err := s.Store.RegistryByID(r.Context(), in.ID)
		if err != nil {
			s.writeRegistryStoreError(w, err)
			return
		}
		pass, err := s.openRegistry(row)
		if err != nil {
			s.Logger.Warn("registry credential unusable", "registry", row.ID, "address", row.Address, "err", err)
			writeJSON(w, http.StatusOK, registryTestResult{Message: "The saved password can't be used: " + err.Error() + ". Enter it again."})
			return
		}
		login = docker.AuthConfig{Username: row.Username, Password: pass, ServerAddress: row.Address}
	default:
		if !registryKind(in.Kind) {
			writeFieldError(w, "kind", `kind must be "dockerhub", "ghcr" or "v2"`)
			return
		}
		addr, err := validate.RegistryAddress(in.Kind, in.Address)
		if err != nil {
			writeFieldError(w, "address", err.Error())
			return
		}
		if f, msg := credentialField(in.Username, in.Password); f != "" {
			writeFieldError(w, f, msg)
			return
		}
		login = docker.AuthConfig{Username: in.Username, Password: in.Password, ServerAddress: addr}
	}
	api, ok := s.registryTestHost(w, r, in.HostID)
	if !ok {
		return
	}
	address := login.ServerAddress
	login.ServerAddress = engineAuthKey(address)
	status, err := api.RegistryLogin(r.Context(), login)
	res := registryTestResult{OK: err == nil, Message: status}
	if err != nil {
		res.Message = err.Error()
	}
	if res.Message == "" {
		res.Message = "Login Succeeded"
	}
	res.Message = redactSecret(res.Message, login.Password)
	if len(res.Message) > maxRegistryMessage {
		res.Message = res.Message[:maxRegistryMessage]
	}
	s.Logger.Info("registry login test", "host", in.HostID, "address", address, "ok", res.OK)
	writeJSON(w, http.StatusOK, res)
}

// registryTestHost resolves the Test host for the signed-in user with
// hostFor's rules: an invalid, unknown or denied id is 404 "unknown host";
// an offline host is 503.
func (s *server) registryTestHost(w http.ResponseWriter, r *http.Request, id string) (docker.API, bool) {
	u, _ := currentUser(r.Context())
	if s.Hosts == nil || !validate.HostID(id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown host", "field": "hostId"})
		return nil, false
	}
	allowed, err := s.canUseHost(r.Context(), u, id)
	if err != nil {
		s.Logger.Error("check host access", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return nil, false
	}
	if !allowed {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown host", "field": "hostId"})
		return nil, false
	}
	h, api, err := s.Hosts.Get(r.Context(), id)
	if errors.Is(err, hosts.ErrUnknownHost) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown host", "field": "hostId"})
		return nil, false
	}
	if err != nil {
		s.Logger.Error("get host", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return nil, false
	}
	if h.Status != hosts.Online {
		msg := h.Error
		if msg == "" {
			msg = "the host is offline"
		}
		writeError(w, http.StatusServiceUnavailable, msg)
		return nil, false
	}
	return api, true
}

// redactSecret replaces every occurrence of secret in msg (an engine
// message could echo what it was sent): as is, JSON-escaped (inside a
// quoted error body) and URL query-escaped.
func redactSecret(msg, secret string) string {
	if secret == "" {
		return msg
	}
	forms := []string{secret, url.QueryEscape(secret)}
	if b, err := json.Marshal(secret); err == nil {
		forms = append(forms, string(b[1:len(b)-1]))
	}
	// Longer forms first, so a shorter one never splits a longer match.
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	for _, f := range forms {
		msg = strings.ReplaceAll(msg, f, "[redacted]")
	}
	return msg
}
