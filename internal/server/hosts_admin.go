package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// agentImage is the image the agent snippet uses (the server's own image).
const agentImage = "ghcr.io/fahed-alhammadi/boxship:latest"

// hostIDAlphabet is base32 in lower case: host IDs match validate.HostID.
const hostIDAlphabet = "abcdefghijklmnopqrstuvwxyz234567"

// newHostID returns 12 random base32 characters (60 bits).
func newHostID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = hostIDAlphabet[b[i]&31]
	}
	return string(b), nil
}

// newJoinToken returns a join token ("bsj_" + 32 random bytes, base64url)
// and its SHA-256, the only form that is stored.
func newJoinToken() (token string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token = "bsj_" + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	return token, sum[:], nil
}

type hostNameBody struct {
	Name string `json:"name"`
}

// joinTokenJSON is shown once: the token is never stored or sent again.
type joinTokenJSON struct {
	JoinToken string    `json:"joinToken"`
	ExpiresAt time.Time `json:"expiresAt"`
	Image     string    `json:"image"`
}

type addHostJSON struct {
	Host hosts.Host `json:"host"`
	joinTokenJSON
}

// decodeHostName reads {name} and validates it; on failure the response
// has been written.
func decodeHostName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body hostNameBody
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return "", false
	}
	name := strings.TrimSpace(body.Name)
	if !validate.HostName(name) {
		writeFieldError(w, "name", "use 1 to 64 letters, digits, spaces, '_', '.' or '-', starting with a letter or digit")
		return "", false
	}
	return name, true
}

// adminHostParam validates {hostID}; unknown format → 404.
func adminHostParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "hostID")
	if !validate.HostID(id) {
		writeError(w, http.StatusNotFound, "unknown host")
		return "", false
	}
	return id, true
}

// hostView returns the host as GET /hosts shows it to an admin, falling
// back to the bare row when the registry does not know it.
func (s *server) hostView(ctx context.Context, row store.HostRow) hosts.Host {
	return s.withAddresses(ctx, []hosts.Host{s.hostViewBare(ctx, row)})[0]
}

func (s *server) hostViewBare(ctx context.Context, row store.HostRow) hosts.Host {
	if s.Hosts != nil {
		if h, _, err := s.Hosts.Get(ctx, row.ID); err == nil {
			return h
		}
	}
	h := hosts.Host{ID: row.ID, Name: row.Name, Kind: row.Kind, Status: hosts.Pending}
	if row.Kind == store.HostKindLocal {
		h.Status = hosts.Online
	}
	return h
}

// withAddresses fills in each host's address (Host settings) on a copy of
// list. A read error leaves the addresses empty: the list still works,
// only the port links are missing.
func (s *server) withAddresses(ctx context.Context, list []hosts.Host) []hosts.Host {
	addrs, err := s.Store.HostAddresses(ctx)
	if err != nil {
		s.Logger.Error("read host addresses", "err", err)
		return list
	}
	out := make([]hosts.Host, len(list))
	for i, h := range list {
		h.Address = addrs[h.ID]
		out[i] = h
	}
	return out
}

type hostAddressBody struct {
	Address string `json:"address"`
}

// handleHostAddress sets the address a host's published ports are reached
// at (an IP or a domain name; "" clears it).
func (s *server) handleHostAddress(w http.ResponseWriter, r *http.Request) {
	id, ok := adminHostParam(w, r)
	if !ok {
		return
	}
	var body hostAddressBody
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	addr := strings.ToLower(strings.TrimSpace(body.Address))
	if addr != "" && !validate.HostAddress(addr) {
		writeFieldError(w, "address", "use an IP address or a domain name, without http://, a port or a path")
		return
	}
	err := s.Store.SetHostAddress(r.Context(), id, addr)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "unknown host")
		return
	}
	if err != nil {
		s.Logger.Error("set host address", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	row, err := s.Store.HostByID(r.Context(), id)
	if err != nil {
		s.Logger.Error("read host", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, s.hostView(r.Context(), row))
}

// issueToken stores a new join token for hostID and returns it.
func (s *server) issueToken(ctx context.Context, hostID string) (joinTokenJSON, error) {
	token, hash, err := newJoinToken()
	if err != nil {
		return joinTokenJSON{}, err
	}
	expires := s.now().UTC().Add(s.settings().AgentJoinTokenTTL()).Truncate(time.Second)
	if err := s.Store.SetJoinToken(ctx, hostID, hash, expires); err != nil {
		return joinTokenJSON{}, err
	}
	return joinTokenJSON{JoinToken: token, ExpiresAt: expires, Image: agentImage}, nil
}

func (s *server) handleAddHost(w http.ResponseWriter, r *http.Request) {
	name, ok := decodeHostName(w, r)
	if !ok {
		return
	}
	id, err := newHostID()
	if err != nil {
		s.Logger.Error("new host id", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	row, err := s.Store.CreateHost(r.Context(), id, name)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a host with this name already exists")
		return
	}
	if err != nil {
		s.Logger.Error("create host", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	tok, err := s.issueToken(r.Context(), id)
	if err != nil {
		s.Logger.Error("issue join token", "host", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.Logger.Info("host added", "host", id, "name", name)
	writeJSON(w, http.StatusCreated, addHostJSON{Host: s.hostView(r.Context(), row), joinTokenJSON: tok})
}

func (s *server) handleRenameHost(w http.ResponseWriter, r *http.Request) {
	id, ok := adminHostParam(w, r)
	if !ok {
		return
	}
	name, ok := decodeHostName(w, r)
	if !ok {
		return
	}
	err := s.Store.RenameHost(r.Context(), id, name)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "unknown host")
		return
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "a host with this name already exists")
		return
	case err != nil:
		s.Logger.Error("rename host", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if id == store.LocalHostID && s.LocalHost != nil {
		s.LocalHost.SetName(name)
	}
	row, err := s.Store.HostByID(r.Context(), id)
	if err != nil {
		s.Logger.Error("read renamed host", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, s.hostView(r.Context(), row))
}

func (s *server) handleHostToken(w http.ResponseWriter, r *http.Request) {
	id, ok := adminHostParam(w, r)
	if !ok {
		return
	}
	if id == store.LocalHostID {
		writeError(w, http.StatusConflict, "the local host needs no agent")
		return
	}
	tok, err := s.issueToken(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "unknown host")
		return
	}
	if err != nil {
		s.Logger.Error("issue join token", "host", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	// After the key is revoked in the table, so the agent cannot connect
	// again with it in between.
	if s.Hub != nil {
		s.Hub.Disconnect(id, tunnel.CloseRepaired, "a new join token was issued for this host; the old agent key is revoked")
	}
	s.Logger.Info("host re-paired: new join token, agent key revoked", "host", id)
	writeJSON(w, http.StatusOK, tok)
}

func (s *server) handleRemoveHost(w http.ResponseWriter, r *http.Request) {
	id, ok := adminHostParam(w, r)
	if !ok {
		return
	}
	if id == store.LocalHostID {
		writeError(w, http.StatusConflict, "the local host cannot be removed")
		return
	}
	err := s.Store.DeleteHost(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "unknown host")
		return
	}
	if err != nil {
		s.Logger.Error("remove host", "host", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if s.Hub != nil {
		s.Hub.Disconnect(id, tunnel.CloseRemoved, "this host was removed from BoxShip")
	}
	s.diskMu.Lock()
	delete(s.diskCache, id)
	delete(s.diskGen, id)
	s.diskMu.Unlock()
	s.Logger.Info("host removed", "host", id)
	w.WriteHeader(http.StatusNoContent)
}

type hostAccessJSON struct {
	Users []store.HostAccessUser `json:"users"`
	Teams []store.HostAccessTeam `json:"teams"`
}

func (s *server) handleHostAccess(w http.ResponseWriter, r *http.Request) {
	id, ok := adminHostParam(w, r)
	if !ok {
		return
	}
	if _, err := s.Store.HostByID(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "unknown host")
		return
	} else if err != nil {
		s.Logger.Error("host access", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	users, teams, err := s.Store.HostAccess(r.Context(), id)
	if err != nil {
		s.Logger.Error("host access", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, hostAccessJSON{Users: users, Teams: teams})
}
