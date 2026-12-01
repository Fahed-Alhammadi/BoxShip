package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// writeJSON writes v as a JSON response with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError writes {"error": msg} with the given status.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeFieldError writes 400 {"error": msg, "field": field}; field is the
// JSON path of the bad input ("sessionTtlHours", "ports[1].hostPort").
func writeFieldError(w http.ResponseWriter, field, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg, "field": field})
}

// writeDockerError maps engine errors to HTTP responses: not found → 404
// "<what> not found"; conflict → 409 and invalid → 400 with the engine's
// text; anything else → 502 with the error text.
func writeDockerError(w http.ResponseWriter, err error, what string) {
	switch {
	case errors.Is(err, docker.ErrNotFound):
		writeError(w, http.StatusNotFound, what+" not found")
	case errors.Is(err, docker.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, docker.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}
