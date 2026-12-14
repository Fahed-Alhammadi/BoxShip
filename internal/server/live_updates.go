package server

// Live update events (1.18): GET /api/updates/events is a Server-Sent
// Events stream that tells an open page when a host's update check starts
// or ends and when an update job starts or ends, so the page refreshes at
// once instead of on its next poll. Events carry IDs only; the page reads
// the details through the usual API, with the usual access checks. The
// page keeps its slow polls as a fallback when the stream is cut (a proxy
// that buffers or closes it).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

const (
	liveMaxStreams    = 256              // open streams in all
	liveBuffer        = 64               // events queued per stream
	liveHeartbeat     = 25 * time.Second // comment line that keeps proxies from closing an idle stream
	liveRetryMillis   = 5000             // EventSource reconnect delay
	liveAccessRefresh = 30 * time.Second // how long a host access answer is trusted
)

// liveEvent is one message of the stream.
type liveEvent struct {
	Type     string `json:"type"` // check | job | resync
	HostID   string `json:"hostId,omitempty"`
	Checking *bool  `json:"checking,omitempty"` // check: true when it starts, false when the last one ends
	JobID    string `json:"jobId,omitempty"`
	Kind     string `json:"kind,omitempty"` // job kind
	Ended    *bool  `json:"ended,omitempty"`

	adminOnly bool // BoxShip's own updates and jobs without a host
}

type liveSub struct {
	ch   chan liveEvent
	lost bool // an event was dropped: the next one sent is a resync
}

// liveHub fans events out to the open streams. Publish never blocks: a
// stream that does not keep up gets a resync instead of the events it missed.
type liveHub struct {
	mu   sync.Mutex
	subs map[*liveSub]struct{}
}

func newLiveHub() *liveHub { return &liveHub{subs: map[*liveSub]struct{}{}} }

// subscribe returns a new stream's queue, or nil when too many are open.
func (h *liveHub) subscribe() *liveSub {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= liveMaxStreams {
		return nil
	}
	sub := &liveSub{ch: make(chan liveEvent, liveBuffer)}
	h.subs[sub] = struct{}{}
	return sub
}

func (h *liveHub) unsubscribe(sub *liveSub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, sub)
}

func (h *liveHub) publish(ev liveEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subs {
		if sub.lost {
			select {
			case sub.ch <- liveEvent{Type: "resync"}:
				sub.lost = false
			default:
				continue
			}
		}
		select {
		case sub.ch <- ev:
		default:
			sub.lost = true
		}
	}
}

// watchUpdates feeds the hub from the checker and the job registry.
func (s *server) watchUpdates() {
	if s.Updates != nil {
		s.Updates.OnActivity(func(hostID string, checking bool) {
			s.live.publish(liveEvent{Type: "check", HostID: hostID, Checking: &checking})
		})
	}
	if s.Jobs != nil {
		s.Jobs.Watch(func(ev updates.JobEvent) {
			ended := ev.Ended
			s.live.publish(liveEvent{
				Type: "job", HostID: ev.HostID, JobID: ev.ID, Kind: string(ev.Kind), Ended: &ended,
				adminOnly: ev.HostID == "" || selfUpdateJob(ev.Kind),
			})
		})
	}
}

// handleUpdateEvents is GET /api/updates/events: the stream described at
// the top of this file. It ends when the session ends (checked every
// wsSessionRecheck); EventSource then gets a 401 and the page falls back
// to polling until it signs in again.
func (s *server) handleUpdateEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, _ := currentUser(ctx)
	sub := s.live.subscribe()
	if sub == nil {
		writeError(w, http.StatusServiceUnavailable, "too many live connections")
		return
	}
	defer s.live.unsubscribe(sub)

	rc := http.NewResponseController(w)
	// The server's read timeout would end a long-lived response.
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Accel-Buffering", "no") // nginx: do not hold the stream back
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte("retry: " + strconv.Itoa(liveRetryMillis) + "\n\n")); err != nil {
		return
	}
	if rc.Flush() != nil {
		return
	}

	token := sessionToken(r)
	access := map[string]bool{}
	accessAt := time.Now()
	allowed := func(ev liveEvent) bool {
		if u.IsAdmin || ev.Type == "resync" {
			return true
		}
		if ev.adminOnly {
			return false
		}
		if time.Since(accessAt) > liveAccessRefresh {
			clear(access)
			accessAt = time.Now()
		}
		ok, cached := access[ev.HostID]
		if !cached {
			var err error
			if ok, err = s.canUseHost(ctx, u, ev.HostID); err != nil {
				return false // not cached: asked again next time
			}
			access[ev.HostID] = ok
		}
		return ok
	}

	recheck := time.NewTicker(time.Duration(wsSessionRecheck.Load()))
	defer recheck.Stop()
	beat := time.NewTicker(liveHeartbeat)
	defer beat.Stop()
	for {
		var msg []byte
		select {
		case <-ctx.Done():
			return
		case <-recheck.C:
			if !s.liveSessionValid(ctx, token, &u) {
				return
			}
			clear(access)
			accessAt = time.Now()
			continue
		case <-beat.C:
			msg = []byte(": ping\n\n")
		case ev := <-sub.ch:
			if !allowed(ev) {
				continue
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			msg = append(append([]byte("data: "), b...), '\n', '\n')
		}
		if _, err := w.Write(msg); err != nil {
			return
		}
		if rc.Flush() != nil {
			return
		}
	}
}

// liveSessionValid re-validates the stream's session and refreshes the
// user (a demoted admin stops getting admin-only events). A database error
// keeps the stream: the next tick tries again.
func (s *server) liveSessionValid(ctx context.Context, token string, u *store.User) bool {
	if s.Sessions == nil {
		return true
	}
	_, user, err := s.Sessions.Validate(ctx, token)
	if errors.Is(err, auth.ErrInvalidSession) {
		return false
	}
	if err == nil {
		*u = user
	}
	return true
}
