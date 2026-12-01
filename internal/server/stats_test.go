package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

func dialStats(ctx context.Context, srv *httptest.Server, e *env, ref string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
	h := http.Header{"Cookie": []string{e.cookie.String()}}
	for k, v := range hdr {
		h[k] = v
	}
	return websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/containers/"+ref+"/stats", &websocket.DialOptions{HTTPHeader: h})
}

func TestStatsStreamsSamples(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.AddContainer(dockertest.Container{Name: "web"})
		f.StatsSamples = []docker.StatsSample{{MemUsage: 1}, {MemUsage: 2}, {MemUsage: 3, CPUPercent: 12.5}}
	})
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := dialStats(ctx, srv, e, "web", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	for i := int64(1); i <= 3; i++ {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var s docker.StatsSample
		if typ != websocket.MessageText || json.Unmarshal(data, &s) != nil || s.MemUsage != i {
			t.Fatalf("frame %d: %v %s", i, typ, data)
		}
	}
	// The engine ended the stream (container stopped): an end frame, then a
	// normal close.
	_, data, err := conn.Read(ctx)
	if err != nil || string(data) != `{"type":"end"}` {
		t.Fatalf("end frame %s %v", data, err)
	}
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("close %v", err)
	}
	execWaitFor(t, "stream closed", func() bool { return e.fake.StatsStreams()[0].Closed() })
}

func TestStatsMissingContainer404(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.AddContainer(dockertest.Container{Name: "web"}) })
	wantError(t, e.req("GET", "/api/hosts/local/containers/bad%20id/stats"), 400, "invalid container id")
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := dialStats(ctx, srv, e, "nope", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_, data, err := conn.Read(ctx)
	if err != nil || string(data) != `{"message":"container not found","type":"error"}` {
		t.Fatalf("frame %s %v", data, err)
	}
	execWantClosed(t, ctx, conn, websocket.StatusNormalClosure)
}

func TestStatsCrossOrigin403(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.StatsFollow = true })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := dialStats(ctx, srv, e, "abc", http.Header{"Origin": []string{"https://evil.example"}})
	if err == nil {
		t.Fatal("cross-origin stats accepted")
	}
	if resp == nil || resp.StatusCode != 403 {
		t.Fatalf("resp %+v err %v", resp, err)
	}
	// The origin check runs before the engine is contacted.
	if n := len(e.fake.StatsStreams()); n != 0 {
		t.Fatalf("%d stats streams opened for a rejected handshake", n)
	}
}

func TestStatsRequiresSession(t *testing.T) {
	e := newEnv(t, nil)
	wantError(t, do(e.h, "GET", "/api/hosts/local/containers/abc/stats", "", nil), 401, "not signed in")
}

func TestStatsStopsWhenClientLeaves(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.StatsSamples = []docker.StatsSample{{MemUsage: 1}}
		f.StatsFollow = true
	})
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := dialStats(ctx, srv, e, "abc", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatal(err)
	}
	conn.Close(websocket.StatusNormalClosure, "")
	execWaitFor(t, "stream closed", func() bool { return e.fake.StatsStreams()[0].Closed() })
}
