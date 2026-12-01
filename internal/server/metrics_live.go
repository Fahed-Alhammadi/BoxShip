package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/metrics"
)

// Live reasons sent as error frames.
const (
	liveUnavailable = "live metrics are not available"
	liveBusy        = "too many live views: close another one and try again"
)

// isWebSocket reports whether r asks for a WebSocket upgrade.
func isWebSocket(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// handleHostMetricsLive streams a host's live frames (metrics.HostLive)
// over a WebSocket, one every metricsLiveSeconds from the collector's
// shared poller of that host. Access is checked (hostFor) before the
// upgrade; websocket.Accept refuses cross-origin pages; the socket closes
// when the session ends or access is revoked (watchSessionAndAccess).
// Too many live views (per user, per host or in total) close it with 1013
// (try again later).
func (s *server) handleHostMetricsLive(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	if !isWebSocket(r) {
		writeError(w, http.StatusBadRequest, "this endpoint needs a WebSocket connection")
		return
	}
	conn, err := acceptWS(w, r, wsReadLimitSmall)
	if err != nil {
		return // Accept wrote the response
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(conn.CloseRead(r.Context()))
	defer cancel()
	go keepalive(ctx, cancel, conn)
	go s.watchSessionAndAccess(ctx, sessionToken(r), h.ID, func(reason string) {
		_ = writeWSJSON(ctx, conn, metrics.HostLive{Type: metrics.FrameError, Message: reason})
		conn.Close(websocket.StatusPolicyViolation, reason)
		cancel()
	})

	if s.Metrics == nil {
		_ = writeWSJSON(ctx, conn, metrics.HostLive{Type: metrics.FrameError, Message: liveUnavailable})
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	u, _ := currentUser(r.Context())
	frames, unsubscribe, err := s.Metrics.LiveUser(h.ID, u.ID)
	if err != nil {
		if errors.Is(err, metrics.ErrBusy) {
			_ = writeWSJSON(ctx, conn, metrics.HostLive{Type: metrics.FrameError, Message: liveBusy})
			conn.Close(websocket.StatusTryAgainLater, "too many live views")
			return
		}
		_ = writeWSJSON(ctx, conn, metrics.HostLive{Type: metrics.FrameError, Message: liveUnavailable})
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	defer unsubscribe()
	for {
		select {
		case <-ctx.Done():
			return
		case f, ok := <-frames:
			if !ok {
				conn.Close(websocket.StatusGoingAway, "live metrics stopped")
				return
			}
			if err := writeWSJSON(ctx, conn, f); err != nil {
				return
			}
		}
	}
}
