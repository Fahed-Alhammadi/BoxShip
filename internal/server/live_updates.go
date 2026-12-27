package server

// The live stream: GET /api/updates/events is a Server-Sent Events stream
// that tells an open page what changed, so it refreshes at once instead of
// on its next poll. (The path is from 1.18, when it only carried update
// checks and jobs; it stays, so tabs opened before an update keep working.)
//
// Events say where something changed, never what: IDs, a stack's name, a
// host's status. The page reads the details through the usual API, with the
// usual access checks. Each event has an audience (liveEvent's unexported
// fields) that is checked per stream when it is written.
//
// Where events come from:
//   - live_updates.go: update checks and jobs, and the publish helpers;
//   - engine_watch.go: Docker events and the status of every host;
//   - live_routes.go: changes made through the API (one table).
//
// A new stream starts with hello, then what a page cannot read elsewhere:
// each host's state and the stack operations that run now.
//
// The page keeps slow polls as a fallback when the stream is cut (a proxy
// that buffers or closes it).

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

const (
	liveMaxStreams   = 256              // open streams in all
	liveMaxPerUser   = 16               // open streams per user, so one user cannot take them all
	liveBuffer       = 64               // events queued per stream
	liveHeartbeat    = 25 * time.Second // ping: keeps proxies from closing an idle stream, and lets the page notice a dead one
	liveRetryMillis  = 5000             // EventSource reconnect delay
	liveWriteTimeout = 30 * time.Second // a browser that takes nothing for this long is gone
)

// Event types of the stream. A page ignores types it does not know.
const (
	liveHello  = "hello"  // first message of a stream: the server's version
	livePing   = "ping"   // heartbeat
	liveCheck  = "check"  // a host's update check started or ended
	liveJob    = "job"    // an update job started or ended
	liveResync = "resync" // events were lost: read everything again
	liveEngine = "engine" // something changed in a host's Docker engine
	liveHost   = "host"   // a host's status, or whether its Docker events are read
	liveHosts  = "hosts"  // the list of hosts, their names or who may use them
	liveStack  = "stack"  // a stack's record changed, or an operation on it started or ended
	liveApp    = "app"    // an area of the app changed (Area)
	liveMe     = "me"     // the user's own account changed
	// liveCheckSession is never sent: it makes a user's streams check their
	// session at once (sign-out), so an ended one closes now.
	liveCheckSession = ""
)

// Areas of a liveApp event.
const (
	areaUsers      = "users"
	areaTeams      = "teams"
	areaSettings   = "settings"
	areaBackups    = "backups"
	areaRegistries = "registries" // for everyone, like the list itself
	areaTemplates  = "templates"  // for everyone
)

// publicAreas are the areas every signed-in user is told about; the others
// are for administrators.
var publicAreas = map[string]bool{areaRegistries: true, areaTemplates: true}

// liveEvent is one message of the stream.
type liveEvent struct {
	Type     string   `json:"type"`
	Version  string   `json:"version,omitempty"` // hello
	HostID   string   `json:"hostId,omitempty"`
	Checking *bool    `json:"checking,omitempty"` // check: true when it starts, false when the last one ends
	JobID    string   `json:"jobId,omitempty"`
	Kind     string   `json:"kind,omitempty"` // job kind
	Ended    *bool    `json:"ended,omitempty"`
	Kinds    []string `json:"kinds,omitempty"`    // engine: container, image, network, volume
	IDs      []string `json:"ids,omitempty"`      // engine: the containers concerned; absent = any
	Status   string   `json:"status,omitempty"`   // host: hosts.Status
	Watching *bool    `json:"watching,omitempty"` // host: its Docker events are being read
	Name     string   `json:"name,omitempty"`     // stack
	Running  *bool    `json:"running,omitempty"`  // stack: an operation is running on it
	Area     string   `json:"area,omitempty"`     // app

	// The audience. Without any of these an event goes to the users with
	// access to HostID (administrators have access to every host).
	everyone  bool
	adminOnly bool  // also BoxShip's own updates and jobs without a host
	userID    int64 // only this user's streams
}

type liveSub struct {
	ch     chan liveEvent
	userID int64
	lost   bool // an event was dropped: the next one sent is a resync
}

// Refusals of subscribe.
var (
	errLiveFull     = errors.New("too many live connections")
	errLiveUserFull = errors.New("too many live connections for this user")
)

// liveHub fans events out to the open streams. Publish never blocks: a
// stream that does not keep up gets a resync instead of the events it missed.
type liveHub struct {
	mu     sync.Mutex
	subs   map[*liveSub]struct{}
	byUser map[int64]int

	// access counts the changes to who may see what (grants, teams, roles,
	// sessions). A stream that sees a new value checks its session and its
	// host access again before it sends anything more.
	access atomic.Uint64
	// onCount, when set, is called when the first stream opens and when the
	// last one closes. It must not block.
	onCount func()
}

func newLiveHub() *liveHub {
	return &liveHub{subs: map[*liveSub]struct{}{}, byUser: map[int64]int{}}
}

// subscribe returns a new stream's queue, or errLiveFull / errLiveUserFull.
func (h *liveHub) subscribe(userID int64) (*liveSub, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.byUser[userID] >= liveMaxPerUser {
		return nil, errLiveUserFull
	}
	if len(h.subs) >= liveMaxStreams {
		return nil, errLiveFull
	}
	sub := &liveSub{ch: make(chan liveEvent, liveBuffer), userID: userID}
	h.subs[sub] = struct{}{}
	h.byUser[userID]++
	if len(h.subs) == 1 && h.onCount != nil {
		h.onCount()
	}
	return sub, nil
}

func (h *liveHub) unsubscribe(sub *liveSub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[sub]; !ok {
		return
	}
	delete(h.subs, sub)
	if h.byUser[sub.userID]--; h.byUser[sub.userID] <= 0 {
		delete(h.byUser, sub.userID)
	}
	if len(h.subs) == 0 && h.onCount != nil {
		h.onCount()
	}
}

// count is the number of open streams.
func (h *liveHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

func (h *liveHub) publish(ev liveEvent) {
	if h == nil {
		return // a bare server in tests
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subs {
		if ev.userID != 0 && sub.userID != ev.userID {
			continue
		}
		if !sub.catchUp() {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
			sub.lost = true
		}
	}
}

// catchUp queues the resync a stream is owed after it lost events; false
// when its queue is still full. The caller holds the hub's lock.
func (sub *liveSub) catchUp() bool {
	if !sub.lost {
		return true
	}
	select {
	case sub.ch <- resyncEvent:
		sub.lost = false
		return true
	default:
		return false
	}
}

// catchUp is for a stream with nothing to do: the resync it is owed must
// not wait for the next event, which may be a long time away.
func (h *liveHub) catchUp(sub *liveSub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sub.catchUp()
}

var resyncEvent = liveEvent{Type: liveResync, everyone: true}

// publishApp says that an area of the app changed.
func (s *server) publishApp(area string) {
	s.live.publish(liveEvent{Type: liveApp, Area: area, everyone: publicAreas[area], adminOnly: !publicAreas[area]})
}

// publishHosts says that the list of hosts, their names or who may use them
// changed. It carries no host: each page asks for its own list again.
func (s *server) publishHosts() {
	s.live.access.Add(1)
	s.live.publish(liveEvent{Type: liveHosts, everyone: true})
	s.engines.poke()
}

// publishMe tells each user's own streams that their account changed (role,
// profile, sign-in methods, access). Streams whose session ended close.
func (s *server) publishMe(userIDs ...int64) {
	s.live.access.Add(1)
	seen := map[int64]bool{}
	for _, id := range userIDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			s.live.publish(liveEvent{Type: liveMe, userID: id})
		}
	}
}

// checkSessions makes the user's streams check their session now.
func (s *server) checkSessions(userID int64) {
	s.live.access.Add(1)
	s.live.publish(liveEvent{Type: liveCheckSession, userID: userID})
}

// publishStack says that a stack's record or its running operation changed.
// The state is read and queued under one lock: otherwise a "running" read
// just before the end could be queued after it, and pages would believe the
// operation runs for ever.
func (s *server) publishStack(hostID, name string) {
	st := &s.stackState
	st.mu.Lock()
	defer st.mu.Unlock()
	running := st.busy[stackKey{hostID, name}]
	s.live.publish(liveEvent{Type: liveStack, HostID: hostID, Name: name, Running: &running})
}

// subscribeLive opens a stream's queue and returns the stack operations
// running at that very moment: whatever starts or ends later is in the
// queue, once.
func (s *server) subscribeLive(userID int64) (*liveSub, []liveEvent, error) {
	st := &s.stackState
	st.mu.Lock()
	defer st.mu.Unlock()
	sub, err := s.live.subscribe(userID)
	if err != nil {
		return nil, nil, err
	}
	return sub, st.running(), nil
}

// runningStacks are the operations running now, for a stream that is
// already open. Events still in its queue may be older, but the last one
// about a stack always tells its state.
func (s *server) runningStacks() []liveEvent {
	st := &s.stackState
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.running()
}

// running has one event for every operation that runs. The caller holds mu.
func (st *stackState) running() []liveEvent {
	out := make([]liveEvent, 0, len(st.busy))
	running := true
	for key := range st.busy {
		out = append(out, liveEvent{Type: liveStack, HostID: key.hostID, Name: key.name, Running: &running})
	}
	slices.SortFunc(out, func(a, b liveEvent) int {
		return cmp.Or(strings.Compare(a.HostID, b.HostID), strings.Compare(a.Name, b.Name))
	})
	return out
}

// publishUpdates says that what the Updates page of a host shows changed
// without a check or a job (ignored, set to automatic, rollback dropped).
// It is a check event with the host's present state, which every page
// since 1.18 understands. hostID "": BoxShip's own updates.
func (s *server) publishUpdates(hostID string) {
	checking := false
	if hostID == "" {
		s.live.publish(liveEvent{Type: liveCheck, Checking: &checking, adminOnly: true})
		return
	}
	if s.Updates != nil {
		for _, h := range s.Updates.Summary([]string{hostID}) {
			checking = checking || (h.HostID == hostID && h.Running)
		}
	}
	s.live.publish(liveEvent{Type: liveCheck, HostID: hostID, Checking: &checking})
}

// watchUpdates feeds the hub from the checker and the job registry.
func (s *server) watchUpdates() {
	if s.Updates != nil {
		s.Updates.OnActivity(func(hostID string, checking bool) {
			s.live.publish(liveEvent{Type: liveCheck, HostID: hostID, Checking: &checking})
		})
	}
	if s.Jobs != nil {
		s.Jobs.Watch(func(ev updates.JobEvent) {
			ended := ev.Ended
			s.live.publish(liveEvent{
				Type: liveJob, HostID: ev.HostID, JobID: ev.ID, Kind: string(ev.Kind), Ended: &ended,
				adminOnly: ev.HostID == "" || selfUpdateJob(ev.Kind),
			})
		})
	}
}

// handleUpdateEvents is GET /api/updates/events: the stream described at
// the top of this file. It ends when the server stops and when the session
// ends (checked every wsSessionRecheck and after every change to who may
// see what; the check never extends the session). EventSource then gets a
// 401 and the page falls back to polling until it signs in again.
func (s *server) handleUpdateEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, _ := currentUser(ctx)
	sub, running, err := s.subscribeLive(u.ID)
	if err != nil {
		code := http.StatusServiceUnavailable
		if errors.Is(err, errLiveUserFull) {
			code = http.StatusTooManyRequests
		}
		writeError(w, code, err.Error())
		return
	}
	defer s.live.unsubscribe(sub)
	// http.Server.Shutdown waits for open responses and does not cancel
	// their contexts: without this, one open tab holds up every stop.
	var stopping <-chan struct{}
	if s.Background != nil {
		stopping = s.Background.Done()
	}

	rc := http.NewResponseController(w)
	// The server's read timeout would end a long-lived response.
	_ = rc.SetReadDeadline(time.Time{})
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Accel-Buffering", "no") // nginx: do not hold the stream back
	w.WriteHeader(http.StatusOK)
	write := func(b []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(liveWriteTimeout))
		if _, err := w.Write(b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	send := func(ev liveEvent) bool {
		b, err := json.Marshal(ev)
		if err != nil {
			return true
		}
		return write(append(append([]byte("data: "), b...), '\n', '\n'))
	}
	if !write([]byte("retry: "+strconv.Itoa(liveRetryMillis)+"\n\n")) || !send(liveEvent{Type: liveHello, Version: version.Version}) {
		return
	}

	token := sessionToken(r)
	access := map[string]bool{} // host access answers, until the next check
	var seen uint64             // value of live.access at the last check
	missed := false             // an event could not be judged (database error): resync when it works again
	// check reads the session and the user again and forgets the access
	// answers. alive is false when the session ended; fresh is false when
	// the database could not say (the stream stays, see liveSessionValid).
	check := func() (alive, fresh bool) {
		now := s.live.access.Load()
		clear(access)
		alive, fresh = s.liveSessionValid(ctx, token, &u)
		if fresh {
			seen = now
		}
		return alive, fresh
	}
	allowed := func(ev liveEvent) bool {
		switch {
		case ev.userID != 0:
			return ev.userID == u.ID
		case ev.everyone:
			return true
		case ev.adminOnly:
			return u.IsAdmin
		case ev.HostID == "":
			return false
		case u.IsAdmin:
			return true
		}
		ok, cached := access[ev.HostID]
		if !cached {
			var err error
			if ok, err = s.canUseHost(ctx, u, ev.HostID); err != nil {
				missed = true
				return false // not cached: asked again next time
			}
			access[ev.HostID] = ok
		}
		return ok
	}

	// What changed between the request's own session check and subscribe is
	// covered here; later changes are in the queue.
	if alive, _ := check(); !alive {
		return
	}
	for _, ev := range s.engines.snapshot() {
		if allowed(ev) && !send(ev) {
			return
		}
	}
	sendStacks := func(running []liveEvent) bool {
		for _, ev := range running {
			if allowed(ev) && !send(ev) {
				return false
			}
		}
		return true
	}
	if !sendStacks(running) {
		return
	}

	recheck := time.NewTicker(time.Duration(wsSessionRecheck.Load()))
	defer recheck.Stop()
	beat := time.NewTicker(liveHeartbeat)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stopping:
			return
		case <-recheck.C:
			alive, fresh := check()
			if !alive {
				return
			}
			if fresh && missed {
				missed = false
				if !send(resyncEvent) || !sendStacks(s.runningStacks()) {
					return
				}
			}
		case <-beat.C:
			if !send(liveEvent{Type: livePing}) {
				return
			}
			s.live.catchUp(sub)
		case ev := <-sub.ch:
			if s.live.access.Load() != seen {
				alive, fresh := check()
				if !alive {
					return
				}
				if !fresh {
					missed = true
					continue
				}
			}
			if ev.Type == liveCheckSession || !allowed(ev) {
				continue
			}
			if !send(ev) {
				return
			}
			// After a resync the page has forgotten what runs, and after a
			// change of access it may see hosts it was told nothing about.
			if (ev.Type == liveResync || ev.Type == liveHosts) && !sendStacks(s.runningStacks()) {
				return
			}
		}
	}
}

// liveSessionValid checks the stream's session, without extending it, and
// refreshes the user (a demoted admin stops getting admin-only events).
// After a database error the stream stays (alive) with fresh false: the
// next check tries again.
func (s *server) liveSessionValid(ctx context.Context, token string, u *store.User) (alive, fresh bool) {
	if s.Sessions == nil {
		return true, true
	}
	user, err := s.Sessions.Check(ctx, token)
	if errors.Is(err, auth.ErrInvalidSession) {
		return false, false
	}
	if err != nil {
		return true, false
	}
	*u = user
	return true, true
}
