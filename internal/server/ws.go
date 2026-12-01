package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// WebSocket read limits (plan: "Read limit set explicitly").
const (
	wsReadLimitSmall = 4 << 10 // stats, events, logs: the client sends (almost) nothing
	wsReadLimitExec  = 1 << 20 // console stdin
)

// acceptWS upgrades the request with the library's default options, so the
// Origin must match the Host (cross-site pages cannot open the socket), and
// sets the read limit. On error the response has been written already.
//
// For a stream the client does not talk on, follow with
// ctx := conn.CloseRead(r.Context()) and go keepalive(ctx, cancel, conn),
// as streamLogs does.
func acceptWS(w http.ResponseWriter, r *http.Request, readLimit int64) (*websocket.Conn, error) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(readLimit)
	return conn, nil
}

// writeWSJSON sends v as one JSON text frame, giving up after 30 s.
func writeWSJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, b)
}
