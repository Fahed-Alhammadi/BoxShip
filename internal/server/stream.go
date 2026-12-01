package server

import (
	"encoding/json"
	"net/http"
)

// ndjson streams newline-delimited JSON progress (pull, build, import):
// one object per line, flushed as it is written. The 200 status and headers
// go out with the first line, so a handler can still answer with an
// ordinary error before calling Send. After that, errors must be sent as a
// final {"error": "..."} line.
type ndjson struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	enc     *json.Encoder
	started bool
}

func newNDJSON(w http.ResponseWriter) *ndjson {
	return &ndjson{w: w, rc: http.NewResponseController(w), enc: json.NewEncoder(w)}
}

// Started reports whether the first line has been sent.
func (n *ndjson) Started() bool { return n.started }

// Send writes v as one line and flushes it.
func (n *ndjson) Send(v any) error {
	if !n.started {
		h := n.w.Header()
		h.Set("Content-Type", "application/x-ndjson")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
		n.w.WriteHeader(http.StatusOK)
		n.started = true
	}
	if err := n.enc.Encode(v); err != nil { // Encode adds the newline
		return err
	}
	return n.rc.Flush()
}

// SendError writes the terminal {"error": msg} line.
func (n *ndjson) SendError(msg string) error { return n.Send(map[string]string{"error": msg}) }
