package hosts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

// Default probe timing of connected agents.
const (
	defaultProbeInterval = 30 * time.Second
	defaultProbeTimeout  = 5 * time.Second
)

// Hub is the registry of agent hosts: the rows of the hosts table (kind
// "agent") combined with their live tunnel sessions.
//
// A host's identity always comes from the server's own records: the server
// looks the agent up by its pinned key or join token before Attach, and the
// hub never reads a host ID from anything the agent sends.
type Hub struct {
	st     *store.Store
	logger *slog.Logger

	// Now is the clock; tests replace it. ProbeInterval and ProbeTimeout
	// time the engine check of connected agents (30 s and 5 s when zero).
	// Set them before the first Attach.
	Now           func() time.Time
	ProbeInterval time.Duration
	ProbeTimeout  time.Duration

	local *Local // the server's own engine, for same-engine checks (SetLocal)

	mu            sync.Mutex
	live          map[string]*agentConn
	closed        bool
	wg            sync.WaitGroup
	localEngineID string // last engine ID of the local host, learned by probes
	onChange      func() // see OnChange
}

// agentConn is one live agent session. The fields after mu-guarded are
// written only under Hub.mu.
type agentConn struct {
	sess *tunnel.ServerSession
	api  docker.API
	info AgentInfo // version, warning, hostname, connectedAt, fingerprint, remoteAddr

	// Guarded by Hub.mu.
	status      Status
	err         string
	engine      docker.EngineInfo
	engineID    string // engine ID the agent's engine reports (a claim)
	selfID      string // verified self container ID, or ""
	selfChecked bool
	lastSeen    time.Time
	// sameEngineOK means engineID was confirmed against the hosts listed
	// in verifiedPeers (see verifySameEngine); only then is it reported.
	sameEngineOK  bool
	verifiedPeers string

	kick chan struct{} // asks watch for an early probe
}

// NewHub returns an empty hub over the hosts table.
func NewHub(st *store.Store, logger *slog.Logger) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	return &Hub{st: st, logger: logger, live: map[string]*agentConn{}}
}

// SetLocal gives the hub the server's own host, so an agent that claims to
// share the server's engine can be checked against it. Call it before the
// first Attach.
func (h *Hub) SetLocal(l *Local) { h.local = l }

// OnChange sets fn, called after a host's connection or status may have
// changed (agent connected or gone, engine check with another result). It
// runs on the hub's goroutines and must not block; it says nothing about
// which host, so a flood of changes can be answered with one List.
func (h *Hub) OnChange(fn func()) {
	h.mu.Lock()
	h.onChange = fn
	h.mu.Unlock()
}

func (h *Hub) changed() {
	h.mu.Lock()
	fn := h.onChange
	h.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// Recheck asks for an engine check of hostID now instead of at its next
// probe. It does nothing for a host that is not connected.
func (h *Hub) Recheck(hostID string) {
	h.mu.Lock()
	c := h.live[hostID]
	h.mu.Unlock()
	if c == nil {
		return
	}
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

func (h *Hub) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Hub) probeInterval() time.Duration {
	if h.ProbeInterval > 0 {
		return h.ProbeInterval
	}
	return defaultProbeInterval
}

func (h *Hub) probeTimeout() time.Duration {
	if h.ProbeTimeout > 0 {
		return h.ProbeTimeout
	}
	return defaultProbeTimeout
}

// Fingerprint is the display form of an agent's public key, like SSH:
// "SHA256:" and the unpadded base64 of the key's SHA-256.
func Fingerprint(pub []byte) string {
	if len(pub) == 0 {
		return ""
	}
	sum := sha256.Sum256(pub)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// Attach publishes a connected agent session for hostID, replacing (and
// closing with tunnel.CloseReplaced) an older session of the same host.
// hostID must come from the server's lookup of the agent's key or join
// token. The session's engine is checked right away and then every
// ProbeInterval; the agent's self container ID is used only after the
// engine confirmed it.
func (h *Hub) Attach(hostID string, sess *tunnel.ServerSession, info AgentInfo) {
	api, err := docker.NewDialerClient(sess.DockerDialer())
	if err != nil {
		api = docker.Unavailable(err)
	}
	hello := sess.Hello()
	now := h.now()
	if info.ConnectedAt == nil {
		info.ConnectedAt = &now
	}
	if info.Version == "" {
		info.Version = hello.Version
	}
	if info.Hostname == "" {
		info.Hostname = hello.Hostname
	}
	info.Fingerprint = Fingerprint(hello.PublicKey)
	if info.RemoteAddr == "" {
		info.RemoteAddr = sess.RemoteAddr()
	}
	c := &agentConn{
		sess: sess, api: api, info: info,
		status: Unreachable, err: "the agent is connected; checking its Docker engine",
		lastSeen: now,
		kick:     make(chan struct{}, 1),
	}

	// Checked before publishing: a handshake that authenticated with a key
	// revoked meanwhile must not touch the host's current session.
	if code, reason, ok := h.checkKey(hostID, hello.PublicKey); !ok {
		_ = sess.Close(code, reason)
		return
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		_ = sess.Close(tunnel.CloseGoingAway, "server shutting down")
		return
	}
	old := h.live[hostID]
	h.live[hostID] = c
	h.wg.Add(1)
	h.mu.Unlock()

	// Checked again after publishing: a removal or re-pair that changed the
	// row in between either finds this session (Disconnect closes it) or is
	// seen here. Only then does the older session make way.
	if code, reason, ok := h.checkKey(hostID, hello.PublicKey); !ok {
		h.mu.Lock()
		if h.live[hostID] == c {
			if old != nil && !isDone(old.sess) {
				h.live[hostID] = old
			} else {
				delete(h.live, hostID)
			}
		}
		h.mu.Unlock()
		_ = sess.Close(code, reason)
		h.wg.Done()
		return
	}
	if old != nil {
		h.logger.Warn("agent connected again; closing its older connection (two agents with the same key keep replacing each other)",
			"host", hostID, "remote", info.RemoteAddr)
		_ = old.sess.Close(tunnel.CloseReplaced, "replaced by a newer connection of this host")
	}
	h.logger.Info("agent connected", "host", hostID, "version", info.Version, "remote", info.RemoteAddr)
	h.changed()
	go h.watch(hostID, c)
}

// checkKey reports whether hostID is an agent host with pub pinned; if
// not, the close code and reason for the session.
func (h *Hub) checkKey(hostID string, pub []byte) (tunnel.CloseCode, string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), h.probeTimeout())
	defer cancel()
	row, err := h.st.HostByID(ctx, hostID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return tunnel.CloseRemoved, "this host was removed from BoxShip", false
	case err != nil:
		h.logger.Error("check agent host", "host", hostID, "err", err)
		return tunnel.CloseGoingAway, "server error, try again", false
	case row.Kind != store.HostKindAgent || len(pub) == 0 || !bytes.Equal(row.AgentPublicKey, pub):
		return tunnel.CloseRepaired, "this agent's key was revoked: pair the host again", false
	}
	return 0, "", true
}

func isDone(s *tunnel.ServerSession) bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}

// watch probes c until its session ends, then marks the host offline.
func (h *Hub) watch(hostID string, c *agentConn) {
	defer h.wg.Done()
	select {
	case <-c.sess.Done():
	default:
		h.probe(hostID, c)
	}
	t := time.NewTicker(h.probeInterval())
	defer t.Stop()
	for {
		select {
		case <-c.sess.Done():
			h.mu.Lock()
			current := h.live[hostID] == c
			if current {
				delete(h.live, hostID)
			}
			h.mu.Unlock()
			if current {
				h.logger.Info("agent disconnected", "host", hostID)
				h.recordSeen(hostID, "")
				h.changed()
			}
			return
		case <-t.C:
			h.probe(hostID, c)
		case <-c.kick:
			h.probe(hostID, c)
		}
	}
}

func (h *Hub) recordSeen(hostID, lastErr string) {
	ctx, cancel := context.WithTimeout(context.Background(), h.probeTimeout())
	defer cancel()
	if err := h.st.RecordAgentSeen(ctx, hostID, h.now(), lastErr); err != nil {
		h.logger.Warn("record agent last seen", "host", hostID, "err", err)
	}
}

// maxProbeError caps the engine's error text kept for a host: it goes into
// every host list, and an agent host's engine is untrusted.
const maxProbeError = 500

// probe asks the agent host's engine (through the tunnel) whether it
// answers, learns its engine ID and verifies the agent's self container.
func (h *Hub) probe(hostID string, c *agentConn) {
	ctx, cancel := context.WithTimeout(context.Background(), h.probeTimeout())
	defer cancel()
	h.mu.Lock()
	engineID, selfID, selfChecked := c.engineID, c.selfID, c.selfChecked
	h.mu.Unlock()

	status, msg := Online, ""
	engine, err := c.api.Ping(ctx)
	if err != nil {
		status, msg = Unreachable, "Docker engine unreachable on this host: "+docker.PrintableText(err.Error(), maxProbeError)
		select {
		case <-c.sess.Done():
			return // the agent is gone; watch marks it offline
		default:
		}
	}
	if status == Online && engineID == "" {
		if hi, err := c.api.Info(ctx); err == nil {
			engineID = docker.PrintableText(hi.ID, docker.MaxInfoTextBytes)
		}
	}
	if status == Online && !selfChecked {
		claimed := c.sess.Hello().SelfContainerID
		if claimed == "" {
			selfChecked = true
		} else if d, err := c.api.InspectContainer(ctx, claimed); err == nil {
			selfChecked = true
			if d.Summary.ID == claimed {
				selfID = claimed
			} else {
				h.logger.Warn("agent reported a self container its engine does not confirm; ignoring it", "host", hostID)
			}
		} else if errors.Is(err, docker.ErrNotFound) {
			selfChecked = true
			h.logger.Warn("agent reported a self container that does not exist on its engine; ignoring it", "host", hostID)
		}
	}
	var sameOK bool
	var peers string
	if status == Online && engineID != "" && selfID != "" {
		sameOK, peers = h.verifySameEngine(ctx, hostID, engineID, selfID)
	}
	now := h.now()
	h.mu.Lock()
	statusChanged := c.status != status || c.err != msg
	c.status, c.err = status, msg
	if status == Online {
		c.engine = engine
		c.lastSeen = now
	}
	changed := c.engineID != engineID
	c.engineID, c.selfID, c.selfChecked = engineID, selfID, selfChecked
	c.sameEngineOK, c.verifiedPeers = sameOK, peers
	current := h.live[hostID] == c
	var others []*agentConn
	if changed && engineID != "" {
		// Hosts claiming the same engine re-check now instead of at their
		// next probe, so a pair shows up together.
		for id, o := range h.live {
			if id != hostID && o.engineID == engineID {
				others = append(others, o)
			}
		}
	}
	h.mu.Unlock()
	for _, o := range others {
		select {
		case o.kick <- struct{}{}:
		default:
		}
	}
	if current && status == Online {
		h.recordSeen(hostID, "")
	}
	if current && statusChanged {
		h.changed()
	}
}

// sameEnginePeersLocked lists the hosts other than hostID that claim
// engineID ("local" for the server's own engine), sorted. Caller holds h.mu.
func (h *Hub) sameEnginePeersLocked(hostID, engineID string) []string {
	var ids []string
	if h.localEngineID != "" && h.localEngineID == engineID {
		ids = append(ids, LocalID)
	}
	for id, o := range h.live {
		if id != hostID && o.engineID == engineID {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// verifySameEngine checks an agent's claim that its engine is engineID.
// The claim comes from the agent's own engine, which a compromised agent
// host controls, and it decides which containers other hosts protect. So
// it is accepted only if every other host with that engine ID (the
// server's own engine included) really runs the agent's self container,
// as a BoxShip container, on its engine. ok is true when the claim
// holds (or no other host shares the ID); peers lists the hosts it was
// checked against.
func (h *Hub) verifySameEngine(ctx context.Context, hostID, engineID, selfID string) (ok bool, peers string) {
	type peer struct {
		id     string
		api    docker.API
		selfID string
	}
	if h.local != nil {
		if id := h.local.EngineID(ctx); id != "" {
			h.mu.Lock()
			h.localEngineID = id
			h.mu.Unlock()
		}
	}
	h.mu.Lock()
	ids := h.sameEnginePeersLocked(hostID, engineID)
	list := make([]peer, 0, len(ids))
	for _, id := range ids {
		if id == LocalID {
			list = append(list, peer{id: id, api: h.local.API(), selfID: h.local.selfID})
		} else if o := h.live[id]; o != nil {
			list = append(list, peer{id: id, api: o.api, selfID: o.selfID})
		}
	}
	h.mu.Unlock()
	peers = strings.Join(ids, ",")
	for _, p := range list {
		d, err := p.api.InspectContainer(ctx, selfID)
		if err != nil || d.Summary.ID != selfID || !isBoxShipContainer(ctx, p.api, p.selfID, d.Summary) {
			h.logger.Warn("agent claims to share an engine with another host, but that engine does not run its container; not treating them as the same engine",
				"host", hostID, "other", p.id)
			return false, peers
		}
	}
	return true, peers
}

// isBoxShipContainer reports whether cs (a container on api's engine) is a
// BoxShip container: its image is named boxship, or it runs the
// same image as that engine's own (verified) BoxShip container.
func isBoxShipContainer(ctx context.Context, api docker.API, engineSelfID string, cs docker.ContainerSummary) bool {
	if strings.Contains(cs.Image, "boxship") {
		return true
	}
	if engineSelfID == "" || cs.ImageID == "" {
		return false
	}
	d, err := api.InspectContainer(ctx, engineSelfID)
	return err == nil && d.Summary.ImageID == cs.ImageID
}

// Disconnect closes hostID's session (if any) with code and reason. Call
// it after the change in the hosts table (removal, new token), so the
// agent cannot authenticate again in between.
func (h *Hub) Disconnect(hostID string, code tunnel.CloseCode, reason string) {
	h.mu.Lock()
	c := h.live[hostID]
	delete(h.live, hostID)
	h.mu.Unlock()
	if c != nil {
		h.logger.Info("agent disconnected by the server", "host", hostID, "code", int(code))
		_ = c.sess.Close(code, reason)
		h.changed()
	}
}

// CloseAll closes every session (server shutdown, 1001) and waits for the
// hub's goroutines. Later Attach calls close their session at once.
func (h *Hub) CloseAll() {
	h.mu.Lock()
	h.closed = true
	conns := h.live
	h.live = map[string]*agentConn{}
	h.mu.Unlock()
	for id, c := range conns {
		_ = c.sess.Close(tunnel.CloseGoingAway, "server shutting down")
		h.recordSeen(id, "")
	}
	h.wg.Wait()
}

// AgentHTTP returns the HTTP client of hostID's live agent session: its
// requests travel over the tunnel's agent streams to the agent's own API
// (/agent/v1/…). ok is false when the agent is not connected.
func (h *Hub) AgentHTTP(hostID string) (*http.Client, bool) {
	h.mu.Lock()
	c := h.live[hostID]
	h.mu.Unlock()
	if c == nil || isDone(c.sess) {
		return nil, false
	}
	return c.sess.AgentHTTP(), true
}

// List implements Registry: every agent host, online or not.
func (h *Hub) List(ctx context.Context) []Host {
	rows, err := h.st.ListHosts(ctx)
	if err != nil {
		h.logger.Error("list hosts", "err", err)
		return nil
	}
	out := make([]Host, 0, len(rows))
	for _, r := range rows {
		if r.Kind != store.HostKindAgent {
			continue
		}
		host, _ := h.build(r)
		out = append(out, host)
	}
	return out
}

// Get implements Registry. A host that is not connected is returned with
// an API that fails every call with the host's error.
func (h *Hub) Get(ctx context.Context, id string) (Host, docker.API, error) {
	if id == "" || id == LocalID {
		return Host{}, nil, ErrUnknownHost
	}
	r, err := h.st.HostByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && r.Kind != store.HostKindAgent) {
		return Host{}, nil, ErrUnknownHost
	}
	if err != nil {
		return Host{}, nil, err
	}
	host, api := h.build(r)
	return host, api, nil
}

// build combines a hosts row with its live session, if any.
func (h *Hub) build(r store.HostRow) (Host, docker.API) {
	host := Host{ID: r.ID, Name: r.Name, Kind: KindAgent}
	a := &AgentInfo{
		Version:            r.AgentVersion,
		Hostname:           r.AgentHostname,
		LastSeenAt:         r.LastSeenAt,
		RemoteAddr:         r.LastAddr,
		FirstAddr:          r.FirstAddr,
		JoinTokenExpiresAt: r.JoinTokenExpiresAt,
		Fingerprint:        Fingerprint(r.AgentPublicKey),
	}
	host.Agent = a

	h.mu.Lock()
	c := h.live[r.ID]
	if c != nil {
		host.Status, host.Error = c.status, c.err
		host.Engine, host.SelfContainerID = c.engine, c.selfID
		// The engine ID decides same-engine protection on other hosts: it
		// is reported only while it is verified against the hosts that
		// claim it now (no network I/O here).
		if c.sameEngineOK && c.engineID != "" &&
			strings.Join(h.sameEnginePeersLocked(r.ID, c.engineID), ",") == c.verifiedPeers {
			host.EngineID = c.engineID
		}
		a.Version, a.Warning, a.Hostname = c.info.Version, c.info.Warning, c.info.Hostname
		a.ConnectedAt, a.RemoteAddr = c.info.ConnectedAt, c.info.RemoteAddr
		seen := c.lastSeen
		a.LastSeenAt = &seen
		api := c.api
		h.mu.Unlock()
		return host, api
	}
	h.mu.Unlock()

	switch {
	case r.LastError != "":
		host.Status, host.Error = Refused, r.LastError
	case !r.HasKey && r.JoinTokenExpiresAt == nil:
		host.Status, host.Error = Pending, "no join token: re-pair the host to get one"
	case !r.HasKey && !h.now().Before(*r.JoinTokenExpiresAt):
		host.Status, host.Error = Pending, "the join token expired: re-pair the host to get a new one"
	case !r.HasKey:
		host.Status, host.Error = Pending, "waiting for the agent to connect"
	default:
		host.Status, host.Error = Offline, "the agent is not connected"
	}
	return host, docker.Unavailable(errors.New(host.Error))
}

var _ Remote = (*Hub)(nil)
