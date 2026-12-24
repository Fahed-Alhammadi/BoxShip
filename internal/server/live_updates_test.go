package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

// liveStream opens GET /api/updates/events as s and returns its events
// after the hello, which must come first. The channel closes with the stream.
func liveStream(t *testing.T, srv *httptest.Server, s session) <-chan liveEvent {
	t.Helper()
	ch := liveStreamRaw(t, srv, s)
	if ev := nextLive(t, ch); ev.Type != "hello" || ev.Version != version.Version {
		t.Fatalf("first message %+v, want hello", ev)
	}
	return ch
}

func liveStreamRaw(t *testing.T, srv *httptest.Server, s session) <-chan liveEvent {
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
	out := make(chan liveEvent, 256)
	go func() {
		defer close(out)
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
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("the live stream ended")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no live event")
	}
	return liveEvent{}
}

func noLive(t *testing.T, ch <-chan liveEvent) {
	t.Helper()
	select {
	case ev, ok := <-ch:
		t.Fatalf("unexpected live event %+v (open %v)", ev, ok)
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
	sub, err := h.subscribe(1)
	if err != nil {
		t.Fatal(err)
	}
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

// liveEnv is an accessEnv behind a real HTTP server.
func liveEnv(t *testing.T, mutate func(*Deps)) (*accessEnv, *httptest.Server) {
	t.Helper()
	e := newAccessEnv(t, mutate)
	srv := httptest.NewServer(e.h)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	return e, srv
}

func wantLive(t *testing.T, who string, ch <-chan liveEvent, want ...liveEvent) {
	t.Helper()
	for _, w := range want {
		got := nextLive(t, ch)
		if !reflect.DeepEqual(got, w) {
			t.Fatalf("%s: got %+v, want %+v", who, got, w)
		}
	}
}

func waitEnd(t *testing.T, ch <-chan liveEvent) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("the stream did not end")
		}
	}
}

// Every audience: a host's users, administrators, everyone, one user.
func TestLiveAudiences(t *testing.T) {
	e, srv := liveEnv(t, nil)
	e.exec(t, `INSERT INTO host_users VALUES (?, ?)`, remoteID, e.bobID)
	admin, bob := liveStream(t, srv, e.admin), liveStream(t, srv, e.bob)
	no := false

	e.s.publishStack("local", "web") // bob has no access there
	wantLive(t, "admin", admin, liveEvent{Type: "stack", HostID: "local", Name: "web", Running: &no})
	e.s.publishStack(remoteID, "blog")
	for who, ch := range map[string]<-chan liveEvent{"admin": admin, "bob": bob} {
		wantLive(t, who, ch, liveEvent{Type: "stack", HostID: remoteID, Name: "blog", Running: &no})
	}
	for _, area := range []string{areaUsers, areaTeams, areaSettings, areaBackups} {
		e.s.publishApp(area)
		wantLive(t, "admin", admin, liveEvent{Type: "app", Area: area})
	}
	e.s.publishUpdates("") // BoxShip's own updates
	wantLive(t, "admin", admin, liveEvent{Type: "check", Checking: &no})
	e.s.publishMe(e.bobID, e.bobID)
	wantLive(t, "bob", bob, liveEvent{Type: "me"})
	for _, area := range []string{areaRegistries, areaTemplates} {
		e.s.publishApp(area)
		wantLive(t, "admin", admin, liveEvent{Type: "app", Area: area})
		wantLive(t, "bob", bob, liveEvent{Type: "app", Area: area})
	}
	e.s.publishHosts()
	wantLive(t, "admin", admin, liveEvent{Type: "hosts"})
	wantLive(t, "bob", bob, liveEvent{Type: "hosts"})
	// An event that names neither a host nor an audience goes to nobody.
	e.s.live.publish(liveEvent{Type: "oops"})
	noLive(t, admin)
	noLive(t, bob)
}

// A grant and its removal count for the very next event, not after the
// 30 s re-check.
func TestLiveAccessChangesApplyAtOnce(t *testing.T) {
	e, srv := liveEnv(t, nil)
	bob := liveStream(t, srv, e.bob)
	e.s.publishStack(remoteID, "one") // the refusal is remembered now
	noLive(t, bob)

	path := "/api/users/" + strconv.FormatInt(e.bobID, 10) + "/hosts"
	put := func(ids string, version string) {
		t.Helper()
		if rec := e.admin.do(e.h, "PUT", path, `{"hostIds":[`+ids+`],"version":"`+version+`"}`); rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	put(`"`+remoteID+`"`, store.ListVersion([]string{}))
	wantLive(t, "bob", bob, liveEvent{Type: "me"}, liveEvent{Type: "hosts"})
	e.s.publishStack(remoteID, "two")
	if ev := nextLive(t, bob); ev.Name != "two" {
		t.Fatalf("after the grant %+v", ev)
	}
	put(``, store.ListVersion([]string{remoteID}))
	wantLive(t, "bob", bob, liveEvent{Type: "me"}, liveEvent{Type: "hosts"})
	e.s.publishStack(remoteID, "three")
	noLive(t, bob)
}

// A stream ends at once when its session does: sign-out, a new password.
func TestLiveStreamEndsWithSession(t *testing.T) {
	e, srv := liveEnv(t, nil)
	first, second := liveStream(t, srv, e.bob), liveStream(t, srv, signIn(t, e.h, "bob"))
	if rec := e.bob.do(e.h, "POST", "/api/auth/logout", ""); rec.Code != 204 {
		t.Fatalf("logout %d", rec.Code)
	}
	waitEnd(t, first)
	noLive(t, second) // another session of the same user goes on, and hears nothing
	rec := e.admin.do(e.h, "POST", "/api/users/"+strconv.FormatInt(e.bobID, 10)+"/password", `{"password":"another good password"}`)
	if rec.Code != 204 {
		t.Fatalf("set password: %d %s", rec.Code, rec.Body)
	}
	waitEnd(t, second)
}

// The stream's regular re-check never extends the session (auth-access-4).
func TestLiveStreamDoesNotExtendSession(t *testing.T) {
	shortRecheck(t)
	e, srv := liveEnv(t, nil)
	liveStream(t, srv, e.bob)
	var before string
	e.exec(t, `UPDATE sessions SET last_seen_at = '2026-01-01T00:00:00.000000000Z' WHERE user_id = ?`, e.bobID)
	read := func() (seen string) {
		if err := e.db.QueryRow(`SELECT last_seen_at || expires_at FROM sessions WHERE user_id = ?`, e.bobID).Scan(&seen); err != nil {
			t.Fatal(err)
		}
		return seen
	}
	before = read()
	time.Sleep(400 * time.Millisecond) // several re-checks
	if after := read(); after != before {
		t.Fatalf("the session moved from %s to %s", before, after)
	}
}

// One user can't take every stream (auth-access-8).
func TestLiveStreamsPerUser(t *testing.T) {
	h := newLiveHub()
	var subs []*liveSub
	for range liveMaxPerUser {
		sub, err := h.subscribe(1)
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, sub)
	}
	if _, err := h.subscribe(1); !errors.Is(err, errLiveUserFull) {
		t.Fatalf("stream %d of a user: %v", liveMaxPerUser+1, err)
	}
	if _, err := h.subscribe(2); err != nil {
		t.Fatalf("another user: %v", err)
	}
	h.unsubscribe(subs[0])
	h.unsubscribe(subs[0]) // twice counts once
	if _, err := h.subscribe(1); err != nil {
		t.Fatalf("after one closed: %v", err)
	}
	if _, err := h.subscribe(1); !errors.Is(err, errLiveUserFull) {
		t.Fatal("the count is off")
	}
	for id := int64(3); h.count() < liveMaxStreams; id++ {
		if _, err := h.subscribe(id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.subscribe(9999); !errors.Is(err, errLiveFull) {
		t.Fatalf("over the total: %v", err)
	}
}

func TestLiveStreamsPerUserAnswer429(t *testing.T) {
	e := newAccessEnv(t, nil)
	for range liveMaxPerUser {
		if _, err := e.s.live.subscribe(e.bobID); err != nil {
			t.Fatal(err)
		}
	}
	if rec := e.bob.do(e.h, "GET", "/api/updates/events", ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("code %d", rec.Code)
	}
}

// Open streams end when the server stops, so Shutdown does not wait for
// them (auth-access-1).
func TestLiveStreamsEndAtShutdown(t *testing.T) {
	bg, stop := context.WithCancel(context.Background())
	defer stop()
	e, srv := liveEnv(t, func(d *Deps) { d.Background = bg })
	ch := liveStream(t, srv, e.admin)
	stop()
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Config.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown with an open stream: %v", err)
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("shutdown took %v", took)
	}
	waitEnd(t, ch)
}
