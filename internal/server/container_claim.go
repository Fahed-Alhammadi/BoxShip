package server

// One change of a container at a time. An edit, an update, a rollback, a
// removal and a rename claim the container first, and are refused with 409
// while another one holds it or while an operation runs on its stack.
// Claims never wait, so their order cannot lock two requests against each
// other.

import (
	"net/http"
	"sync"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

const containerBusyCode = "container-busy"

// containerClaims holds the containers being changed: host ID + "/" +
// container ID, and host ID + "/name:" + name.
var containerClaims = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// stackHeldError refuses a change of a container while an operation runs on
// its stack.
type stackHeldError struct{ project string }

func (e stackHeldError) Error() string {
	return "an operation is running on the stack " + e.project + ": try again when it ends"
}

// claimContainer claims container id for one change and keeps operations on
// its compose project ("" = none) from starting meanwhile. names are the
// name it has and the one it gets: in the middle of an edit or update the
// old container has a temporary name and a new one, with another ID, has
// the old name. The refusals are updates.ErrContainerBusy and
// stackHeldError. release must be called, once.
func (s *server) claimContainer(hostID, id, project string, names ...string) (release func(), err error) {
	var keys []string
	if id != "" {
		keys = append(keys, hostID+"/"+id)
	}
	for _, n := range names {
		if n = trimSlash(n); n != "" {
			keys = append(keys, hostID+"/name:"+n)
		}
	}
	c := &containerClaims
	c.Lock()
	defer c.Unlock()
	for _, k := range keys {
		if c.m[k] {
			return nil, updates.ErrContainerBusy
		}
	}
	releaseStack, ok := s.holdStack(hostID, project)
	if !ok {
		return nil, stackHeldError{project}
	}
	for _, k := range keys {
		c.m[k] = true
	}
	return func() {
		c.Lock()
		for _, k := range keys {
			delete(c.m, k)
		}
		c.Unlock()
		releaseStack()
	}, nil
}

// claimItem is claimContainer for a container item of Update all.
func (s *server) claimItem(hostID string, it updates.AllItem) (func(), error) {
	return s.claimContainer(hostID, it.Container, it.Project, it.Target)
}

// claimRef is claimContainer for container ref (an ID or a name); newName is
// the name it gets ("" = unchanged). On a refusal the answer is written.
func (s *server) claimRef(w http.ResponseWriter, r *http.Request, hostID string, api docker.API, ref, newName string) (release func(), ok bool) {
	id, name, project := ref, ref, ""
	// A container that cannot be inspected is claimed as it was named: the
	// engine answers the change itself.
	if d, err := api.InspectContainer(r.Context(), ref); err == nil {
		id, name, project = d.Summary.ID, d.Summary.Name, d.Summary.ComposeProject
	}
	release, err := s.claimContainer(hostID, id, project, name, newName)
	if err != nil {
		s.writeUpdateError(w, err, "container")
		return nil, false
	}
	return release, true
}
