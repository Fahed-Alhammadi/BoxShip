package hosts

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

// TestHubAgentHTTPOnlyWhenLive: the agent API client exists only while the
// host's agent session is connected, and its requests reach that agent.
func TestHubAgentHTTPOnlyWhenLive(t *testing.T) {
	st := b2Store(t)
	key := b2Enrolled(t, st, b2ID, "nas")
	h := b2Hub(t, st)
	if c, ok := h.AgentHTTP(b2ID); ok || c != nil {
		t.Fatal("client before the agent connected")
	}
	if _, ok := h.AgentHTTP("local"); ok {
		t.Fatal("client for the local host")
	}
	handle, shutdown := tunnel.ServeHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "agent says "+r.URL.Path)
	}))
	t.Cleanup(func() { _ = shutdown(context.Background()) })
	p := tunnel.NewPair(t, tunnel.PairOptions{Key: key, Handlers: map[tunnel.Kind]func(net.Conn){tunnel.KindAgent: handle}})
	h.Attach(b2ID, p.Server, AgentInfo{})
	c, ok := h.AgentHTTP(b2ID)
	if !ok || c == nil {
		t.Fatal("no client for a live agent")
	}
	res, err := c.Get("http://agent/agent/v1/stacks")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) != "agent says /agent/v1/stacks" {
		t.Fatalf("body %q", body)
	}
	p.Server.Close(tunnel.CloseGoingAway, "bye")
	<-p.Server.Done()
	if _, ok := h.AgentHTTP(b2ID); ok {
		t.Fatal("client after the session ended")
	}
}
