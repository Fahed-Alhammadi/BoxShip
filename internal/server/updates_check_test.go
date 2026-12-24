package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

func b1uSha(c byte) string { return "sha256:" + strings.Repeat(string(c), 64) }

var b1uLocalSelf = strings.Repeat("cd", 32)

type b1uClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *b1uClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *b1uClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type b1uEnv struct {
	*accessEnv
	c      *updates.Checker
	clock  *b1uClock
	remote *dockertest.FakeAPI
}

// b1uNewEnv is an access env with a checker (none when withChecker is
// false). The local host runs two containers of ghcr.io/o/a:1 (an update
// is available) and BoxShip itself; the agent host one of them.
func b1uNewEnv(t *testing.T, withChecker bool) *b1uEnv {
	t.Helper()
	out := &b1uEnv{clock: &b1uClock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}}
	out.accessEnv = newAccessEnv(t, func(d *Deps) {
		reg := d.Hosts.(*staticRegistry)
		reg.hosts[0].ProtectedContainerIDs = []string{b1uLocalSelf}
		out.remote = reg.apis[remoteID].(*dockertest.FakeAPI)
		if withChecker {
			out.c = updates.New(updates.Config{
				Store: d.Store, Hosts: d.Hosts, Settings: settings.Defaults, Now: out.clock.now,
				Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			})
			d.Updates = out.c
		}
	})
	for _, f := range []*dockertest.FakeAPI{out.fake, out.remote} {
		f.AddImage(dockertest.Image{ID: b1uSha('1'), RepoTags: []string{"ghcr.io/o/a:1"}, RepoDigests: []string{"ghcr.io/o/a@" + b1uSha('a')}})
		f.AddImage(dockertest.Image{ID: b1uSha('2'), RepoTags: []string{"ghcr.io/o/pilot:1"}, RepoDigests: []string{"ghcr.io/o/pilot@" + b1uSha('c')}})
		f.Distribution = map[string]dockertest.DistributionResult{
			"ghcr.io/o/a:1":     {Info: docker.DistributionInfo{Digest: b1uSha('b')}},
			"ghcr.io/o/pilot:1": {Info: docker.DistributionInfo{Digest: b1uSha('c')}},
		}
	}
	out.fake.AddContainer(dockertest.Container{Name: "app", Image: "ghcr.io/o/a:1", ImageID: b1uSha('1')})
	out.fake.AddContainer(dockertest.Container{Name: "app2", Image: "ghcr.io/o/a:1", ImageID: b1uSha('1')})
	out.fake.AddContainer(dockertest.Container{ID: b1uLocalSelf, Name: "boxship", Image: "ghcr.io/o/pilot:1", ImageID: b1uSha('2')})
	out.remote.AddContainer(dockertest.Container{Name: "remote-app", Image: "ghcr.io/o/a:1", ImageID: b1uSha('1')})
	return out
}

// check runs a synchronous check of every host (as the scheduler would).
func (e *b1uEnv) checkAll(t *testing.T) {
	t.Helper()
	e.clock.add(2 * time.Minute)
	for _, h := range []string{hosts.LocalID, remoteID} {
		if err := e.c.CheckHost(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
}

func b1uDecode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

func TestUpdatesCheckRoutesWithoutChecker(t *testing.T) {
	e := b1uNewEnv(t, false)
	for _, rt := range [][2]string{
		{"GET", "/api/updates/summary"}, {"POST", "/api/updates/check"}, {"GET", "/api/hosts/local/updates"},
		{"POST", "/api/hosts/local/updates/check"}, {"POST", "/api/hosts/local/updates/ignore"}, {"DELETE", "/api/hosts/local/updates/ignore"},
	} {
		if rec := e.admin.do(e.h, rt[0], rt[1], `{}`); rec.Code != 503 {
			t.Errorf("%s %s: %d %s", rt[0], rt[1], rec.Code, rec.Body)
		}
	}
}

func TestUpdatesSummaryAccess(t *testing.T) {
	e := b1uNewEnv(t, true)
	e.checkAll(t)
	rec := e.admin.do(e.h, "GET", "/api/updates/summary", "")
	if rec.Code != 200 {
		t.Fatalf("admin: %d %s", rec.Code, rec.Body)
	}
	sum := b1uDecode[updates.Summary](t, rec.Body.Bytes())
	if !sum.Enabled || sum.IntervalHours != 6 || sum.Total != 3 || len(sum.Hosts) != 2 || sum.BoxShip.Current == "" {
		t.Fatalf("admin summary %+v", sum)
	}
	for _, h := range sum.Hosts {
		// Containers, not images: two on the local host share one image.
		want := map[string]int{hosts.LocalID: 2, remoteID: 1}[h.HostID]
		if h.Available != want || h.LastRun == nil {
			t.Fatalf("host %+v", h)
		}
	}
	// A user without access sees nothing.
	rec = e.bob.do(e.h, "GET", "/api/updates/summary", "")
	if sum := b1uDecode[updates.Summary](t, rec.Body.Bytes()); rec.Code != 200 || sum.Total != 0 || len(sum.Hosts) != 0 {
		t.Fatalf("bob without access: %d %+v", rec.Code, sum)
	}
	// With access to the agent host only, that host.
	e.exec(t, `INSERT INTO host_users VALUES (?, ?)`, remoteID, e.bobID)
	rec = e.bob.do(e.h, "GET", "/api/updates/summary", "")
	if sum := b1uDecode[updates.Summary](t, rec.Body.Bytes()); sum.Total != 1 || len(sum.Hosts) != 1 || sum.Hosts[0].HostID != remoteID {
		t.Fatalf("bob with access: %+v", sum)
	}
}

func TestHostUpdatesJoin(t *testing.T) {
	e := b1uNewEnv(t, true)
	e.checkAll(t)
	// app is recreated since the check (new ID, same reference and image):
	// it still belongs to the result.
	if err := e.fake.RemoveContainer(context.Background(), "app", true, false); err != nil {
		t.Fatal(err)
	}
	newID := e.fake.AddContainer(dockertest.Container{Name: "app", Image: "ghcr.io/o/a:1", ImageID: b1uSha('1')})
	created := e.clock.now().Add(-time.Hour).Truncate(time.Second)
	if _, err := e.st.PutRollback(context.Background(), store.RollbackRow{HostID: hosts.LocalID, Kind: store.RollbackContainer,
		Target: "app", ImageRef: "ghcr.io/o/a:1", OldImageID: b1uSha('0'), NewImageID: b1uSha('1'), NewDigest: b1uSha('a'),
		RollbackTag: validate.RollbackTag("container", "app", ""), CreatedAt: created}); err != nil {
		t.Fatal(err)
	}
	rec := e.admin.do(e.h, "GET", "/api/hosts/local/updates", "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	hu := b1uDecode[updates.HostUpdates](t, rec.Body.Bytes())
	if len(hu.Targets) != 2 || hu.Summary.Available != 2 {
		t.Fatalf("host updates %+v", hu)
	}
	a, p := hu.Targets[0], hu.Targets[1]
	if a.ImageRef != "ghcr.io/o/a:1" || a.Status != updates.StatusAvailable || a.RemoteDigest != b1uSha('b') || len(a.Containers) != 2 {
		t.Fatalf("target a %+v", a)
	}
	found := false
	for _, c := range a.Containers {
		found = found || (c.Name == "app" && c.ID == newID)
		if c.Protected {
			t.Fatalf("app marked protected %+v", c)
		}
	}
	if !found {
		t.Fatalf("recreated container missing %+v", a.Containers)
	}
	if a.Rollback == nil || a.Rollback.OldImageID != b1uSha('0') || !a.Rollback.Expires.Equal(created.Add(7*24*time.Hour)) ||
		a.Rollback.Tag != "boxship-rollback:c.app" {
		t.Fatalf("rollback %+v", a.Rollback)
	}
	if p.ImageRef != "ghcr.io/o/pilot:1" || len(p.Containers) != 1 || !p.Containers[0].Protected || p.Rollback != nil {
		t.Fatalf("own container %+v", p)
	}
	// Users without access get 404; with access, the same answer.
	if rec := e.bob.do(e.h, "GET", "/api/hosts/local/updates", ""); !isUnknownHost(rec) {
		t.Fatalf("bob: %d", rec.Code)
	}
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	if rec := e.bob.do(e.h, "GET", "/api/hosts/local/updates", ""); rec.Code != 200 {
		t.Fatalf("bob with access: %d", rec.Code)
	}
}

// b1uWaitIdle waits until no check runs on the hosts (after a 202).
func (e *b1uEnv) waitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		busy := false
		for _, s := range e.c.Summary([]string{hosts.LocalID, remoteID}) {
			busy = busy || s.Running || s.LastRun == nil
		}
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the check did not finish")
}

func TestUpdatesCheckNow(t *testing.T) {
	e := b1uNewEnv(t, true)
	// Host check: 202, then 429 with Retry-After within a minute.
	rec := e.admin.do(e.h, "POST", "/api/hosts/local/updates/check", "")
	if rec.Code != 202 {
		t.Fatalf("check: %d %s", rec.Code, rec.Body)
	}
	rec = e.admin.do(e.h, "POST", "/api/hosts/local/updates/check", "")
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("again: %d %q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
	// The check records its start when it begins in the background: let it
	// finish before the clock moves, or it may record the later time.
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s := e.c.Summary([]string{hosts.LocalID}); len(s) == 1 && !s[0].Running && s[0].LastRun != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the local check did not finish")
		}
	}
	e.clock.add(30 * time.Second)
	if rec := e.admin.do(e.h, "POST", "/api/hosts/local/updates/check", ""); rec.Code != 429 || rec.Header().Get("Retry-After") != "30" {
		t.Fatalf("after 30 s: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Users: 404 without access, allowed with it.
	if rec := e.bob.do(e.h, "POST", "/api/hosts/"+remoteID+"/updates/check", ""); !isUnknownHost(rec) {
		t.Fatalf("bob: %d", rec.Code)
	}
	e.exec(t, `INSERT INTO host_users VALUES (?, ?)`, remoteID, e.bobID)
	if rec := e.bob.do(e.h, "POST", "/api/hosts/"+remoteID+"/updates/check", ""); rec.Code != 202 {
		t.Fatalf("bob with access: %d %s", rec.Code, rec.Body)
	}
	e.waitIdle(t)
	if r, ok := e.c.Result(remoteID, "ghcr.io/o/a:1", b1uSha('1')); !ok || r.Status != updates.StatusAvailable {
		t.Fatalf("remote result %+v %t", r, ok)
	}
	// Check every host: admin only, once a minute.
	if rec := e.bob.do(e.h, "POST", "/api/updates/check", ""); rec.Code != 403 {
		t.Fatalf("bob check all: %d", rec.Code)
	}
	e.clock.add(2 * time.Minute)
	if rec := e.admin.do(e.h, "POST", "/api/updates/check", ""); rec.Code != 202 {
		t.Fatalf("check all: %d %s", rec.Code, rec.Body)
	}
	if rec := e.admin.do(e.h, "POST", "/api/updates/check", ""); rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("check all again: %d", rec.Code)
	}
	time.Sleep(20 * time.Millisecond)
	e.waitIdle(t)
}

func TestUpdatesIgnoreRoutes(t *testing.T) {
	e := b1uNewEnv(t, true)
	e.checkAll(t)
	body := func(ref, digest string) string {
		b, _ := json.Marshal(ignoreBody{ImageRef: ref, Digest: digest})
		return string(b)
	}
	for _, tc := range []struct {
		body string
		code int
		want string
	}{
		{body("ghcr.io/o/a:1", "sha256:XYZ"), 400, "invalid digest"},
		{body("ghcr.io/o/a:1", ""), 400, "invalid digest"},
		{body("ghcr.io/o/a@"+b1uSha('a'), b1uSha('b')), 400, "invalid image reference"},
		{body("", b1uSha('b')), 400, "invalid image reference"},
		{body("ghcr.io/o/other:1", b1uSha('b')), 404, "unknown image reference"},
		{`{"imageRef":"ghcr.io/o/a:1","digest":"` + b1uSha('b') + `","extra":1}`, 400, "unknown field"},
	} {
		rec := e.admin.do(e.h, "POST", "/api/hosts/local/updates/ignore", tc.body)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s: %d %s, want %d %q", tc.body, rec.Code, rec.Body, tc.code, tc.want)
		}
	}
	if rec := e.bob.do(e.h, "POST", "/api/hosts/local/updates/ignore", body("ghcr.io/o/a:1", b1uSha('b'))); !isUnknownHost(rec) {
		t.Fatalf("bob: %d", rec.Code)
	}
	if rec := e.admin.do(e.h, "POST", "/api/hosts/local/updates/ignore", body("ghcr.io/o/a:1", b1uSha('b'))); rec.Code != 204 {
		t.Fatalf("ignore: %d %s", rec.Code, rec.Body)
	}
	hu := b1uDecode[updates.HostUpdates](t, e.admin.do(e.h, "GET", "/api/hosts/local/updates", "").Body.Bytes())
	if hu.Targets[0].Status != updates.StatusIgnored || hu.Summary.Available != 0 {
		t.Fatalf("after ignore %+v", hu)
	}
	// Only that host: the agent host still offers it.
	if r, _ := e.c.Result(remoteID, "ghcr.io/o/a:1", b1uSha('1')); r.Status != updates.StatusAvailable {
		t.Fatalf("other host %+v", r)
	}
	if rec := e.admin.do(e.h, "DELETE", "/api/hosts/local/updates/ignore", body("ghcr.io/o/a:1", b1uSha('b'))); rec.Code != 204 {
		t.Fatalf("unignore: %d %s", rec.Code, rec.Body)
	}
	if rec := e.admin.do(e.h, "DELETE", "/api/hosts/local/updates/ignore", body("ghcr.io/o/a:1", b1uSha('b'))); rec.Code != 404 {
		t.Fatalf("unignore again: %d", rec.Code)
	}
	hu = b1uDecode[updates.HostUpdates](t, e.admin.do(e.h, "GET", "/api/hosts/local/updates", "").Body.Bytes())
	if hu.Targets[0].Status != updates.StatusAvailable {
		t.Fatalf("after unignore %+v", hu.Targets[0])
	}
	// The short form names the same reference.
	if rec := e.admin.do(e.h, "POST", "/api/hosts/local/updates/ignore", body("ghcr.io/o/a:1", b1uSha('b'))); rec.Code != 204 {
		t.Fatalf("ignore familiar: %d %s", rec.Code, rec.Body)
	}
}

func TestCheckerLoginsOwnerDecision(t *testing.T) {
	box, err := secret.New(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := newAccessEnv(t, nil)
	ctx := context.Background()
	add := func(name, kind, addr, user, pass string, shared bool, sealWith *secret.Box) {
		t.Helper()
		if _, err := e.st.CreateRegistry(ctx, store.RegistryRow{Name: name, Kind: kind, Address: addr, Username: user, Shared: shared},
			func(id int64) ([]byte, error) { return sealWith.Seal([]byte(pass), registryAAD(id, addr, user)), nil }); err != nil {
			t.Fatal(err)
		}
	}
	other, _ := secret.New(bytes.Repeat([]byte{3}, 32))
	add("ghcr", validate.RegistryKindGHCR, "ghcr.io", "gh", "gh-pass", true, box)
	add("hub", validate.RegistryKindDockerHub, "docker.io", "hubu", "hub-pass", false, box)
	add("broken", validate.RegistryKindV2, "reg.example:5000", "b", "b-pass", true, other)
	var logs syncBuffer
	logins := CheckerLogins(e.st, box, slog.New(slog.NewTextHandler(&logs, nil)))

	// A shared login: every host.
	for _, h := range []string{hosts.LocalID, remoteID} {
		a, err := logins(ctx, "ghcr.io", h)
		if err != nil || a == nil || a.Username != "gh" || a.Password != "gh-pass" {
			t.Fatalf("ghcr for %s: %+v %v", h, a, err)
		}
	}
	// An unshared login: the local host (and the server's own Hub
	// requests, asked as the local host) only.
	if a, err := logins(ctx, "docker.io", hosts.LocalID); err != nil || a == nil || a.Password != "hub-pass" {
		t.Fatalf("hub local: %+v %v", a, err)
	}
	if a, err := logins(ctx, "docker.io", remoteID); a != nil || !errors.Is(err, updates.ErrSharedLoginNeeded) {
		t.Fatalf("hub agent: %+v %v", a, err)
	}
	// No saved login: anonymous.
	if a, err := logins(ctx, "quay.io", remoteID); a != nil || err != nil {
		t.Fatalf("none: %+v %v", a, err)
	}
	// A login that does not open: anonymous, logged once, without the password.
	for range 2 {
		if a, err := logins(ctx, "reg.example:5000", hosts.LocalID); a != nil || err != nil {
			t.Fatalf("broken: %+v %v", a, err)
		}
	}
	if n := strings.Count(logs.String(), "credential unusable"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, logs.String())
	}
	if strings.Contains(logs.String(), "-pass") {
		t.Fatalf("password in the log:\n%s", logs.String())
	}
	// Without a key, nothing opens.
	if a, err := CheckerLogins(e.st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))(ctx, "ghcr.io", hosts.LocalID); a != nil || err != nil {
		t.Fatalf("no box: %+v %v", a, err)
	}
}

// TestCheckerLoginsReachOnlyTheirEngine: through the checker, a shared
// ghcr login goes to the engines that run a ghcr image, and an unshared
// one never reaches the agent host.
func TestCheckerLoginsReachOnlyTheirEngine(t *testing.T) {
	box, _ := secret.New(bytes.Repeat([]byte{9}, 32))
	e := b1uNewEnv(t, true)
	ctx := context.Background()
	if _, err := e.st.CreateRegistry(ctx, store.RegistryRow{Name: "ghcr", Kind: validate.RegistryKindGHCR, Address: "ghcr.io", Username: "gh"},
		func(id int64) ([]byte, error) {
			return box.Seal([]byte("gh-pass"), registryAAD(id, "ghcr.io", "gh")), nil
		}); err != nil {
		t.Fatal(err)
	}
	c := updates.New(updates.Config{Store: e.st, Hosts: &staticRegistry{
		hosts: []hosts.Host{{ID: hosts.LocalID, Status: hosts.Online}, {ID: remoteID, Status: hosts.Online}},
		apis:  map[string]docker.API{hosts.LocalID: e.fake, remoteID: e.remote},
	}, Logins: CheckerLogins(e.st, box, nil), Settings: settings.Defaults, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := c.StartCheckAll(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the check of both hosts", func() bool {
		return !slices.ContainsFunc(c.Summary([]string{hosts.LocalID, remoteID}), func(h updates.HostSummary) bool { return h.Running })
	})
	for _, call := range e.fake.DistributionCalls() {
		if !call.Auth {
			t.Fatalf("local call without the unshared login %+v", call)
		}
	}
	for _, call := range e.remote.DistributionCalls() {
		if call.Auth {
			t.Fatalf("the unshared login reached the agent host %+v", call)
		}
	}
	if len(e.remote.DistributionCalls()) == 0 {
		t.Fatal("agent host not checked")
	}
}

func TestUpdatesCheckImage(t *testing.T) {
	e := b1uNewEnv(t, true)
	post := func(c session, host, body string) *httptest.ResponseRecorder {
		return c.do(e.h, "POST", "/api/hosts/"+host+"/updates/check-image", body)
	}
	// One image of a host, answered when done.
	if rec := post(e.admin, remoteID, `{"imageRef":"ghcr.io/o/a:1"}`); rec.Code != 204 {
		t.Fatalf("check one image: %d %s", rec.Code, rec.Body)
	}
	if r, ok := e.c.Result(remoteID, "ghcr.io/o/a:1", b1uSha('1')); !ok || r.Status != updates.StatusAvailable {
		t.Fatalf("result %+v %t", r, ok)
	}
	// Again within 10 s: 429; another image is not limited by it.
	if rec := post(e.admin, remoteID, `{"imageRef":"ghcr.io/o/a:1"}`); rec.Code != 429 || rec.Header().Get("Retry-After") != "10" {
		t.Fatalf("again: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	e.clock.add(11 * time.Second)
	if rec := post(e.admin, remoteID, `{"imageRef":"ghcr.io/o/a:1"}`); rec.Code != 204 {
		t.Fatalf("after 11 s: %d %s", rec.Code, rec.Body)
	}
	// Not used on the host: 404; not a reference: 400.
	if rec := post(e.admin, remoteID, `{"imageRef":"ghcr.io/o/unused:1"}`); rec.Code != 404 {
		t.Fatalf("unused image: %d %s", rec.Code, rec.Body)
	}
	if rec := post(e.admin, remoteID, `{"imageRef":"NOT A REF"}`); rec.Code != 400 {
		t.Fatalf("bad ref: %d %s", rec.Code, rec.Body)
	}
	// Users: 404 without access to the host.
	if rec := post(e.bob, remoteID, `{"imageRef":"ghcr.io/o/a:1"}`); !isUnknownHost(rec) {
		t.Fatalf("bob: %d", rec.Code)
	}
}
