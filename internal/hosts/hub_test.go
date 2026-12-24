package hosts

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

func b2Store(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// b2Enrolled creates agent host id with key pinned (as an enrolment would).
func b2Enrolled(t *testing.T, st *store.Store, id, name string) ed25519.PrivateKey {
	t.Helper()
	ctx := context.Background()
	if _, err := st.CreateHost(ctx, id, name); err != nil {
		t.Fatal(err)
	}
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	sum := sha256.Sum256([]byte("tok-" + id))
	if err := st.SetJoinToken(ctx, id, sum[:], time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnrolAgent(ctx, sum[:], key.Public().(ed25519.PublicKey), time.Now()); err != nil {
		t.Fatal(err)
	}
	return key
}

// b2EngineSwitch pipes docker streams to sock while the engine is up. Down
// closes every open pipe and every new stream (like an agent whose engine
// is gone); Up lets streams through again.
type b2EngineSwitch struct {
	sock  string
	mu    sync.Mutex
	down  bool
	conns map[net.Conn]bool
}

func (e *b2EngineSwitch) handler(c net.Conn) {
	e.mu.Lock()
	if e.down {
		e.mu.Unlock()
		c.Close()
		return
	}
	if e.conns == nil {
		e.conns = map[net.Conn]bool{}
	}
	e.conns[c] = true
	e.mu.Unlock()
	tunnel.DialPipe("unix", e.sock)(c)
	e.mu.Lock()
	delete(e.conns, c)
	e.mu.Unlock()
}

func (e *b2EngineSwitch) set(down bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.down = down
	if down {
		for c := range e.conns {
			c.Close()
		}
	}
}

func (e *b2EngineSwitch) handlers() map[tunnel.Kind]func(net.Conn) {
	return map[tunnel.Kind]func(net.Conn){tunnel.KindDocker: e.handler}
}

func b2Hub(t *testing.T, st *store.Store) *Hub {
	t.Helper()
	h := NewHub(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.ProbeInterval = 50 * time.Millisecond
	h.ProbeTimeout = 2 * time.Second
	t.Cleanup(h.CloseAll)
	return h
}

func b2WaitStatus(t *testing.T, h *Hub, id string, want Status) Host {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		host, _, err := h.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if host.Status == want {
			return host
		}
		if time.Now().After(deadline) {
			t.Fatalf("host %s: status %s (%s), want %s", id, host.Status, host.Error, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

const b2ID = "aaaaaaaaaaaa"

func TestHubStatusTransitions(t *testing.T) {
	st := b2Store(t)
	key := b2Enrolled(t, st, b2ID, "nas")
	sock, eng := enginetest.Start(t)
	self := strings.Repeat("cd", 32)
	eng.SetContainers(enginetest.Container{ID: self, Name: "boxship-agent", State: "running"})
	sw := &b2EngineSwitch{sock: sock}
	h := b2Hub(t, st)

	// Before the agent connects: offline (key pinned, never connected).
	if host := b2WaitStatus(t, h, b2ID, Offline); host.Agent == nil || host.Agent.Fingerprint != Fingerprint(key.Public().(ed25519.PublicKey)) {
		t.Fatalf("offline host %+v", host)
	}
	p := tunnel.NewPair(t, tunnel.PairOptions{
		Key:      key,
		Hello:    tunnel.Hello{Hostname: "nas-1", SelfContainerID: self, Version: "0.3.0"},
		Handlers: sw.handlers(),
	})
	h.Attach(b2ID, p.Server, AgentInfo{Warning: "agent 0.3.0 / server dev"})
	host := b2WaitStatus(t, h, b2ID, Online)
	if host.Engine.Version == "" || host.EngineID != eng.ID || host.SelfContainerID != self ||
		host.Agent.Hostname != "nas-1" || host.Agent.Version != "0.3.0" || host.Agent.Warning == "" ||
		host.Agent.ConnectedAt == nil || host.Agent.RemoteAddr == "" || host.Agent.Fingerprint == "" {
		t.Fatalf("online host %+v agent %+v", host, host.Agent)
	}
	_, api, _ := h.Get(context.Background(), b2ID)
	if cs, err := api.ListContainers(context.Background(), true); err != nil || len(cs) != 1 {
		t.Fatalf("containers through the tunnel: %v %v", cs, err)
	}

	// Engine down → unreachable, then back.
	sw.set(true)
	host = b2WaitStatus(t, h, b2ID, Unreachable)
	if !strings.Contains(host.Error, "Docker engine unreachable") {
		t.Fatalf("unreachable error %q", host.Error)
	}
	sw.set(false)
	b2WaitStatus(t, h, b2ID, Online)

	// Agent gone → offline with last seen.
	p.Server.Close(tunnel.CloseGoingAway, "bye")
	host = b2WaitStatus(t, h, b2ID, Offline)
	if host.Agent.LastSeenAt == nil || host.Agent.ConnectedAt != nil {
		t.Fatalf("offline agent %+v", host.Agent)
	}
	if _, err := api.ListContainers(context.Background(), true); err == nil {
		t.Fatal("engine call after disconnect succeeded")
	}
	if _, api, _ := h.Get(context.Background(), b2ID); api == nil {
		t.Fatal("nil api for an offline host")
	} else if _, err := api.Ping(context.Background()); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("offline api error %v", err)
	}
}

func TestHubUnverifiedSelfIDIgnored(t *testing.T) {
	st := b2Store(t)
	key := b2Enrolled(t, st, b2ID, "nas")
	sock, _ := enginetest.Start(t) // has only "web" (a1…)
	sw := &b2EngineSwitch{sock: sock}
	h := b2Hub(t, st)
	p := tunnel.NewPair(t, tunnel.PairOptions{
		Key:      key,
		Hello:    tunnel.Hello{SelfContainerID: strings.Repeat("ef", 32)},
		Handlers: sw.handlers(),
	})
	h.Attach(b2ID, p.Server, AgentInfo{})
	host := b2WaitStatus(t, h, b2ID, Online)
	time.Sleep(100 * time.Millisecond)
	host, _, _ = h.Get(context.Background(), b2ID)
	if host.SelfContainerID != "" {
		t.Fatalf("unverified self id published: %q", host.SelfContainerID)
	}
}

func TestHubReplacedSession(t *testing.T) {
	st := b2Store(t)
	key := b2Enrolled(t, st, b2ID, "nas")
	sock, _ := enginetest.Start(t)
	sw := &b2EngineSwitch{sock: sock}
	h := b2Hub(t, st)
	handlers := sw.handlers()
	p1 := tunnel.NewPair(t, tunnel.PairOptions{Key: key, Handlers: handlers})
	h.Attach(b2ID, p1.Server, AgentInfo{})
	b2WaitStatus(t, h, b2ID, Online)
	p2 := tunnel.NewPair(t, tunnel.PairOptions{Key: key, Handlers: handlers})
	h.Attach(b2ID, p2.Server, AgentInfo{})
	b2WantClose(t, p1.AgentDone, tunnel.CloseReplaced)
	// The replaced session's end does not mark the host offline.
	time.Sleep(150 * time.Millisecond)
	b2WaitStatus(t, h, b2ID, Online)
}

func b2WantClose(t *testing.T, done <-chan error, code tunnel.CloseCode) {
	t.Helper()
	select {
	case err := <-done:
		ce, ok := err.(*tunnel.CloseError)
		// The WebSocket library reports 1001 as a plain EOF (code 0).
		if ok && code == tunnel.CloseGoingAway && ce.Code == 0 {
			return
		}
		if !ok || ce.Code != code {
			t.Fatalf("agent ended with %v, want close code %d", err, code)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("agent not closed (want %d)", code)
	}
}

func TestHubDisconnectAndRevokedKeyCheck(t *testing.T) {
	st := b2Store(t)
	key := b2Enrolled(t, st, b2ID, "nas")
	h := b2Hub(t, st)
	p := tunnel.NewPair(t, tunnel.PairOptions{Key: key})
	h.Attach(b2ID, p.Server, AgentInfo{})
	h.Disconnect(b2ID, tunnel.CloseRemoved, "removed")
	b2WantClose(t, p.AgentDone, tunnel.CloseRemoved)

	// A session that authenticated just before a re-pair is closed by
	// Attach's own check of the row.
	sum := sha256.Sum256([]byte("new"))
	if err := st.SetJoinToken(context.Background(), b2ID, sum[:], time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	p2 := tunnel.NewPair(t, tunnel.PairOptions{Key: key})
	h.Attach(b2ID, p2.Server, AgentInfo{})
	b2WantClose(t, p2.AgentDone, tunnel.CloseRepaired)
	if host := b2WaitStatus(t, h, b2ID, Pending); host.Agent.JoinTokenExpiresAt == nil {
		t.Fatalf("pending host %+v", host.Agent)
	}

	// And one for a host removed meanwhile gets 4001.
	if err := st.DeleteHost(context.Background(), b2ID); err != nil {
		t.Fatal(err)
	}
	p3 := tunnel.NewPair(t, tunnel.PairOptions{Key: key})
	h.Attach(b2ID, p3.Server, AgentInfo{})
	b2WantClose(t, p3.AgentDone, tunnel.CloseRemoved)
	if _, _, err := h.Get(context.Background(), b2ID); err != ErrUnknownHost {
		t.Fatalf("removed host: %v", err)
	}
}

func TestHubCloseAll(t *testing.T) {
	st := b2Store(t)
	key := b2Enrolled(t, st, b2ID, "nas")
	h := NewHub(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	p := tunnel.NewPair(t, tunnel.PairOptions{Key: key})
	h.Attach(b2ID, p.Server, AgentInfo{})
	h.CloseAll()
	b2WantClose(t, p.AgentDone, tunnel.CloseGoingAway)
	// After shutdown a new session is closed at once.
	p2 := tunnel.NewPair(t, tunnel.PairOptions{Key: key})
	h.Attach(b2ID, p2.Server, AgentInfo{})
	b2WantClose(t, p2.AgentDone, tunnel.CloseGoingAway)
}

func TestHubPendingRefusedAndExpired(t *testing.T) {
	ctx := context.Background()
	st := b2Store(t)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	h := b2Hub(t, st)
	h.Now = func() time.Time { return now }
	if _, err := st.CreateHost(ctx, b2ID, "nas"); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("t"))
	_ = st.SetJoinToken(ctx, b2ID, sum[:], now.Add(time.Hour))
	if host, _, _ := h.Get(ctx, b2ID); host.Status != Pending || !strings.Contains(host.Error, "waiting") {
		t.Fatalf("pending %+v", host)
	}
	now = now.Add(2 * time.Hour)
	if host, _, _ := h.Get(ctx, b2ID); host.Status != Pending || !strings.Contains(host.Error, "expired") {
		t.Fatalf("expired %+v", host)
	}
	_ = st.RecordAgentSeen(ctx, b2ID, now, "agent 1.0.0 / server 0.3.0: update the agent")
	if host, _, _ := h.Get(ctx, b2ID); host.Status != Refused || !strings.Contains(host.Error, "update the agent") {
		t.Fatalf("refused %+v", host)
	}
	// local is not the hub's.
	if _, _, err := h.Get(ctx, LocalID); err != ErrUnknownHost {
		t.Fatalf("local from hub: %v", err)
	}
	if hs := h.List(ctx); len(hs) != 1 || hs[0].ID != b2ID {
		t.Fatalf("list %+v", hs)
	}
}

const b2ShipImage = "ghcr.io/fahed-alhammadi/boxship:latest"

// b2SameEngine starts two agents (alpha, beta) on one fake engine, with a
// local host whose fake engine reports the same ID and holds localHas.
func b2SameEngine(t *testing.T, localHas ...dockertest.Container) (*Multi, string, string, string) {
	t.Helper()
	st := b2Store(t)
	keyA := b2Enrolled(t, st, "aaaaaaaaaaaa", "alpha")
	keyB := b2Enrolled(t, st, "bbbbbbbbbbbb", "beta")
	sock, eng := enginetest.Start(t)
	selfA, selfB := strings.Repeat("a2", 32), strings.Repeat("b2", 32)
	eng.SetContainers(
		enginetest.Container{ID: selfA, Name: "agent-a", Image: b2ShipImage, State: "running"},
		enginetest.Container{ID: selfB, Name: "agent-b", Image: b2ShipImage, State: "running"},
	)
	selfLocalID := strings.Repeat("1", 64)
	f := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}, InfoResult: docker.HostInfo{ID: eng.ID}}
	f.AddContainer(dockertest.Container{ID: selfLocalID, Name: "boxship", Image: b2ShipImage})
	for _, c := range localHas {
		f.AddContainer(c)
	}
	local := NewLocal(f, "server", selfLocalID)
	sw := &b2EngineSwitch{sock: sock}
	h := b2Hub(t, st)
	h.SetLocal(local)
	handlers := sw.handlers()
	pa := tunnel.NewPair(t, tunnel.PairOptions{Key: keyA, Handlers: handlers, Hello: tunnel.Hello{SelfContainerID: selfA}})
	pb := tunnel.NewPair(t, tunnel.PairOptions{Key: keyB, Handlers: handlers, Hello: tunnel.Hello{SelfContainerID: selfB}})
	h.Attach("aaaaaaaaaaaa", pa.Server, AgentInfo{})
	h.Attach("bbbbbbbbbbbb", pb.Server, AgentInfo{})
	b2WaitStatus(t, h, "aaaaaaaaaaaa", Online)
	b2WaitStatus(t, h, "bbbbbbbbbbbb", Online)
	return NewMulti(local, h), selfLocalID, selfA, selfB
}

// b2Eventually retries check (which returns "" when satisfied) for 5 s.
func b2Eventually(t *testing.T, m *Multi, check func([]Host) string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		hs := m.List(context.Background())
		msg := check(hs)
		if msg == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(msg)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestHubSameEngineDetection(t *testing.T) {
	// The server's engine really runs both agents' containers.
	m, selfLocalID, selfA, selfB := b2SameEngine(t,
		dockertest.Container{ID: strings.Repeat("a2", 32), Name: "agent-a", Image: b2ShipImage},
		dockertest.Container{ID: strings.Repeat("b2", 32), Name: "agent-b", Image: b2ShipImage},
	)
	b2Eventually(t, m, func(hs []Host) string {
		if len(hs) != 3 {
			return fmt.Sprintf("hosts %+v", hs)
		}
		for _, x := range hs {
			if len(x.SameEngineAs) != 2 {
				return fmt.Sprintf("%s same engine as %v", x.ID, x.SameEngineAs)
			}
			for _, want := range []string{selfLocalID, selfA, selfB} {
				if !slices.Contains(x.ProtectedContainerIDs, want) {
					return fmt.Sprintf("%s protects %v, missing %s", x.ID, x.ProtectedContainerIDs, want)
				}
			}
		}
		return ""
	})
}

// An agent whose engine claims the server's engine ID, but whose container
// the server's engine does not run, must not change what the local host
// protects.
func TestHubSameEngineClaimNotTrusted(t *testing.T) {
	// The local engine runs a container with agent A's ID, but it is not a
	// BoxShip container; agent B's ID is unknown there.
	m, selfLocalID, selfA, selfB := b2SameEngine(t,
		dockertest.Container{ID: strings.Repeat("a2", 32), Name: "database", Image: "postgres:17"},
	)
	time.Sleep(300 * time.Millisecond) // several probes
	hs := m.List(context.Background())
	if len(hs) != 3 {
		t.Fatalf("hosts %+v", hs)
	}
	local := hs[0]
	if !slices.Equal(local.ProtectedContainerIDs, []string{selfLocalID}) || len(local.SameEngineAs) != 0 {
		t.Fatalf("local protects %v, same engine as %v", local.ProtectedContainerIDs, local.SameEngineAs)
	}
	for _, x := range hs[1:] {
		if x.EngineID != "" || slices.Contains(x.ProtectedContainerIDs, selfLocalID) {
			t.Fatalf("%s: engine %q protects %v", x.ID, x.EngineID, x.ProtectedContainerIDs)
		}
	}
	_, _ = selfA, selfB
}

func TestFingerprint(t *testing.T) {
	if Fingerprint(nil) != "" {
		t.Fatal("empty key")
	}
	fp := Fingerprint(bytes.Repeat([]byte{1}, 32))
	if !strings.HasPrefix(fp, "SHA256:") || len(fp) != 7+43 {
		t.Fatalf("fingerprint %q", fp)
	}
}

// OnChange fires for every change of a host's status, and Recheck finds a
// change before the next regular probe.
func TestHubOnChangeAndRecheck(t *testing.T) {
	st := b2Store(t)
	key := b2Enrolled(t, st, b2ID, "nas")
	sock, _ := enginetest.Start(t)
	sw := &b2EngineSwitch{sock: sock}
	h := b2Hub(t, st)
	h.ProbeInterval = time.Hour
	changed := make(chan struct{}, 100)
	h.OnChange(func() { changed <- struct{}{} })
	wait := func(want Status) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case <-changed:
				if host, _, err := h.Get(context.Background(), b2ID); err == nil && host.Status == want {
					return
				}
			case <-deadline:
				t.Fatalf("no change to %s", want)
			}
		}
	}
	h.Recheck(b2ID) // not connected: nothing happens
	p := tunnel.NewPair(t, tunnel.PairOptions{Key: key, Hello: tunnel.Hello{Version: "0.3.0"}, Handlers: sw.handlers()})
	h.Attach(b2ID, p.Server, AgentInfo{})
	wait(Online)
	sw.set(true)
	h.Recheck(b2ID)
	wait(Unreachable)
	sw.set(false)
	h.Recheck(b2ID)
	wait(Online)
	p.Server.Close(tunnel.CloseGoingAway, "bye")
	wait(Offline)
}

// An agent host's engine cannot fill the host list with its error text.
func TestHubProbeErrorIsCut(t *testing.T) {
	st := b2Store(t)
	key := b2Enrolled(t, st, b2ID, "nas")
	h := b2Hub(t, st)
	p := tunnel.NewPair(t, tunnel.PairOptions{Key: key, Handlers: map[tunnel.Kind]func(net.Conn){tunnel.KindDocker: func(c net.Conn) {
		defer c.Close()
		_, _ = c.Read(make([]byte, 4096))
		_, _ = io.WriteString(c, "HTTP/1.1 500 Internal Server Error\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n"+
			`{"message":"\u001b[31m`+strings.Repeat("x", 100_000)+`"}`)
	}}})
	h.Attach(b2ID, p.Server, AgentInfo{})
	host := b2WaitStatus(t, h, b2ID, Unreachable)
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(host.Error, "Docker engine unreachable") && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond) // the first probe is still running
		host = b2WaitStatus(t, h, b2ID, Unreachable)
	}
	if len(host.Error) > 600 || strings.ContainsRune(host.Error, 0x1b) || !strings.Contains(host.Error, "Docker engine unreachable") {
		t.Fatalf("error of %d bytes: %.120q", len(host.Error), host.Error)
	}
}
