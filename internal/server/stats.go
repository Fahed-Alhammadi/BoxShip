package server

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// handleContainerStats streams live samples over a WebSocket: one JSON text
// frame per engine tick, then {"type":"end"} when the container stops (the
// engine ends the stream) or {"type":"error","message":…} on failure,
// including a missing container. The handshake is a GET without side
// effects; websocket.Accept's same-origin check runs before the engine is
// contacted, and the socket closes once the sign-in session ends.
func (s *server) handleContainerStats(w http.ResponseWriter, r *http.Request) {
	id, ok := containerParam(w, r)
	if !ok {
		return
	}
	api, ok := s.hostAPI(w, r)
	if !ok {
		return
	}
	conn, err := acceptWS(w, r, wsReadLimitSmall)
	if err != nil {
		return // Accept wrote the response
	}
	defer conn.CloseNow()

	// CloseRead discards client frames and cancels ctx when the client goes.
	ctx, cancel := context.WithCancel(conn.CloseRead(r.Context()))
	defer cancel()
	go keepalive(ctx, cancel, conn)
	go s.watchSessionAndAccess(ctx, sessionToken(r), chi.URLParam(r, "hostID"), func(reason string) {
		_ = writeWSJSON(ctx, conn, map[string]string{"type": "error", "message": reason})
		conn.Close(websocket.StatusPolicyViolation, reason)
		cancel()
	})

	stream, err := api.ContainerStats(ctx, id)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, docker.ErrNotFound) {
			msg = "container not found"
		}
		_ = writeWSJSON(ctx, conn, map[string]string{"type": "error", "message": msg})
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	defer stream.Close()
	stop := context.AfterFunc(ctx, func() { _ = stream.Close() })
	defer stop()

	for {
		sample, err := stream.Next()
		if err != nil {
			if ctx.Err() != nil {
				return // client gone or session ended
			}
			if errors.Is(err, io.EOF) {
				_ = writeWSJSON(ctx, conn, map[string]string{"type": "end"})
			} else {
				_ = writeWSJSON(ctx, conn, map[string]string{"type": "error", "message": err.Error()})
			}
			conn.Close(websocket.StatusNormalClosure, "")
			return
		}
		if err := writeWSJSON(ctx, conn, sample); err != nil {
			return
		}
	}
}
