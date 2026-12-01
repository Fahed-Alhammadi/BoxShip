package agent

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

// Info is the agent's /agent/v1/info answer.
type Info struct {
	Version         string    `json:"version"`
	Protocol        int       `json:"protocol"`
	Hostname        string    `json:"hostname"`
	SelfContainerID string    `json:"selfContainerId"`
	StartedAt       time.Time `json:"startedAt"`
	// Features lists the optional APIs this agent serves ("stacks" from
	// 0.4, "host" from 0.5); a missing entry means an older agent.
	Features []string `json:"features"`
	// SocketGID is the group of the agent's Docker socket (Milestone 6,
	// new in 1.0): the server adds it to the updater helper it starts on
	// this host, so a group-owned socket works. 0 means unknown (an engine
	// reached over TCP, or a socket that could not be read).
	SocketGID int `json:"socketGid"`
}

// infoState is what /agent/v1/info reports; the identity part is
// refreshed on each connect.
type infoState struct {
	mu         sync.Mutex
	info       Info
	dockerHost string // BOXSHIP_DOCKER_HOST: the socket whose group SocketGID reports
}

func (s *infoState) set(hostname, selfID string) {
	s.mu.Lock()
	s.info.Hostname, s.info.SelfContainerID = hostname, selfID
	s.mu.Unlock()
}

// setDockerHost sets the engine address whose socket group /agent/v1/info
// reports (newInfoState reads BOXSHIP_DOCKER_HOST as LoadConfig does).
func (s *infoState) setDockerHost(host string) {
	s.mu.Lock()
	s.dockerHost = host
	s.mu.Unlock()
}

func (s *infoState) get() Info {
	s.mu.Lock()
	info, host := s.info, s.dockerHost
	s.mu.Unlock()
	info.SocketGID = socketGID(host)
	return info
}

// socketGID is the group ID of the unix socket of a BOXSHIP_DOCKER_HOST value,
// or 0 (TCP, missing or unreadable socket). It is read at every request,
// so a socket re-created with another group is reported as it is now.
func socketGID(dockerHost string) int {
	network, path, err := DockerAddr(dockerHost)
	if err != nil || network != "unix" {
		return 0
	}
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Gid) > math.MaxInt32 {
		return 0
	}
	return int(st.Gid)
}

// envDockerHost reads BOXSHIP_DOCKER_HOST as LoadConfig does.
func envDockerHost(getenv func(string) string) string {
	if v := strings.TrimSpace(getenv("BOXSHIP_DOCKER_HOST")); v != "" {
		return v
	}
	return DefaultDockerHost
}

// apiHandler is the agent's HTTP API, reachable only through agent
// streams the server opens (it never listens on a port): /agent/v1/info,
// the stacks API (stacks.Handler) when stacksAPI is not nil, and the host
// metrics API (hostprobe.Handler) when hostAPI is not nil.
func apiHandler(st *infoState, stacksAPI, hostAPI http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /agent/v1/info", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(st.get())
	})
	if stacksAPI != nil {
		mux.Handle(stacks.AgentPath, stacksAPI)
		mux.Handle(stacks.AgentPath+"/", stacksAPI)
	}
	if hostAPI != nil {
		mux.Handle(hostprobe.AgentPath, hostAPI)
		mux.Handle(hostprobe.AgentPath+"/", hostAPI)
	}
	return mux
}

func newInfoState(started time.Time, features []string) *infoState {
	if features == nil {
		features = []string{}
	}
	return &infoState{info: Info{
		Version: version.Version, Protocol: tunnel.Protocol, StartedAt: started.UTC(), Features: features,
	}, dockerHost: envDockerHost(os.Getenv)}
}
