package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

const selfContainerMessage = "this is BoxShip's own container"

// refuseSelf writes 409 and returns true when ref (an ID, ID prefix or
// name, already validated) is one of the request host's protected
// containers: BoxShip's own container on that host (the server, or
// the agent on an agent host) and, when hosts share an engine, the BoxShip
// containers of those hosts too. Use it before stop, kill, pause, rename,
// remove, recreate and network disconnect. Restart is allowed.
func (s *server) refuseSelf(w http.ResponseWriter, r *http.Request, api docker.API, ref string) bool {
	h, _, err := s.Hosts.Get(r.Context(), chi.URLParam(r, "hostID"))
	if err != nil {
		return false
	}
	if isProtectedContainer(r, api, protectedIDs(h), ref) {
		writeError(w, http.StatusConflict, selfContainerMessage)
		return true
	}
	return false
}

// protectedIDs is h.ProtectedContainerIDs, or its self container when a
// registry did not fill the list (a bare Local in tests).
func protectedIDs(h hosts.Host) []string {
	if len(h.ProtectedContainerIDs) > 0 {
		return h.ProtectedContainerIDs
	}
	if h.SelfContainerID != "" {
		return []string{h.SelfContainerID}
	}
	return nil
}

// isProtectedContainer reports whether ref resolves to one of protected,
// without writing a response. The engine resolves ref (names win over ID
// prefixes there); if it cannot, a ref that prefixes one of them counts.
func isProtectedContainer(r *http.Request, api docker.API, protected []string, ref string) bool {
	if len(protected) == 0 {
		return false
	}
	if d, err := api.InspectContainer(r.Context(), ref); err == nil {
		for _, id := range protected {
			if d.Summary.ID == id {
				return true
			}
		}
		return false
	}
	for _, id := range protected {
		if strings.HasPrefix(id, ref) {
			return true
		}
	}
	return false
}
