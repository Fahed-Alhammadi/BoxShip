package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe/probetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/metrics"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// b1Env is an access env (admin, bob, local and an agent host) with
// settings, a fake local probe and, optionally, a running collector.
type b1Env struct {
	*accessEnv
	svc   *settings.Service
	col   *metrics.Collector
	probe *probetest.FakeProbe
}

func b1NewEnv(t *testing.T, withCollector bool) *b1Env {
	t.Helper()
	out := &b1Env{probe: probetest.New(probetest.HostCounters(), hostprobe.Facts{})}
	out.accessEnv = newAccessEnv(t, func(d *Deps) {
		ctx := context.Background()
		svc, err := settings.New(ctx, d.Store, nil)
		if err != nil {
			t.Fatal(err)
		}
		v := svc.Get()
		v.MetricsEnabled, v.MetricsLiveSeconds = false, 1 // no ticks during the test; live every second
		if err := svc.Update(ctx, v); err != nil {
			t.Fatal(err)
		}
		d.Settings, out.svc = svc, svc
		d.LocalProbe = out.probe
		if !withCollector {
			return
		}
		out.col = metrics.New(metrics.Config{
			Store: d.Store, Hosts: d.Hosts, Settings: svc.Get, Logger: d.Logger,
			Probe: func(h hosts.Host) hostprobe.Probe { return SelectHostProbe(h, out.probe, nil, nil) },
		})
		d.Metrics = out.col
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { out.col.Run(runCtx); close(done) }()
		t.Cleanup(func() { cancel(); <-done })
	})
	return out
}

func b1Ptr[T any](v T) *T { return &v }

// b1Write stores rows for local and the agent host around now.
func (e *b1Env) b1Write(t *testing.T) int64 {
	t.Helper()
	now := time.Now().Unix() / 60 * 60
	var hrows []store.MetricHostRow
	var crows []store.MetricContainerRow
	for i, ts := range []int64{now - 120, now - 60, now} {
		for _, h := range []string{"local", remoteID} {
			hrows = append(hrows, store.MetricHostRow{HostID: h, TS: ts, CPU: b1Ptr(float64(10 * (i + 1))),
				MemUsed: b1Ptr(int64(25)), MemTotal: b1Ptr(int64(100)), Running: b1Ptr(1)})
		}
		crows = append(crows,
			store.MetricContainerRow{HostID: "local", Name: "web", ContainerID: "c1", TS: ts, CPU: b1Ptr(5.0), MemUsed: b1Ptr(int64(7))},
			store.MetricContainerRow{HostID: "local", Name: "db", ContainerID: "c2", TS: ts, CPU: b1Ptr(50.0)},
			store.MetricContainerRow{HostID: remoteID, Name: "nas-app", ContainerID: "c3", TS: ts, CPU: b1Ptr(1.0)})
	}
	if _, err := e.st.WriteTick(context.Background(), hrows, crows, 100); err != nil {
		t.Fatal(err)
	}
	return now
}

func b1Decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if rec.Code != 200 {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return v
}

func TestMetricsHostHistory(t *testing.T) {
	e := b1NewEnv(t, false)
	now := e.b1Write(t)
	got := b1Decode[metrics.HostMetrics](t, e.admin.do(e.h, "GET", "/api/hosts/local/metrics?range=1h", ""))
	if got.Host.Range != "1h" || got.Host.Step != 60 || len(got.Host.Points) != 3 {
		t.Fatalf("history %+v", got.Host)
	}
	if p := got.Host.Points[2]; p.T != now || *p.CPU != 30 || *p.MemUsed != 25 || p.NetRx != nil || *p.Running != 1 {
		t.Fatalf("point %+v", p)
	}
	if got.Disk == nil || got.Notes == nil {
		t.Fatalf("nil lists: %+v", got)
	}
	// Default range 24h: 4-minute buckets.
	got = b1Decode[metrics.HostMetrics](t, e.admin.do(e.h, "GET", "/api/hosts/local/metrics", ""))
	if got.Host.Range != "24h" || got.Host.Step != 240 || len(got.Host.Points) < 1 || len(got.Host.Points) > 2 {
		t.Fatalf("24h %+v", got.Host)
	}
	for _, bad := range []string{"2h", "1d", "-1h", "1h%00"} {
		if rec := e.admin.do(e.h, "GET", "/api/hosts/local/metrics?range="+bad, ""); rec.Code != 400 {
			t.Errorf("range %q: %d", bad, rec.Code)
		}
	}
	// History follows host access.
	if rec := e.bob.do(e.h, "GET", "/api/hosts/local/metrics", ""); !isUnknownHost(rec) {
		t.Fatalf("bob without access: %d %s", rec.Code, rec.Body)
	}
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	if rec := e.bob.do(e.h, "GET", "/api/hosts/local/metrics?range=6h", ""); rec.Code != 200 {
		t.Fatalf("bob with access: %d", rec.Code)
	}
	if rec := e.bob.do(e.h, "GET", "/api/hosts/"+remoteID+"/metrics", ""); !isUnknownHost(rec) {
		t.Fatalf("bob on the other host: %d", rec.Code)
	}
	// An empty history is an empty list, not null.
	e.exec(t, `DELETE FROM metric_host`)
	if rec := e.admin.do(e.h, "GET", "/api/hosts/local/metrics", ""); !strings.Contains(rec.Body.String(), `"points":[]`) {
		t.Fatalf("empty %s", rec.Body)
	}
}

func TestMetricsContainers(t *testing.T) {
	e := b1NewEnv(t, false)
	e.b1Write(t)
	rows := b1Decode[[]metrics.ContainerRow](t, e.admin.do(e.h, "GET", "/api/hosts/local/metrics/containers", ""))
	if len(rows) != 2 || rows[0].Name != "db" || rows[1].Name != "web" || rows[1].ContainerID != "c1" ||
		len(rows[1].CPU) != 3 || *rows[1].Latest.MemUsed != 7 {
		t.Fatalf("rows %+v", rows)
	}
	hist := b1Decode[metrics.History[metrics.ContainerPoint]](t, e.admin.do(e.h, "GET", "/api/hosts/local/metrics/containers/web?range=1h", ""))
	if hist.Range != "1h" || len(hist.Points) != 3 || *hist.Points[0].CPU != 5 {
		t.Fatalf("history %+v", hist)
	}
	// Unknown name: no points. Invalid name: 404.
	if rec := e.admin.do(e.h, "GET", "/api/hosts/local/metrics/containers/nope", ""); !strings.Contains(rec.Body.String(), `"points":[]`) {
		t.Fatalf("unknown name %d %s", rec.Code, rec.Body)
	}
	for _, bad := range []string{"bad%20name", "-x", "..", strings.Repeat("a", 129)} {
		if rec := e.admin.do(e.h, "GET", "/api/hosts/local/metrics/containers/"+bad, ""); rec.Code != 404 || !strings.Contains(rec.Body.String(), "unknown container") {
			t.Errorf("name %q: %d %s", bad, rec.Code, rec.Body)
		}
	}
	if rec := e.admin.do(e.h, "GET", "/api/hosts/local/metrics/containers/web?range=5m", ""); rec.Code != 400 {
		t.Fatalf("range: %d", rec.Code)
	}
	// Another host's container by name is not visible through this host.
	if rec := e.admin.do(e.h, "GET", "/api/hosts/local/metrics/containers/nas-app", ""); !strings.Contains(rec.Body.String(), `"points":[]`) {
		t.Fatalf("cross host %s", rec.Body)
	}
	for _, p := range []string{"/metrics/containers", "/metrics/containers/web"} {
		if rec := e.bob.do(e.h, "GET", "/api/hosts/local"+p, ""); !isUnknownHost(rec) {
			t.Errorf("bob %s: %d", p, rec.Code)
		}
	}
}

func TestMetricsSummaryFiltersHosts(t *testing.T) {
	e := b1NewEnv(t, true)
	e.b1Write(t)
	sum := b1Decode[metrics.Summary](t, e.admin.do(e.h, "GET", "/api/metrics/summary", ""))
	if sum.Enabled || sum.Interval != 60 || sum.RetentionHours != 24 || len(sum.Hosts) != 2 {
		t.Fatalf("summary %+v", sum)
	}
	loc := sum.Hosts[0]
	if loc.HostID != "local" || loc.Latest == nil || *loc.Latest.CPU != 30 || len(loc.CPU) != 3 || loc.Mem[0] != 25 ||
		loc.Running != 1 || loc.Stopped != 0 || loc.Disk == nil || loc.Notes == nil {
		t.Fatalf("local %+v", loc)
	}
	// Bob sees nothing, then only the host he may use.
	sum = b1Decode[metrics.Summary](t, e.bob.do(e.h, "GET", "/api/metrics/summary", ""))
	if len(sum.Hosts) != 0 {
		t.Fatalf("bob without access sees %+v", sum.Hosts)
	}
	e.exec(t, `INSERT INTO host_users VALUES (?, ?)`, remoteID, e.bobID)
	sum = b1Decode[metrics.Summary](t, e.bob.do(e.h, "GET", "/api/metrics/summary", ""))
	if len(sum.Hosts) != 1 || sum.Hosts[0].HostID != remoteID {
		t.Fatalf("bob sees %+v", sum.Hosts)
	}
	if !strings.Contains(e.bob.do(e.h, "GET", "/api/metrics/summary", "").Body.String(), `"hosts":[{`) {
		t.Fatal("hosts not a list")
	}
	// GPU counts come from the GPU info.
	if gpuCount(GPUInfo{Devices: make([]hostprobe.GPU, 2)}) != 2 ||
		gpuCount(GPUInfo{Available: true, CDI: []string{"nvidia.com/gpu=0", "nvidia.com/gpu=all"}}) != 1 ||
		gpuCount(GPUInfo{CDI: []string{"nvidia.com/gpu=0"}}) != 0 {
		t.Fatal("gpu count")
	}
}

func TestMetricsDelete(t *testing.T) {
	e := b1NewEnv(t, false)
	e.b1Write(t)
	if rec := e.bob.do(e.h, "DELETE", "/api/metrics", ""); rec.Code != 403 {
		t.Fatalf("bob: %d", rec.Code)
	}
	if rec := do(e.h, "DELETE", "/api/metrics", "", map[string]string{csrfHeader: "wrong"}, e.admin.cookie); rec.Code != 403 {
		t.Fatalf("bad csrf: %d", rec.Code)
	}
	if rec := e.admin.do(e.h, "DELETE", "/api/metrics", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("admin: %d %s", rec.Code, rec.Body)
	}
	got := b1Decode[metrics.HostMetrics](t, e.admin.do(e.h, "GET", "/api/hosts/local/metrics?range=1h", ""))
	if len(got.Host.Points) != 0 {
		t.Fatalf("points left %d", len(got.Host.Points))
	}
	if rows := b1Decode[[]metrics.ContainerRow](t, e.admin.do(e.h, "GET", "/api/hosts/local/metrics/containers", "")); len(rows) != 0 {
		t.Fatalf("containers left %+v", rows)
	}
}

func b1Dial(ctx context.Context, srv *httptest.Server, s session, hostID string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
	h := http.Header{"Cookie": []string{s.cookie.String()}}
	for k, v := range hdr {
		h[k] = v
	}
	return websocket.Dial(ctx, wsURL(srv)+"/api/hosts/"+hostID+"/metrics/live", &websocket.DialOptions{HTTPHeader: h})
}

func b1ReadFrame(ctx context.Context, t *testing.T, c *websocket.Conn) (metrics.HostLive, error) {
	t.Helper()
	_, data, err := c.Read(ctx)
	if err != nil {
		return metrics.HostLive{}, err
	}
	var f metrics.HostLive
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("frame %s: %v", data, err)
	}
	return f, nil
}

func TestMetricsLiveFrames(t *testing.T) {
	e := b1NewEnv(t, true)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := b1Dial(ctx, srv, e.admin, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	start := time.Now()
	var frames []metrics.HostLive
	for len(frames) < 3 {
		f, err := b1ReadFrame(ctx, t, conn)
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, f)
	}
	// metricsLiveSeconds = 1: three frames take about two seconds.
	if d := time.Since(start); d < 1500*time.Millisecond || d > 5*time.Second {
		t.Fatalf("three frames in %v", d)
	}
	for _, f := range frames {
		if f.Type != metrics.FrameSample || f.Source != "host" || f.MemTotal == nil || *f.MemTotal != 8<<30 {
			t.Fatalf("frame %+v", f)
		}
	}
	// One probe read per period for two watchers.
	conn2, _, err := b1Dial(ctx, srv, e.admin, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.CloseNow()
	before := e.probe.CountersCalls()
	for range 2 {
		if _, err := b1ReadFrame(ctx, t, conn2); err != nil {
			t.Fatal(err)
		}
		if _, err := b1ReadFrame(ctx, t, conn); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.probe.CountersCalls() - before; n > 3 {
		t.Fatalf("%d probe reads for two frames each on two sockets", n)
	}
}

func TestMetricsLiveRefusals(t *testing.T) {
	e := b1NewEnv(t, true)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Cross-origin page: refused before anything runs.
	_, resp, err := b1Dial(ctx, srv, e.admin, "local", http.Header{"Origin": []string{"https://evil.example"}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross origin: %v %v", err, resp)
	}
	// No access, unknown host, no session.
	if _, resp, err := b1Dial(ctx, srv, e.bob, "local", nil); err == nil || resp.StatusCode != 404 {
		t.Fatalf("bob: %v", err)
	}
	if _, resp, err := websocket.Dial(ctx, wsURL(srv)+"/api/hosts/local/metrics/live", nil); err == nil || resp.StatusCode != 401 {
		t.Fatalf("signed out: %v", err)
	}
	// A plain GET is not a stream.
	if rec := e.admin.do(e.h, "GET", "/api/hosts/local/metrics/live", ""); rec.Code != 400 {
		t.Fatalf("plain GET %d", rec.Code)
	}

	// Too many live views: 1013.
	var cancels []func()
	for range metrics.MaxLivePerHost {
		_, c, err := e.col.LiveUser("local", 0)
		if err != nil {
			t.Fatal(err)
		}
		cancels = append(cancels, c)
	}
	conn, _, err := b1Dial(ctx, srv, e.admin, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	f, err := b1ReadFrame(ctx, t, conn)
	if err != nil || f.Type != metrics.FrameError || !strings.Contains(f.Message, "too many live views") {
		t.Fatalf("busy frame %+v %v", f, err)
	}
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusTryAgainLater {
		t.Fatalf("busy close %v", err)
	}
	for _, c := range cancels {
		c()
	}

	// One user: at most MaxLivePerUser views of a host, then 1013.
	admin, err := e.st.UserByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	cancels = nil
	for range metrics.MaxLivePerUser {
		_, c, err := e.col.LiveUser("local", admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		cancels = append(cancels, c)
	}
	defer func() {
		for _, c := range cancels {
			c()
		}
	}()
	conn, _, err = b1Dial(ctx, srv, e.admin, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("busy frame: %v", err)
	}
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusTryAgainLater {
		t.Fatalf("per-user close %v", err)
	}
	// Another user still gets a view.
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	conn2, _, err := b1Dial(ctx, srv, e.bob, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.CloseNow()
	if f, err := b1ReadFrame(ctx, t, conn2); err != nil || f.Type != metrics.FrameSample {
		t.Fatalf("bob %+v %v", f, err)
	}
}

func TestMetricsLiveEndsWithSessionAndAccess(t *testing.T) {
	setSessionRecheck(t, 50*time.Millisecond)
	e := b1NewEnv(t, true)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Access revoked.
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	conn, _, err := b1Dial(ctx, srv, e.bob, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if f, err := b1ReadFrame(ctx, t, conn); err != nil || f.Type != metrics.FrameSample {
		t.Fatalf("first frame %+v %v", f, err)
	}
	e.exec(t, `DELETE FROM host_users`)
	if err := b1ReadUntilClosed(ctx, t, conn, reasonAccessEnded); err != nil {
		t.Fatal(err)
	}

	// Signed out.
	conn2, _, err := b1Dial(ctx, srv, e.admin, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.CloseNow()
	if rec := e.admin.do(e.h, "POST", "/api/auth/logout", ""); rec.Code/100 != 2 {
		t.Fatalf("logout %d", rec.Code)
	}
	if err := b1ReadUntilClosed(ctx, t, conn2, reasonSessionEnded); err != nil {
		t.Fatal(err)
	}
}

// b1ReadUntilClosed reads frames until the error frame with reason and a
// policy-violation close.
func b1ReadUntilClosed(ctx context.Context, t *testing.T, c *websocket.Conn, reason string) error {
	t.Helper()
	sawReason := false
	for {
		f, err := b1ReadFrame(ctx, t, c)
		if err != nil {
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation || !sawReason {
				t.Fatalf("close %v (reason frame seen: %v)", err, sawReason)
			}
			return nil
		}
		if f.Type == metrics.FrameError && f.Message == reason {
			sawReason = true
		}
	}
}

func TestMetricsWithoutCollector(t *testing.T) {
	e := b1NewEnv(t, false)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := b1Dial(ctx, srv, e.admin, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if f, err := b1ReadFrame(ctx, t, conn); err != nil || f.Type != metrics.FrameError || f.Message != liveUnavailable {
		t.Fatalf("frame %+v %v", f, err)
	}
	sum := b1Decode[metrics.Summary](t, e.admin.do(e.h, "GET", "/api/metrics/summary", ""))
	if len(sum.Hosts) != 2 || sum.Hosts[0].Latest != nil || sum.Hosts[0].Running != 1 {
		t.Fatalf("summary %+v", sum)
	}
}
