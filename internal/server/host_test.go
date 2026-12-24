package server

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

func TestOverview(t *testing.T) {
	info := docker.HostInfo{Name: "box", ServerVersion: "29.0.1", APIVersion: "1.52", OS: "Debian", CPUs: 4, MemTotal: 8 << 30,
		Containers: 3, Running: 2, Stopped: 1, Images: 7}
	withGPU := info
	withGPU.Runtimes, withGPU.DefaultRuntime, withGPU.CDIDevices = []string{"nvidia", "runc"}, "runc", []string{"nvidia.com/gpu=0"}
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.InfoResult = withGPU })
	rec := e.req("GET", "/api/hosts/local/overview")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got overviewJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Info, info) {
		t.Fatalf("got %+v", got)
	}
	// Runtimes and CDI devices reach browsers only through /gpus.
	if strings.Contains(rec.Body.String(), "nvidia") {
		t.Fatalf("GPU engine info in the overview: %s", rec.Body)
	}
}

func TestOverviewEngineError502(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.Errs = map[string]error{"Info": errors.New("engine hiccup")} })
	wantError(t, e.req("GET", "/api/hosts/local/overview"), 502, "engine hiccup")
}

func TestOverviewUnreachable503(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.PingErr = errors.New("cannot connect") })
	wantError(t, e.req("GET", "/api/hosts/local/overview"), 503, "cannot connect")
	wantError(t, e.req("GET", "/api/hosts/local/disk-usage"), 503, "cannot connect")
}

func TestDiskUsageCached(t *testing.T) {
	du := docker.DiskUsage{Images: docker.DiskUsageRow{Count: 3, Active: 1, Size: 300, Reclaimable: 200}}
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.DiskUsageResult = du })
	for range 2 {
		rec := e.req("GET", "/api/hosts/local/disk-usage")
		if rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		var got docker.DiskUsage
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got != du {
			t.Fatalf("got %+v %v", got, err)
		}
	}
	if n := e.fake.Calls("DiskUsage"); n != 1 {
		t.Fatalf("engine calls %d, want 1", n)
	}
	e.req("GET", "/api/hosts/local/disk-usage?refresh=1")
	if n := e.fake.Calls("DiskUsage"); n != 2 {
		t.Fatalf("engine calls after refresh %d, want 2", n)
	}
}

func TestDiskUsageErrorNotCached(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.FailNth = map[string]int{"DiskUsage": 1} })
	if rec := e.req("GET", "/api/hosts/local/disk-usage"); rec.Code != 502 {
		t.Fatalf("first: %d", rec.Code)
	}
	if rec := e.req("GET", "/api/hosts/local/disk-usage"); rec.Code != 200 {
		t.Fatalf("second: %d %s", rec.Code, rec.Body)
	}
}

// A prune, an image or a volume removal and a build make the measured disk
// use old, and so does a measurement that ran meanwhile (live-updates-19).
func TestDiskUsageMeasuredAgainAfterRemovals(t *testing.T) {
	e := newAccessEnv(t, nil)
	read := func() int {
		t.Helper()
		if rec := e.admin.do(e.h, "GET", "/api/hosts/local/disk-usage", ""); rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return e.fake.Calls("DiskUsage")
	}
	n := read()
	if read() != n {
		t.Fatal("not cached")
	}
	for _, path := range []string{"/images/prune", "/volumes/prune"} {
		if rec := e.admin.do(e.h, "POST", "/api/hosts/local"+path, `{}`); rec.Code != 200 {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		if got := read(); got != n+1 {
			t.Fatalf("%s: disk use not measured again", path)
		}
		n++
	}
	// Not the business of a user without access.
	e.bob.do(e.h, "POST", "/api/hosts/local/images/prune", `{}`)
	if read() != n {
		t.Fatal("dropped by a user without access")
	}
}

// Only a request for a host the user may use, that exists, drops the
// measured disk use: many handlers refuse a bad ID before they look at the
// host.
func TestDiskUsageKeptForUnresolvedHosts(t *testing.T) {
	e := newAccessEnv(t, nil)
	path := "/api/hosts/" + remoteID
	if rec := e.admin.do(e.h, "GET", path+"/disk-usage", ""); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	cached := func() (hit bool, gens int) {
		e.s.diskMu.Lock()
		defer e.s.diskMu.Unlock()
		_, hit = e.s.diskCache[remoteID]
		return hit, len(e.s.diskGen)
	}
	_, before := cached()
	if rec := e.bob.do(e.h, "GET", path+"/disk-usage", ""); rec.Code != 404 {
		t.Fatalf("bob may use the host: %d", rec.Code)
	}
	for _, s := range []session{e.bob, e.admin} {
		for _, host := range []string{"/api/hosts/" + strings.Repeat("x", 5000), "/api/hosts/bbbbbbbbbbbb"} {
			if rec := s.do(e.h, "DELETE", host+"/containers/!", ""); rec.Code != 400 {
				t.Fatalf("unknown host: %d %s", rec.Code, rec.Body)
			}
		}
	}
	for _, rt := range [][2]string{{"DELETE", "/containers/!"}, {"DELETE", "/volumes/!"}, {"POST", "/images/pull"}} {
		if rec := e.bob.do(e.h, rt[0], path+rt[1], `{}`); rec.Code != 400 && rec.Code != 404 {
			t.Fatalf("%s: %d %s", rt[1], rec.Code, rec.Body)
		}
	}
	if hit, gens := cached(); !hit || gens != before {
		t.Fatalf("cached %v, %d hosts remembered (%d before)", hit, gens, before)
	}
}
