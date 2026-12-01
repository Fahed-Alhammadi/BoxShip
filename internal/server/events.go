package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Event stream limits (plan Task 16).
const (
	maxEventTypes      = 5
	maxEventContainers = 20
	maxEventBacklog    = 24 * time.Hour
	maxEventAttrValue  = 1 << 10
	maxEventAttrs      = 64
)

var eventTypes = map[string]bool{"container": true, "image": true, "network": true, "volume": true, "daemon": true}

// eventFilterOf validates the query (?type=…&container=…&since=<unix>).
// since older than 24 h is clamped; in the future it is now.
func eventFilterOf(r *http.Request, now time.Time) (docker.EventFilter, string) {
	q := r.URL.Query()
	var f docker.EventFilter
	types := q["type"]
	if len(types) > maxEventTypes {
		return f, fmt.Sprintf("at most %d event types", maxEventTypes)
	}
	for _, t := range types {
		if !eventTypes[t] {
			return f, "invalid event type"
		}
		if !slices.Contains(f.Types, t) {
			f.Types = append(f.Types, t)
		}
	}
	containers := q["container"]
	if len(containers) > maxEventContainers {
		return f, fmt.Sprintf("at most %d containers", maxEventContainers)
	}
	for _, c := range containers {
		if !validate.ContainerRef(c) {
			return f, "invalid container id"
		}
	}
	f.Containers = containers
	if v := q.Get("since"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return f, "invalid since"
		}
		since := time.Unix(n, 0)
		if oldest := now.Add(-maxEventBacklog); since.Before(oldest) {
			since = oldest
		}
		if since.After(now) {
			since = now
		}
		f.Since = since.UTC()
	}
	return f, ""
}

// capAttributes limits an event's attributes: at most 64 keys (the
// actor's name and image first, then by key) and 1 KiB per value.
func capAttributes(in map[string]string) map[string]string {
	out := make(map[string]string, min(len(in), maxEventAttrs))
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, first := range []string{"image", "name"} {
		if i := slices.Index(keys, first); i > 0 {
			keys = append([]string{first}, slices.Delete(keys, i, i+1)...)
		}
	}
	for _, k := range keys {
		if len(out) == maxEventAttrs {
			break
		}
		v := in[k]
		if len(v) > maxEventAttrValue {
			cut := maxEventAttrValue
			for cut > 0 && !utf8.RuneStart(v[cut]) {
				cut--
			}
			v = v[:cut] + "…"
		}
		out[k] = v
	}
	return out
}

type eventErrorFrame struct {
	Type    string `json:"type"` // "error"
	Message string `json:"message"`
}

func (s *server) handleEvents(w http.ResponseWriter, r *http.Request) {
	filter, msg := eventFilterOf(r, time.Now())
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	conn, err := acceptWS(w, r, wsReadLimitSmall)
	if err != nil {
		return // Accept wrote the response (403 for a cross-origin page)
	}
	defer conn.CloseNow()

	// CloseRead cancels ctx when the client goes away; that ends the
	// engine stream too.
	ctx, cancel := context.WithCancel(conn.CloseRead(r.Context()))
	defer cancel()
	go keepalive(ctx, cancel, conn)
	go s.watchSessionAndAccess(ctx, sessionToken(r), chi.URLParam(r, "hostID"), func(reason string) {
		_ = writeWSJSON(ctx, conn, eventErrorFrame{Type: "error", Message: reason})
		conn.Close(websocket.StatusPolicyViolation, reason)
		cancel()
	})

	events, errc := api.Events(ctx, filter)
	for {
		select {
		case ev := <-events:
			ev.Attributes = capAttributes(ev.Attributes)
			if err := writeWSJSON(ctx, conn, ev); err != nil {
				return
			}
		case err := <-errc:
			if ctx.Err() != nil {
				return // client gone
			}
			_ = writeWSJSON(ctx, conn, eventErrorFrame{Type: "error", Message: err.Error()})
			conn.Close(websocket.StatusInternalError, "engine event stream ended")
			return
		case <-ctx.Done():
			return
		}
	}
}
