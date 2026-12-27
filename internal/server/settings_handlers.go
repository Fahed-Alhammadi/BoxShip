package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/settings"
)

// settingsRoutes adds Settings → Server (admin only).
func (s *server) settingsRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(requireAdmin)
		r.Get("/settings/server", s.handleGetServerSettings)
		r.Put("/settings/server", s.handlePutServerSettings)
	})
}

// requireAdmin answers 403 unless the signed-in user is an admin. It must
// run after requireSession.
func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := currentUser(r.Context()); !ok || !u.IsAdmin {
			writeError(w, http.StatusForbidden, "admin only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type serverSettingsJSON struct {
	Values    settings.Server   `json:"values"`
	Defaults  settings.Server   `json:"defaults"`
	Bounds    map[string][2]int `json:"bounds"`
	LogLevels []string          `json:"logLevels"`
}

func (s *server) serverSettingsResponse() serverSettingsJSON {
	return serverSettingsJSON{
		Values: s.settings(), Defaults: settings.Defaults(),
		Bounds: settings.Bounds, LogLevels: settings.LogLevels,
	}
}

func (s *server) handleGetServerSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.serverSettingsResponse())
}

func (s *server) handlePutServerSettings(w http.ResponseWriter, r *http.Request) {
	// Read before the lock: a slow client must not hold up others.
	var raw json.RawMessage
	if !decodeJSON(w, r, maxSmallBody, &raw) {
		return
	}
	s.formMu.Lock()
	defer s.formMu.Unlock()
	// Fields the body leaves out keep their current value, so a client
	// that does not know a newer setting cannot reset it.
	old := s.settings()
	body := struct {
		settings.Server
		Base formBase `json:"base"` // optional: form_base.go
	}{Server: old}
	if !decodeJSONFrom(w, bytes.NewReader(raw), maxSmallBody, &body) {
		return
	}
	v := body.Server
	if !s.checkBase(w, body.Base, old, v) {
		return
	}
	err := s.Settings.Update(r.Context(), v)
	var fe *settings.FieldError
	if errors.As(err, &fe) {
		writeFieldError(w, fe.Field, fe.Message)
		return
	}
	if err != nil {
		s.Logger.Error("update server settings", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.Logger.Info("server settings changed", "settings", v)
	writeJSON(w, http.StatusOK, s.serverSettingsResponse())
}
