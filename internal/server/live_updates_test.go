package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// liveStream opens GET /api/updates/events as s and returns its events.
func liveStream(t *testing.T, srv *httptest.Server, s session) <-chan liveEvent {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/updates/events", nil)
	req.AddCookie(s.cookie)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	out := make(chan liveEvent, 16)
	go func() {
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			data, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var ev liveEvent
			if json.Unmarshal([]byte(data), &ev) == nil {
				out <- ev
			}
		}
	}()
	return out
}

func nextLive(t *testing.T, ch <-chan liveEvent) liveEvent {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no live event")
	}
	return liveEvent{}
}

func noLive(t *testing.T, ch <-chan liveEvent) {
	t.Helper()
	select {
	case ev := <-ch:
		t.Fatalf("unexpected live event %+v", ev)
	case <-time.After(200 * time.Millisecond):
	}
}

// TestLiveUpdateEvents: job start and end reach every stream whose user
// may see the job, and nobody else; BoxShip's own updates go to admins only.
func TestLiveUpdateEvents(t *testing.T) {
	jobs := updates.NewJobs(updates.JobsConfig{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	e := newAccessEnv(t, func(d *Deps) { d.Jobs = jobs })
	e.exec(t, `INSERT INTO host_users VALUES (?, ?)`, remoteID, e.bobID)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)

	admin := liveStream(t, srv, e.admin)
	bob := liveStream(t, srv, e.bob)
	ctx := context.Background()

	// A job on the local host: bob has no access there.
	j, err := jobs.Start(ctx, updates.JobContainer, "local", "web", 1)
	if err != nil {
		t.Fatal(err)
	}
	if ev := nextLive(t, admin); ev.Type != "job" || ev.JobID != j.ID() || ev.HostID != "local" || ev.Ended == nil || *ev.Ended {
		t.Fatalf("admin start %+v", ev)
	}
	j.Finish(updates.JobDone, nil)
	if ev := nextLive(t, admin); ev.JobID != j.ID() || ev.Ended == nil || !*ev.Ended {
		t.Fatalf("admin end %+v", ev)
	}
	noLive(t, bob)

	// A job on bob's host reaches both.
	j2, err := jobs.Start(ctx, updates.JobHostAll, remoteID, "nas", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range []<-chan liveEvent{admin, bob} {
		if ev := nextLive(t, ch); ev.JobID != j2.ID() || ev.Kind != string(updates.JobHostAll) {
			t.Fatalf("start %+v", ev)
		}
	}
	j2.Finish(updates.JobFailed, nil)
	for _, ch := range []<-chan liveEvent{admin, bob} {
		if ev := nextLive(t, ch); ev.JobID != j2.ID() || !*ev.Ended {
			t.Fatalf("end %+v", ev)
		}
	}

	// An agent self-update on bob's host: admins only.
	j3, err := jobs.Start(ctx, updates.JobAgent, remoteID, "boxship-agent", 1)
	if err != nil {
		t.Fatal(err)
	}
	if ev := nextLive(t, admin); ev.JobID != j3.ID() {
		t.Fatalf("admin agent job %+v", ev)
	}
	noLive(t, bob)
	j3.Finish(updates.JobDone, nil)
}

// TestLiveUpdateEventsNeedSession: no stream without a session.
func TestLiveUpdateEventsNeedSession(t *testing.T) {
	e := newAccessEnv(t, nil)
	if rec := do(e.h, "GET", "/api/updates/events", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("code %d", rec.Code)
	}
}

// TestLiveHubResync: a stream that falls behind gets a resync once it has
// room again, instead of blocking the publisher.
func TestLiveHubResync(t *testing.T) {
	h := newLiveHub()
	sub := h.subscribe()
	for range liveBuffer + 5 {
		h.publish(liveEvent{Type: "job"})
	}
	if !sub.lost {
		t.Fatal("overflow not noticed")
	}
	for range liveBuffer {
		<-sub.ch
	}
	h.publish(liveEvent{Type: "check"})
	if ev := <-sub.ch; ev.Type != "resync" {
		t.Fatalf("got %+v, want resync", ev)
	}
	if ev := <-sub.ch; ev.Type != "check" {
		t.Fatalf("got %+v after resync", ev)
	}
}
