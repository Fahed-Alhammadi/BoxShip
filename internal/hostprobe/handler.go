package hostprobe

import (
	"encoding/json"
	"errors"
	"net/http"
)

// Handler serves p on the agent: GET AgentPath+"/counters" (Counters) and
// GET AgentPath+"/facts" (Facts), JSON with Cache-Control: no-store. The
// agent mounts it at AgentPath and AgentPath+"/".
//
// A failing probe answers 503 with {"error": reason}: NewRemote turns it
// back into an *UnavailableError so the server can show the reason.
func Handler(p Probe) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+AgentPath+"/counters", func(w http.ResponseWriter, r *http.Request) {
		c, err := p.Counters(r.Context())
		if err == nil {
			err = c.Check()
		}
		if c.Notes == nil {
			c.Notes = []string{} // Net stays as it is: nil means "unavailable"
		}
		answer(w, c, err)
	})
	mux.HandleFunc("GET "+AgentPath+"/facts", func(w http.ResponseWriter, r *http.Request) {
		f, err := p.Facts(r.Context())
		if err == nil {
			err = f.Check()
		}
		if f.GPUs == nil {
			f.GPUs = []GPU{}
		}
		answer(w, f, err)
	})
	return mux
}

// errorAnswer is the body of a failed call.
type errorAnswer struct {
	Error string `json:"error"`
}

func answer(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		msg := err.Error()
		var ue *UnavailableError
		if errors.As(err, &ue) {
			msg = ue.Reason
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(errorAnswer{Error: cleanReason(msg)})
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// cleanReason makes an error text fit a note: printable, at most
// MaxNoteBytes bytes.
func cleanReason(s string) string {
	out := make([]rune, 0, len(s))
	n := 0
	for _, r := range s {
		if !printableText(string(r), 4) {
			r = '?'
		}
		l := len(string(r))
		if n+l > MaxNoteBytes {
			break
		}
		n += l
		out = append(out, r)
	}
	return string(out)
}
