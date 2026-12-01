package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

func dialEvents(t *testing.T, ctx context.Context, srv *httptest.Server, e *env, query string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	h := http.Header{"Cookie": []string{e.cookie.String()}}
	for k, v := range hdr {
		h[k] = v
	}
	return websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/events"+query, &websocket.DialOptions{HTTPHeader: h})
}

// waitEventsCalls waits until the fake has seen n Events calls.
func waitEventsCalls(t *testing.T, f *dockertest.FakeAPI, n int) []context.Context {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if ctxs := f.EventContexts(); len(ctxs) >= n {
			return ctxs
		}
		if time.Now().After(deadline) {
			t.Fatal("engine event stream not opened")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestEventsInvalidType400(t *testing.T) {
	e := newEnv(t, nil)
	cases := map[string]string{
		"?type=swarm":     "invalid event type",
		"?type=Container": "invalid event type",
		"?type=container&type=image&type=network&type=volume&type=daemon&type=container": "at most 5 event types",
		"?container=../x":  "invalid container id",
		"?container=":      "invalid container id",
		"?since=yesterday": "invalid since",
		"?since=-5":        "invalid since",
		"?container=" + strings.Repeat("&container=a", 21): "at most 20 containers",
	}
	for q, msg := range cases {
		wantError(t, e.req("GET", "/api/hosts/local/events"+q), 400, msg)
	}
	if hasCall(e.fake, "events") {
		t.Fatal("engine called")
	}
}

func TestEventFilterOf(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	parse := func(q string) docker.EventFilter {
		r := httptest.NewRequest("GET", "/x"+q, nil)
		f, msg := eventFilterOf(r, now)
		if msg != "" {
			t.Fatalf("%s: %s", q, msg)
		}
		return f
	}
	f := parse("?type=container&type=image&type=container&container=web&container=abc123")
	if !slices.Equal(f.Types, []string{"container", "image"}) || !slices.Equal(f.Containers, []string{"web", "abc123"}) || !f.Since.IsZero() {
		t.Fatalf("filter %+v", f)
	}
	hourAgo := now.Add(-time.Hour)
	if f := parse("?since=" + strconv.FormatInt(hourAgo.Unix(), 10)); !f.Since.Equal(hourAgo) {
		t.Fatalf("since %v", f.Since)
	}
}

func TestEventsSinceClamped(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	for q, want := range map[string]time.Time{
		"?since=0": now.Add(-24 * time.Hour),
		"?since=" + strconv.FormatInt(now.Add(-48*time.Hour).Unix(), 10): now.Add(-24 * time.Hour),
		"?since=" + strconv.FormatInt(now.Add(time.Hour).Unix(), 10):     now,
	} {
		f, msg := eventFilterOf(httptest.NewRequest("GET", "/x"+q, nil), now)
		if msg != "" || !f.Since.Equal(want) {
			t.Errorf("%s: since %v msg %q, want %v", q, f.Since, msg, want)
		}
	}
}

func TestEventsFilterPassedToEngine(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.EventsCh = make(chan docker.Event) })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	since := time.Now().Add(-time.Hour).Unix()
	conn, _, err := dialEvents(t, ctx, srv, e, "?type=container&type=volume&container=web&since="+strconv.FormatInt(since, 10), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	waitEventsCalls(t, e.fake, 1)
	f := e.fake.LastEventFilter()
	if !slices.Equal(f.Types, []string{"container", "volume"}) || !slices.Equal(f.Containers, []string{"web"}) || f.Since.Unix() != since {
		t.Fatalf("filter %+v", f)
	}
}

func TestEventsStreamed(t *testing.T) {
	ch := make(chan docker.Event)
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.EventsCh = ch })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := dialEvents(t, ctx, srv, e, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	attrs := map[string]string{"name": "web", "image": "nginx", "big": strings.Repeat("é", 1000)}
	for i := range 80 {
		attrs["label"+strconv.Itoa(i)] = "v"
	}
	at := time.Date(2026, 6, 1, 12, 0, 0, 5, time.UTC)
	ch <- docker.Event{Time: at, Type: "container", Action: "start", ActorID: "abc", ActorName: "web", Attributes: attrs}
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got docker.Event
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Type != "container" || got.Action != "start" || got.ActorID != "abc" || got.ActorName != "web" || !got.Time.Equal(at) {
		t.Fatalf("event %+v", got)
	}
	if len(got.Attributes) != 64 || got.Attributes["name"] != "web" || got.Attributes["image"] != "nginx" {
		t.Fatalf("attributes: %d keys, name %q", len(got.Attributes), got.Attributes["name"])
	}
	if b := got.Attributes["big"]; len(b) > 1024+len("…") || !strings.HasSuffix(b, "…") || !strings.HasPrefix(b, "é") {
		t.Fatalf("big attribute %d bytes", len(b))
	}
	if !strings.Contains(string(data), `"actorName":"web"`) {
		t.Fatalf("frame %s", data)
	}
}

func TestEventsEngineErrorFrame(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.EventsErr = errors.New("engine went away") })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := dialEvents(t, ctx, srv, e, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"type":"error","message":"engine went away"}` {
		t.Fatalf("frame %s", data)
	}
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusInternalError {
		t.Fatalf("close %v", err)
	}
}

func TestEventsCrossOrigin403(t *testing.T) {
	e := newEnv(t, nil)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := dialEvents(t, ctx, srv, e, "", http.Header{"Origin": []string{"https://evil.example"}})
	if err == nil {
		t.Fatal("cross-origin websocket accepted")
	}
	if resp == nil || resp.StatusCode != 403 {
		t.Fatalf("resp %+v err %v", resp, err)
	}
	if hasCall(e.fake, "events") {
		t.Fatal("engine stream opened for a cross-origin page")
	}
	// and without a session
	_, resp, err = websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/events", nil)
	if err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("no session: resp %+v err %v", resp, err)
	}
}

func TestEventsClientGoneCancelsEngine(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.EventsCh = make(chan docker.Event) })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := dialEvents(t, ctx, srv, e, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	engineCtx := waitEventsCalls(t, e.fake, 1)[0]
	conn.Close(websocket.StatusNormalClosure, "")
	select {
	case <-engineCtx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("engine event stream not cancelled after the client left")
	}
}
