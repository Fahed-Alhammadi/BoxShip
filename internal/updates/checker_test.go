package updates

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates/hubtest"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// b1StallAPI never answers DistributionInspect for refs containing
// "/stall" (an agent that keeps every run from finishing).
type b1StallAPI struct{ *dockertest.FakeAPI }

func (a b1StallAPI) DistributionInspect(ctx context.Context, ref string, o docker.PullOptions) (docker.DistributionInfo, error) {
	if strings.Contains(ref, "/stall") {
		<-ctx.Done()
		return docker.DistributionInfo{}, ctx.Err()
	}
	return a.FakeAPI.DistributionInspect(ctx, ref, o)
}

// TestCheckerIncompleteRunsStayBounded: an agent that lists new images on
// every run and stalls each run cannot grow the stored or in-memory
// results; images still listed keep their last result.
func TestCheckerIncompleteRunsStayBounded(t *testing.T) {
	e := newB1Env(t)
	e.c.maxContainers = 20
	e.c.runDeadline = 300 * time.Millisecond
	ctx := context.Background()
	id := func(run, i int) string { return fmt.Sprintf("sha256:%08x%056x", run, i) }
	for run := range 6 {
		f := &dockertest.FakeAPI{Distribution: map[string]dockertest.DistributionResult{}}
		b1Run(f, "stall", "ghcr.io/o/stall:1", b1D('9'), "ghcr.io/o/stall@"+b1D('9'))
		for i := 1; i < 20; i++ {
			ref := fmt.Sprintf("ghcr.io/o/r%d:1", i)
			b1Run(f, fmt.Sprintf("c%d", i), ref, id(run, i), fmt.Sprintf("ghcr.io/o/r%d@%s", i, id(run, i)))
			f.Distribution[ref] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: id(run, i)}}
		}
		e.reg.setAPI(b1Agent, b1StallAPI{f})
		e.clock.add(time.Hour)
		_ = e.c.CheckHost(ctx, b1Agent)
		stored, err := e.st.Checks(ctx, b1Agent)
		if err != nil {
			t.Fatal(err)
		}
		if len(stored) > e.c.maxContainers || len(e.c.Checks(b1Agent)) != len(stored) {
			t.Fatalf("run %d: %d stored, %d in memory", run, len(stored), len(e.c.Checks(b1Agent)))
		}
		for _, r := range stored {
			if r.ImageID != b1D('9') && !strings.HasPrefix(r.ImageID, id(run, 0)[:15]) {
				t.Fatalf("run %d: a row of an earlier run is kept: %+v", run, r)
			}
		}
	}
}

// TestCheckerHubBackoffScope: a rate limit after a Check now request backs
// off only that host's Hub questions; after a scheduled run's request, all
// of them. Check now runs ask Hub fewer questions per host.
func TestCheckerHubBackoffScope(t *testing.T) {
	e := newB1Env(t)
	ctx := context.Background()
	e.hub.SetManifest("library/nginx", "1", hubtest.Manifest{Status: 429})
	b1Run(e.local, "web", "nginx:1", b1D('1'), "nginx@"+b1D('a'))
	b1Run(e.agent, "web", "nginx:1", b1D('1'), "nginx@"+b1D('a'))
	if err := e.c.CheckHost(ctx, b1Agent); err != nil {
		t.Fatal(err)
	}
	heads := e.manifestHeads("library/nginx")
	if err := e.c.CheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if e.manifestHeads("library/nginx") == heads {
		t.Fatal("the agent's check-now rate limit paused the local host's Hub checks")
	}
	// A scheduled run's rate limit pauses every host.
	e.clock.add(31 * time.Minute)
	e.c.runHosts(ctx, []string{hosts.LocalID}, true)
	e.clock.add(2 * time.Minute)
	heads = e.manifestHeads("library/nginx")
	if err := e.c.CheckHost(ctx, b1Agent); err != nil {
		t.Fatal(err)
	}
	if e.manifestHeads("library/nginx") != heads {
		t.Fatal("hub asked during a global backoff")
	}
	if c := e.result(t, b1Agent, "nginx:1", b1D('1')); !strings.Contains(c.Reason, "rate limited by Docker Hub") {
		t.Fatalf("%+v", c)
	}

	// Check now: at most maxHubNow new Hub questions per host.
	e2 := newB1Env(t)
	e2.c.maxHubNow = 1
	e2.hub.SetManifest("library/a", "1", hubtest.Manifest{ManifestDigest: b1D('a')})
	e2.hub.SetManifest("library/b", "1", hubtest.Manifest{ManifestDigest: b1D('b')})
	b1Run(e2.agent, "a", "a:1", b1D('1'), "a@"+b1D('a'))
	b1Run(e2.agent, "b", "b:1", b1D('2'), "b@"+b1D('b'))
	if err := e2.c.CheckHost(ctx, b1Agent); err != nil {
		t.Fatal(err)
	}
	capped := 0
	for _, c := range e2.c.Checks(b1Agent) {
		if strings.Contains(c.Reason, "more than 1 Docker Hub images") {
			capped++
		}
	}
	if capped != 1 {
		t.Fatalf("check now cap: %+v", e2.c.Checks(b1Agent))
	}
	e2.c.runHosts(ctx, []string{b1Agent}, true)
	for _, c := range e2.c.Checks(b1Agent) {
		if c.Status != StatusCurrent {
			t.Fatalf("scheduled run capped: %+v", c)
		}
	}
}

// TestCheckerHubAliasWithPort: Docker Hub names with :443 are asked with
// HEAD from the server, never through the engine.
func TestCheckerHubAliasWithPort(t *testing.T) {
	e := newB1Env(t)
	e.hub.SetManifest("library/nginx", "1", hubtest.Manifest{IndexDigest: b1D('b')})
	for i, ref := range []string{"registry-1.docker.io:443/library/nginx:1", "index.docker.io:443/library/nginx:1"} {
		id := b1D(byte('1' + i))
		repo, _, _ := strings.Cut(ref, ":1")
		b1Run(e.local, fmt.Sprintf("c%d", i), ref, id, repo+"@"+b1D('a'))
	}
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if n := len(e.local.DistributionCalls()); n != 0 {
		t.Fatalf("%d engine calls for Docker Hub images", n)
	}
	for i, ref := range []string{"registry-1.docker.io:443/library/nginx:1", "index.docker.io:443/library/nginx:1"} {
		if c := e.result(t, hosts.LocalID, ref, b1D(byte('1'+i))); c.Source != SourceHub || c.Status != StatusAvailable {
			t.Fatalf("%s: %+v", ref, c)
		}
	}
}

// TestResultKeyAndStoreIgnore: Result is keyed by validate.UpdateRef's
// normalised form and the full image ID; an ignore written to the store
// directly (the update engine after a manual rollback) applies at once.
func TestResultKeyAndStoreIgnore(t *testing.T) {
	e := newB1Env(t)
	ctx := context.Background()
	b1Run(e.local, "app", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	e.local.Distribution = map[string]dockertest.DistributionResult{"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('b')}}}
	if err := e.c.CheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"ghcr.io/o/a:1", "nginx", "Registry.Example:5000/team/app", "library/nginx:1.27", "index.docker.io/o/a:2"} {
		named, err := validate.UpdateRef(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := NormalizeRef(in); got != named.String() {
			t.Fatalf("NormalizeRef(%q) = %q, UpdateRef %q", in, got, named.String())
		}
	}
	named, _ := validate.UpdateRef("ghcr.io/o/a:1")
	c, ok := e.c.Result(hosts.LocalID, named.String(), b1D('1'))
	if !ok || c.ImageRef != named.String() || c.Status != StatusAvailable {
		t.Fatalf("by UpdateRef form: %+v %t", c, ok)
	}
	if _, ok := e.c.Result(hosts.LocalID, named.String(), b1D('1')[:19]); ok {
		t.Fatal("a short image ID matched")
	}
	if err := e.st.Ignore(ctx, hosts.LocalID, named.String(), b1D('b'), 0); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.c.Result(hosts.LocalID, named.String(), b1D('1')); c.Status != StatusIgnored {
		t.Fatalf("store ignore not applied: %+v", c)
	}
}

const b1Agent = "aaaaaaaaaaaa"

// b1Registry is a host registry with switchable status.
type b1Registry struct {
	mu     sync.Mutex
	hosts  []hosts.Host
	apis   map[string]docker.API
	status map[string]hosts.Status
}

func (r *b1Registry) List(context.Context) []hosts.Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := slices.Clone(r.hosts)
	for i := range out {
		if s, ok := r.status[out[i].ID]; ok {
			out[i].Status = s
		}
	}
	return out
}

func (r *b1Registry) Get(ctx context.Context, id string) (hosts.Host, docker.API, error) {
	for _, h := range r.List(ctx) {
		if h.ID == id {
			r.mu.Lock()
			defer r.mu.Unlock()
			return h, r.apis[id], nil
		}
	}
	return hosts.Host{}, nil, hosts.ErrUnknownHost
}

func (r *b1Registry) set(id string, s hosts.Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status[id] = s
}

func (r *b1Registry) setAPI(id string, api docker.API) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.apis[id] = api
}

type b1Clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *b1Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *b1Clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type b1LoginCall struct{ registry, hostID string }

// b1Logins is a LoginsFunc: logins by registry; unshared ones are only
// for the local host, like server.CheckerLogins.
type b1Logins struct {
	mu       sync.Mutex
	logins   map[string]stacks.Auth
	unshared map[string]bool
	calls    []b1LoginCall
}

func (l *b1Logins) fn(_ context.Context, registry, hostID string) (*stacks.Auth, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, b1LoginCall{registry, hostID})
	a, ok := l.logins[registry]
	if !ok {
		return nil, nil
	}
	if l.unshared[registry] && hostID != hosts.LocalID {
		return nil, ErrSharedLoginNeeded
	}
	return &a, nil
}

func (l *b1Logins) seen() []b1LoginCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.calls)
}

type b1Env struct {
	st     *store.Store
	reg    *b1Registry
	local  *dockertest.FakeAPI
	agent  *dockertest.FakeAPI
	hub    *hubtest.Hub
	c      *Checker
	clock  *b1Clock
	logins *b1Logins

	smu sync.Mutex
	set settings.Server
}

func (e *b1Env) settings() settings.Server {
	e.smu.Lock()
	defer e.smu.Unlock()
	return e.set
}

func (e *b1Env) setSettings(f func(*settings.Server)) {
	e.smu.Lock()
	defer e.smu.Unlock()
	f(&e.set)
}

func newB1Env(t *testing.T) *b1Env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.CreateHost(context.Background(), b1Agent, "nas"); err != nil {
		t.Fatal(err)
	}
	e := &b1Env{
		st: st, local: &dockertest.FakeAPI{}, agent: &dockertest.FakeAPI{}, hub: hubtest.New(t),
		clock:  &b1Clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		logins: &b1Logins{logins: map[string]stacks.Auth{}, unshared: map[string]bool{}},
		set:    settings.Defaults(),
	}
	e.reg = &b1Registry{
		hosts: []hosts.Host{
			{ID: hosts.LocalID, Name: "local", Kind: hosts.KindLocal, Status: hosts.Online},
			{ID: b1Agent, Name: "nas", Kind: hosts.KindAgent, Status: hosts.Online},
		},
		apis:   map[string]docker.API{hosts.LocalID: e.local, b1Agent: e.agent},
		status: map[string]hosts.Status{},
	}
	hub := newHub(HubConfig{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, e.hub.URL(), e.hub.Realm(), e.hub.Client().Transport)
	e.c = New(Config{
		Store: st, Hosts: e.reg, Hub: hub, Logins: e.logins.fn, Settings: e.settings,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: e.clock.Now,
	})
	return e
}

// b1Run adds an image and a running container of it on f.
func b1Run(f *dockertest.FakeAPI, name, ref, imageID string, digests ...string) {
	if _, ok := f.ImageByRef(imageID); !ok {
		f.AddImage(dockertest.Image{ID: imageID, RepoTags: []string{ref}, RepoDigests: digests})
	}
	f.AddContainer(dockertest.Container{Name: name, Image: ref, ImageID: imageID})
}

// checkAll checks every online host and waits for the end.
func (e *b1Env) checkAll(ctx context.Context) error {
	if err := e.c.StartCheckAll(ctx); err != nil {
		return err
	}
	e.c.wg.Wait()
	return nil
}

// manifestHeads counts the HEADs the fake Hub got for repo.
func (e *b1Env) manifestHeads(repo string) int {
	n := 0
	for _, r := range e.hub.Requests() {
		if r.Method == "HEAD" && strings.HasPrefix(r.Path, "/v2/"+repo+"/manifests/") {
			n++
		}
	}
	return n
}

func distRefs(f *dockertest.FakeAPI) []string {
	var out []string
	for _, c := range f.DistributionCalls() {
		out = append(out, c.Ref)
	}
	return out
}

func (e *b1Env) result(t *testing.T, hostID, ref, imageID string) Check {
	t.Helper()
	c, ok := e.c.Result(hostID, ref, imageID)
	if !ok {
		t.Fatalf("no result for %s %s %s; have %+v", hostID, ref, imageID, e.c.Checks(hostID))
	}
	return c
}

func TestCheckerGroupsAndDedupesHub(t *testing.T) {
	e := newB1Env(t)
	e.hub.SetManifest("library/nginx", "1.27", hubtest.Manifest{IndexDigest: b1D('a')})
	for _, n := range []string{"web1", "web2", "web3"} {
		b1Run(e.local, n, "nginx:1.27", b1D('1'), "nginx@"+b1D('a'))
	}
	b1Run(e.agent, "proxy", "docker.io/library/nginx:1.27", b1D('1'), "nginx@"+b1D('a'))
	if err := e.checkAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	// One question to Hub for four containers on two hosts: an anonymous
	// HEAD (401), the token, the HEAD with it.
	if n := e.manifestHeads("library/nginx"); n != 2 || e.hub.TokenRequests() != 1 {
		t.Fatalf("hub HEADs %d, tokens %d", n, e.hub.TokenRequests())
	}
	if m := e.hub.Methods(); !slices.Equal(m, []string{"HEAD"}) {
		t.Fatalf("hub methods %v", m)
	}
	if len(e.local.DistributionCalls())+len(e.agent.DistributionCalls()) != 0 {
		t.Fatal("an engine was asked about a Docker Hub image")
	}
	for _, h := range []string{hosts.LocalID, b1Agent} {
		c := e.result(t, h, "nginx:1.27", b1D('1'))
		if c.Status != StatusCurrent || c.Source != SourceHub || c.RemoteDigest != b1D('a') || c.LocalDigest != b1D('a') ||
			c.ImageRef != "docker.io/library/nginx:1.27" || c.HostID != h {
			t.Fatalf("%s: %+v", h, c)
		}
	}
	sum := e.c.Summary([]string{hosts.LocalID, b1Agent})
	if sum[0].LastRun == nil || sum[0].Running || sum[1].LastRun == nil {
		t.Fatalf("summary %+v", sum)
	}
}

func TestCheckerHubThroughEngineSwitch(t *testing.T) {
	e := newB1Env(t)
	e.setSettings(func(s *settings.Server) { s.UpdatesHubThroughEngine = true })
	b1Run(e.local, "web", "nginx:1", b1D('1'), "nginx@"+b1D('a'))
	e.local.Distribution = map[string]dockertest.DistributionResult{"nginx:1": {Info: docker.DistributionInfo{Digest: b1D('b')}}}
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if got := distRefs(e.local); !slices.Equal(got, []string{"docker.io/library/nginx:1"}) {
		t.Fatalf("engine calls %v", got)
	}
	if len(e.hub.Requests()) != 0 {
		t.Fatal("hub asked with the switch on")
	}
	c := e.result(t, hosts.LocalID, "nginx:1", b1D('1'))
	if c.Status != StatusAvailable || c.Source != SourceEngine || c.RemoteDigest != b1D('b') {
		t.Fatalf("%+v", c)
	}
}

func TestCheckerLoginsScoped(t *testing.T) {
	e := newB1Env(t)
	e.logins.logins["ghcr.io"] = stacks.Auth{Username: "u", Password: "p"}
	e.logins.logins["docker.io"] = stacks.Auth{Username: "hubuser", Password: "hubpass"}
	e.logins.logins["quay.io"] = stacks.Auth{Username: "q", Password: "qp"}
	e.logins.unshared["quay.io"] = true
	e.logins.unshared["docker.io"] = true
	e.hub.AddUser("hubuser", "hubpass")
	e.hub.SetManifest("o/private", "1", hubtest.Manifest{ManifestDigest: b1D('a'), Private: true})
	// The local host runs ghcr and a private Hub image; the agent runs a
	// quay image (unshared login) and the private Hub image.
	b1Run(e.local, "app", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('c'))
	b1Run(e.local, "priv", "o/private:1", b1D('2'), "o/private@"+b1D('a'))
	b1Run(e.agent, "q", "quay.io/o/q:1", b1D('3'), "quay.io/o/q@"+b1D('d'))
	b1Run(e.agent, "priv", "o/private:1", b1D('2'), "o/private@"+b1D('a'))
	e.local.Distribution = map[string]dockertest.DistributionResult{"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('c')}}}
	e.agent.Distribution = map[string]dockertest.DistributionResult{"quay.io/o/q:1": {Err: docker.ErrUnauthorized}}
	// The agent also runs a private Hub image the local host does not use.
	e.hub.SetManifest("o/secret", "1", hubtest.Manifest{ManifestDigest: b1D('e'), Private: true})
	b1Run(e.agent, "sec", "o/secret:1", b1D('4'), "o/secret@"+b1D('e'))
	// Local first, so its private Hub check is known when the agent's runs.
	for _, h := range []string{hosts.LocalID, b1Agent} {
		if err := e.c.CheckHost(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
	// ghcr login only to the local engine; nothing to the agent but its
	// own (anonymous) quay check.
	if calls := e.local.DistributionCalls(); len(calls) != 1 || !calls[0].Auth || calls[0].Ref != "ghcr.io/o/a:1" {
		t.Fatalf("local calls %+v", calls)
	}
	if calls := e.agent.DistributionCalls(); len(calls) != 1 || calls[0].Auth || calls[0].Ref != "quay.io/o/q:1" {
		t.Fatalf("agent calls %+v", calls)
	}
	for _, c := range e.logins.seen() {
		switch c {
		case b1LoginCall{"ghcr.io", hosts.LocalID}, b1LoginCall{"docker.io", hosts.LocalID}, b1LoginCall{"quay.io", b1Agent},
			b1LoginCall{"docker.io", b1Agent}:
		default:
			t.Fatalf("unexpected login lookup %+v", c)
		}
	}
	// The unshared Hub login answers only for the local host. Agent hosts
	// are asked anonymously, also for a private repository the local host
	// uses: the admin's unshared login is no oracle for agent hosts.
	if c := e.result(t, hosts.LocalID, "o/private:1", b1D('2')); c.Status != StatusCurrent {
		t.Fatalf("local private hub: %+v", c)
	}
	for _, ref := range []struct{ ref, id string }{{"o/private:1", b1D('2')}, {"o/secret:1", b1D('4')}} {
		if c := e.result(t, b1Agent, ref.ref, ref.id); c.Status != StatusError || !strings.Contains(c.Reason, "not shared") {
			t.Fatalf("agent private hub %s: %+v", ref.ref, c)
		}
	}
	basic := 0
	for _, r := range e.hub.Requests() {
		if r.Auth == "basic" {
			basic++
		}
	}
	if basic != 1 {
		t.Fatalf("%d signed-in token requests, want 1 (o/private only)", basic)
	}
	q := e.result(t, b1Agent, "quay.io/o/q:1", b1D('3'))
	if q.Status != StatusError || !strings.Contains(q.Reason, "not shared") {
		t.Fatalf("quay: %+v", q)
	}
	if c := e.result(t, hosts.LocalID, "ghcr.io/o/a:1", b1D('1')); c.Status != StatusCurrent || c.Source != SourceEngine {
		t.Fatalf("ghcr: %+v", c)
	}
}

func TestCheckerStatuses(t *testing.T) {
	e := newB1Env(t)
	f := e.local
	e.hub.SetManifest("library/nginx", "1", hubtest.Manifest{IndexDigest: b1D('b')})
	e.hub.SetManifest("library/redis", "7", hubtest.Manifest{IndexDigest: b1D('c')})
	e.hub.SetManifest("library/gone", "1", hubtest.Manifest{Status: 404})
	// available: nginx runs the image with digest a, Hub has b.
	b1Run(f, "web", "nginx:1", b1D('1'), "nginx@"+b1D('a'))
	// pulled: redis runs image 2 (digest x), the tag already points to image 3 (digest c).
	f.AddImage(dockertest.Image{ID: b1D('2'), RepoDigests: []string{"redis@" + b1D('9')}})
	f.AddImage(dockertest.Image{ID: b1D('3'), RepoTags: []string{"redis:7"}, RepoDigests: []string{"redis@" + b1D('c')}})
	f.AddContainer(dockertest.Container{Name: "cache", Image: "redis:7", ImageID: b1D('2')})
	// not checkable: pinned, built locally, started from an image ID.
	b1Run(f, "pinned", "nginx@"+b1D('a'), b1D('1'), "nginx@"+b1D('a'))
	b1Run(f, "built", "myapp:dev", b1D('4'))
	f.AddContainer(dockertest.Container{Name: "byid", Image: b1D('4'), ImageID: b1D('4')})
	// error: the tag is gone.
	b1Run(f, "old", "gone:1", b1D('5'), "gone@"+b1D('e'))
	// stopped standalone containers are not checked; stopped stack ones are.
	f.AddContainer(dockertest.Container{Name: "stopped", Image: "nginx:1", ImageID: b1D('1'), State: "exited"})
	if _, err := e.st.CreateStack(context.Background(), store.StackRow{HostID: hosts.LocalID, Name: "blog", Compose: "services: {}", SourceKind: "editor"},
		func(int64) ([]byte, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	f.AddContainer(dockertest.Container{Name: "blog-db-1", Image: "postgres:16", ImageID: b1D('6'), State: "exited",
		Labels: map[string]string{stacks.LabelProject: "blog", stacks.LabelService: "db"}})
	f.AddImage(dockertest.Image{ID: b1D('6'), RepoTags: []string{"postgres:16"}, RepoDigests: []string{"postgres@" + b1D('f')}})
	e.hub.SetManifest("library/postgres", "16", hubtest.Manifest{IndexDigest: b1D('f')})

	var got []Check
	e.c.OnResult(func(hostID string, checks []Check) {
		if hostID == hosts.LocalID {
			got = checks
		}
	})
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		id     string
		status Status
		reason string
	}{
		"nginx:1":           {b1D('1'), StatusAvailable, ""},
		"redis:7":           {b1D('2'), StatusPulled, ""},
		"nginx@" + b1D('a'): {b1D('1'), StatusNotCheckable, ReasonPinned},
		"myapp:dev":         {b1D('4'), StatusNotCheckable, ReasonLocal},
		b1D('4'):            {b1D('4'), StatusNotCheckable, ReasonImageID},
		"gone:1":            {b1D('5'), StatusError, "does not exist"},
		"postgres:16":       {b1D('6'), StatusCurrent, ""},
	}
	for ref, w := range want {
		c := e.result(t, hosts.LocalID, ref, w.id)
		if c.Status != w.status || !strings.Contains(c.Reason, w.reason) {
			t.Errorf("%s: %+v, want %s %q", ref, c, w.status, w.reason)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("OnResult got %d checks, want %d", len(got), len(want))
	}
	if c := e.result(t, hosts.LocalID, "nginx:1", b1D('1')); c.RemoteDigest != b1D('b') || c.LocalDigest != b1D('a') {
		t.Fatalf("available digests %+v", c)
	}
	sum := e.c.Summary([]string{hosts.LocalID})[0]
	// Containers, not images: web (available) + cache (pulled); pinned,
	// built and byid; old.
	if sum.Available != 2 || sum.NotCheckable != 3 || sum.Errors != 1 || sum.Stacks != 0 {
		t.Fatalf("summary %+v", sum)
	}

	// Ignoring the available digest hides it, everywhere, at once.
	if err := e.c.Ignore(context.Background(), hosts.LocalID, "nginx:1", b1D('b'), 0); err != nil {
		t.Fatal(err)
	}
	if c := e.result(t, hosts.LocalID, "nginx:1", b1D('1')); c.Status != StatusIgnored {
		t.Fatalf("ignored: %+v", c)
	}
	if s := e.c.Summary([]string{hosts.LocalID})[0]; s.Available != 1 {
		t.Fatalf("summary after ignore %+v", s)
	}
	// It stays ignored across a check (the store keeps it) until a newer digest.
	e.clock.add(2 * time.Minute)
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if c := e.result(t, hosts.LocalID, "nginx:1", b1D('1')); c.Status != StatusIgnored {
		t.Fatalf("ignored after a check: %+v", c)
	}
	e.hub.SetManifest("library/nginx", "1", hubtest.Manifest{IndexDigest: b1D('d')})
	e.clock.add(2 * time.Minute)
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if c := e.result(t, hosts.LocalID, "nginx:1", b1D('1')); c.Status != StatusAvailable || c.RemoteDigest != b1D('d') {
		t.Fatalf("newer digest: %+v", c)
	}
	if err := e.c.Unignore(context.Background(), hosts.LocalID, "nginx:1", b1D('b')); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Unignore(context.Background(), hosts.LocalID, "nginx:1", b1D('b')); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second unignore: %v", err)
	}
	if err := e.c.Ignore(context.Background(), hosts.LocalID, "other:1", b1D('b'), 0); !errors.Is(err, ErrUnknownRef) {
		t.Fatalf("unknown ref: %v", err)
	}
}

func TestCheckerRateLimitBackoff(t *testing.T) {
	e := newB1Env(t)
	b1Run(e.local, "a", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	b1Run(e.local, "b", "ghcr.io/o/b:1", b1D('2'), "ghcr.io/o/b@"+b1D('b'))
	b1Run(e.local, "q", "quay.io/o/q:1", b1D('3'), "quay.io/o/q@"+b1D('c'))
	b1Run(e.agent, "a", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	e.local.Distribution = map[string]dockertest.DistributionResult{
		"ghcr.io/o/a:1": {Err: docker.ErrRateLimited},
		"ghcr.io/o/b:1": {Err: docker.ErrRateLimited},
		"quay.io/o/q:1": {Info: docker.DistributionInfo{Digest: b1D('c')}},
	}
	e.agent.Distribution = map[string]dockertest.DistributionResult{"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('a')}}}
	// Checked one at a time so the order is fixed.
	e.c.slots = make(chan struct{}, 1)
	e.c.enginePerHost = 1
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	ghcr := 0
	for _, r := range distRefs(e.local) {
		if strings.HasPrefix(r, "ghcr.io/") {
			ghcr++
		}
	}
	if ghcr != 1 {
		t.Fatalf("ghcr asked %d times after a rate limit; calls %v", ghcr, distRefs(e.local))
	}
	if !slices.Contains(distRefs(e.local), "quay.io/o/q:1") {
		t.Fatal("another registry was skipped")
	}
	for _, ref := range []string{"ghcr.io/o/a:1", "ghcr.io/o/b:1"} {
		if c := e.result(t, hosts.LocalID, ref, map[string]string{"ghcr.io/o/a:1": b1D('1'), "ghcr.io/o/b:1": b1D('2')}[ref]); c.Status != StatusError ||
			!strings.Contains(c.Reason, "rate limited by ghcr.io; next try at 2026-12-01T12:30:00Z") {
			t.Fatalf("%s: %+v", ref, c)
		}
	}
	// The agent's own ghcr check is not held back by the local host's
	// rate limit (and an agent's 429 would not hold back the local host).
	if err := e.c.CheckHost(context.Background(), b1Agent); err != nil {
		t.Fatal(err)
	}
	if c := e.result(t, b1Agent, "ghcr.io/o/a:1", b1D('1')); c.Status != StatusCurrent {
		t.Fatalf("agent: %+v", c)
	}
	// The next run before the backoff ends does not ask ghcr.
	e.clock.add(10 * time.Minute)
	n := len(e.local.DistributionCalls())
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if got := distRefs(e.local)[n:]; !slices.Equal(got, []string{"quay.io/o/q:1"}) {
		t.Fatalf("calls during backoff %v", got)
	}
	// After it, ghcr is asked again.
	e.clock.add(25 * time.Minute)
	e.local.Distribution["ghcr.io/o/a:1"] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: b1D('a')}}
	e.local.Distribution["ghcr.io/o/b:1"] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: b1D('b')}}
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if c := e.result(t, hosts.LocalID, "ghcr.io/o/a:1", b1D('1')); c.Status != StatusCurrent {
		t.Fatalf("after backoff: %+v", c)
	}
}

func TestCheckerHubRateLimit(t *testing.T) {
	e := newB1Env(t)
	e.hub.SetManifest("library/nginx", "1", hubtest.Manifest{Status: 429, RetryAfter: "7200"})
	b1Run(e.local, "web", "nginx:1", b1D('1'), "nginx@"+b1D('a'))
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	c := e.result(t, hosts.LocalID, "nginx:1", b1D('1'))
	if c.Status != StatusError || !strings.Contains(c.Reason, "rate limited by Docker Hub; next try at 2026-12-01T14:00:00Z") {
		t.Fatalf("%+v", c)
	}
	heads := e.manifestHeads("library/nginx")
	e.clock.add(time.Hour)
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if e.manifestHeads("library/nginx") != heads {
		t.Fatal("hub asked during its backoff")
	}
}

func TestCheckerErrorKeepsLastGoodAndCompleteRunDeletes(t *testing.T) {
	e := newB1Env(t)
	b1Run(e.local, "a", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	b1Run(e.local, "b", "ghcr.io/o/b:1", b1D('2'), "ghcr.io/o/b@"+b1D('b'))
	e.local.Distribution = map[string]dockertest.DistributionResult{
		"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('c')}},
		"ghcr.io/o/b:1": {Info: docker.DistributionInfo{Digest: b1D('b')}},
	}
	ctx := context.Background()
	if err := e.c.CheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	first := e.clock.Now()
	e.local.Distribution["ghcr.io/o/a:1"] = dockertest.DistributionResult{Err: errors.New("registry exploded")}
	e.clock.add(time.Hour)
	if err := e.c.CheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	c := e.result(t, hosts.LocalID, "ghcr.io/o/a:1", b1D('1'))
	if c.Status != StatusError || c.RemoteDigest != b1D('c') || c.LastOKAt == nil || !c.LastOKAt.Equal(first) ||
		!strings.Contains(c.Reason, "registry exploded") {
		t.Fatalf("error row %+v", c)
	}
	// Container b is removed: a complete run deletes its row.
	if err := e.local.RemoveContainer(ctx, "b", true, false); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Hour)
	if err := e.c.CheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.c.Result(hosts.LocalID, "ghcr.io/o/b:1", b1D('2')); ok {
		t.Fatal("stale row kept after a complete run")
	}
	// A fresh checker (a restart) reads the same results from the store.
	c2 := New(Config{Store: e.st, Hosts: e.reg, Settings: e.settings, Now: e.clock.Now,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if r, ok := c2.Result(hosts.LocalID, "ghcr.io/o/a:1", b1D('1')); !ok || r.Status != StatusError || r.RemoteDigest != b1D('c') {
		t.Fatalf("after restart %+v %t", r, ok)
	}
}

// b1SlowAPI blocks ListContainers until the call's context ends.
type b1SlowAPI struct{ *dockertest.FakeAPI }

func (b1SlowAPI) ListContainers(ctx context.Context, _ bool) ([]docker.ContainerSummary, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestCheckerSlowAndOfflineHostsKeepRows(t *testing.T) {
	e := newB1Env(t)
	b1Run(e.local, "a", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	b1Run(e.agent, "b", "ghcr.io/o/b:1", b1D('2'), "ghcr.io/o/b@"+b1D('b'))
	e.local.Distribution = map[string]dockertest.DistributionResult{"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('a')}}}
	e.agent.Distribution = map[string]dockertest.DistributionResult{"ghcr.io/o/b:1": {Info: docker.DistributionInfo{Digest: b1D('b')}}}
	ctx := context.Background()
	if err := e.checkAll(ctx); err != nil {
		t.Fatal(err)
	}
	// The agent's engine stops answering; the local host is checked anyway.
	e.reg.setAPI(b1Agent, b1SlowAPI{e.agent})
	e.c.callTimeout = 50 * time.Millisecond
	e.local.Distribution["ghcr.io/o/a:1"] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: b1D('c')}}
	e.clock.add(time.Hour)
	done := make(chan error, 1)
	go func() { done <- e.checkAll(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("a slow host stalled the run")
	}
	if c := e.result(t, hosts.LocalID, "ghcr.io/o/a:1", b1D('1')); c.Status != StatusAvailable {
		t.Fatalf("local %+v", c)
	}
	if c := e.result(t, b1Agent, "ghcr.io/o/b:1", b1D('2')); c.Status != StatusCurrent {
		t.Fatalf("slow host's row lost: %+v", c)
	}
	// An offline host keeps its rows and is not checked.
	e.reg.setAPI(b1Agent, e.agent)
	e.reg.set(b1Agent, hosts.Offline)
	n := len(e.agent.DistributionCalls())
	e.clock.add(time.Hour)
	if err := e.checkAll(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.agent.DistributionCalls()) != n {
		t.Fatal("an offline host was asked")
	}
	if _, ok := e.c.Result(b1Agent, "ghcr.io/o/b:1", b1D('2')); !ok {
		t.Fatal("offline host's row lost")
	}
	if err := e.c.CheckHost(ctx, b1Agent); !errors.Is(err, ErrHostOffline) {
		t.Fatalf("check offline host: %v", err)
	}
	// Its updates page shows the containers seen at the last check.
	h, api, _ := e.reg.Get(ctx, b1Agent)
	hu, err := e.c.HostUpdates(ctx, h, api)
	if err != nil || len(hu.Targets) != 1 || len(hu.Targets[0].Containers) != 1 || hu.Targets[0].Containers[0].Name != "b" {
		t.Fatalf("offline host updates %+v %v", hu, err)
	}
}

func TestCheckerCompromisedAgentAnswers(t *testing.T) {
	e := newB1Env(t)
	b1Run(e.local, "a", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	b1Run(e.agent, "a", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	b1Run(e.agent, "b", "ghcr.io/o/b:1", b1D('2'), "ghcr.io/o/b@"+b1D('b'))
	e.local.Distribution = map[string]dockertest.DistributionResult{"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('a')}}}
	// The agent claims a newer digest for a and answers garbage for b.
	e.agent.Distribution = map[string]dockertest.DistributionResult{
		"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('f')}},
		"ghcr.io/o/b:1": {Info: docker.DistributionInfo{Digest: "<script>"}},
	}
	if err := e.checkAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c := e.result(t, hosts.LocalID, "ghcr.io/o/a:1", b1D('1')); c.Status != StatusCurrent {
		t.Fatalf("the agent's answer reached the local host: %+v", c)
	}
	if c := e.result(t, b1Agent, "ghcr.io/o/b:1", b1D('2')); c.Status != StatusError || c.RemoteDigest != "" ||
		!strings.Contains(c.Reason, "no valid digest") {
		t.Fatalf("garbage digest: %+v", c)
	}
}

func TestCheckerLimits(t *testing.T) {
	e := newB1Env(t)
	e.c.maxHub = 1
	e.c.maxContainers = 3
	e.hub.SetManifest("library/a", "1", hubtest.Manifest{ManifestDigest: b1D('a')})
	e.hub.SetManifest("library/b", "1", hubtest.Manifest{ManifestDigest: b1D('b')})
	b1Run(e.agent, "a", "a:1", b1D('1'), "a@"+b1D('a'))
	b1Run(e.agent, "b", "b:1", b1D('2'), "b@"+b1D('b'))
	b1Run(e.agent, "c", "ghcr.io/o/c:1", b1D('3'), "ghcr.io/o/c@"+b1D('c'))
	b1Run(e.agent, "d", "ghcr.io/o/d:1", b1D('4'), "ghcr.io/o/d@"+b1D('d'))
	e.agent.Distribution = map[string]dockertest.DistributionResult{"ghcr.io/o/c:1": {Info: docker.DistributionInfo{Digest: b1D('c')}}}
	e.c.slots = make(chan struct{}, 1)
	if err := e.c.CheckHost(context.Background(), b1Agent); err != nil {
		t.Fatal(err)
	}
	checks := e.c.Checks(b1Agent)
	if len(checks) != 3 {
		t.Fatalf("container cap: %d checks", len(checks))
	}
	hubOK, capped := 0, 0
	for _, c := range checks {
		switch {
		case c.Source == SourceHub && c.Status == StatusCurrent:
			hubOK++
		case strings.Contains(c.Reason, "more than 1 Docker Hub images"):
			capped++
		}
	}
	if hubOK != 1 || capped != 1 {
		t.Fatalf("hub cap: %+v", checks)
	}
}

func TestCheckHostTooSoonAndCheckAll(t *testing.T) {
	e := newB1Env(t)
	ctx := context.Background()
	if err := e.c.CheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	e.clock.add(20 * time.Second)
	err := e.c.CheckHost(ctx, hosts.LocalID)
	var ts *TooSoonError
	if !errors.Is(err, ErrTooSoon) || !errors.As(err, &ts) || ts.RetryAfter != 40*time.Second {
		t.Fatalf("too soon: %v", err)
	}
	if err := e.c.StartCheckHost(ctx, hosts.LocalID); !errors.Is(err, ErrTooSoon) {
		t.Fatalf("start too soon: %v", err)
	}
	// Another host is not limited by it.
	if err := e.c.CheckHost(ctx, b1Agent); err != nil {
		t.Fatal(err)
	}
	e.clock.add(41 * time.Second)
	if err := e.c.StartCheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	e.c.wg.Wait()
	if err := e.c.StartCheckAll(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.c.StartCheckAll(ctx); !errors.Is(err, ErrTooSoon) {
		t.Fatalf("check all too soon: %v", err)
	}
	e.c.wg.Wait()
	if _, _, err := e.reg.Get(ctx, "zzzzzzzzzzzz"); err == nil {
		t.Fatal("registry")
	}
	if err := e.c.CheckHost(ctx, "zzzzzzzzzzzz"); !errors.Is(err, hosts.ErrUnknownHost) {
		t.Fatalf("unknown host: %v", err)
	}
}

func TestCheckerSchedule(t *testing.T) {
	e := newB1Env(t)
	b1Run(e.local, "a", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	e.local.Distribution = map[string]dockertest.DistributionResult{"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('a')}}}
	ctx := context.Background()
	e.c.started = e.clock.Now()
	e.c.jitter = 1
	runs := func() int { return len(e.local.DistributionCalls()) }

	// First run two minutes after the start.
	if w := e.c.step(ctx); w != time.Minute || runs() != 0 {
		t.Fatalf("at start: wait %s runs %d", w, runs())
	}
	if s := e.c.Summary([]string{hosts.LocalID})[0]; s.NextRun == nil || !s.NextRun.Equal(e.clock.Now().Add(2*time.Minute)) {
		t.Fatalf("next run %+v", s.NextRun)
	}
	e.clock.add(2 * time.Minute)
	if w := e.c.step(ctx); w != 0 || runs() != 1 {
		t.Fatalf("first run: wait %s runs %d", w, runs())
	}
	e.c.jitter = 1
	// Then every 6 h.
	e.clock.add(5 * time.Hour)
	if w := e.c.step(ctx); w != time.Minute || runs() != 1 {
		t.Fatalf("before the interval: wait %s runs %d", w, runs())
	}
	// An interval change applies to the next run.
	e.setSettings(func(s *settings.Server) { s.UpdatesCheckHours = 4 })
	if w := e.c.step(ctx); w != 0 || runs() != 2 {
		t.Fatalf("shorter interval: wait %s runs %d", w, runs())
	}
	e.c.jitter = 1
	// Turned off: no runs, no next run, but Check now still works.
	e.setSettings(func(s *settings.Server) { s.UpdatesCheckEnabled = false })
	e.clock.add(10 * time.Hour)
	if w := e.c.step(ctx); w != time.Minute || runs() != 2 {
		t.Fatalf("disabled: wait %s runs %d", w, runs())
	}
	if s := e.c.Summary([]string{hosts.LocalID})[0]; s.NextRun != nil {
		t.Fatalf("disabled next run %v", s.NextRun)
	}
	if err := e.c.CheckHost(ctx, hosts.LocalID); err != nil || runs() != 3 {
		t.Fatalf("check now while disabled: %v runs %d", err, runs())
	}
	// Jitter stays within ±5 %.
	for range 100 {
		if j := newJitter(); j < 0.95 || j > 1.05 {
			t.Fatalf("jitter %f", j)
		}
	}
}

func TestCheckerRunStopsWithContext(t *testing.T) {
	e := newB1Env(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.c.Run(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestCheckRefAndHostUpdates(t *testing.T) {
	e := newB1Env(t)
	ctx := context.Background()
	b1Run(e.local, "web", "ghcr.io/o/a:1", b1D('1'), "ghcr.io/o/a@"+b1D('a'))
	b1Run(e.local, "other", "ghcr.io/o/b:1", b1D('2'), "ghcr.io/o/b@"+b1D('b'))
	e.local.AddContainer(dockertest.Container{Name: "blog-web-1", Image: "ghcr.io/o/a:1", ImageID: b1D('1'),
		Labels: map[string]string{stacks.LabelProject: "blog", stacks.LabelService: "web"}})
	self := e.local.AddContainer(dockertest.Container{Name: "boxship", Image: "ghcr.io/o/b:1", ImageID: b1D('2')})
	e.reg.mu.Lock()
	e.reg.hosts[0].ProtectedContainerIDs = []string{self}
	e.reg.mu.Unlock()
	e.local.Distribution = map[string]dockertest.DistributionResult{
		"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('c')}},
		"ghcr.io/o/b:1": {Info: docker.DistributionInfo{Digest: b1D('b')}},
	}
	if err := e.c.CheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	h, api, _ := e.reg.Get(ctx, hosts.LocalID)
	hu, err := e.c.HostUpdates(ctx, h, api)
	if err != nil {
		t.Fatal(err)
	}
	if len(hu.Targets) != 2 || hu.Summary.Available != 2 || hu.Summary.Stacks != 1 {
		t.Fatalf("host updates %+v", hu)
	}
	a := hu.Targets[0]
	if a.ImageRef != "ghcr.io/o/a:1" || a.Status != StatusAvailable || len(a.Containers) != 2 ||
		a.Containers[0].Name != "blog-web-1" || a.Containers[0].Stack != "blog" || a.Containers[0].Service != "web" ||
		a.Containers[0].Managed || a.Containers[0].State != "running" {
		t.Fatalf("target a %+v", a)
	}
	b := hu.Targets[1]
	prot := 0
	for _, c := range b.Containers {
		if c.Protected {
			prot++
			if c.ID != self {
				t.Fatalf("wrong protected container %+v", c)
			}
		}
	}
	if prot != 1 {
		t.Fatalf("protected %+v", b.Containers)
	}

	// The web container is updated to the new image (what the update
	// engine does): CheckRef refreshes that reference only.
	e.local.AddImage(dockertest.Image{ID: b1D('3'), RepoTags: []string{"ghcr.io/o/a:1"}, RepoDigests: []string{"ghcr.io/o/a@" + b1D('c')}})
	for _, n := range []string{"web", "blog-web-1"} {
		if err := e.local.RemoveContainer(ctx, n, true, false); err != nil {
			t.Fatal(err)
		}
	}
	e.local.AddContainer(dockertest.Container{Name: "web", Image: "ghcr.io/o/a:1", ImageID: b1D('3')})
	nb := len(distRefs(e.local))
	checks, err := e.c.CheckRef(ctx, hosts.LocalID, "ghcr.io/o/a:1")
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || checks[0].ImageID != b1D('3') || checks[0].Status != StatusCurrent {
		t.Fatalf("check ref %+v", checks)
	}
	if got := distRefs(e.local)[nb:]; !slices.Equal(got, []string{"ghcr.io/o/a:1"}) {
		t.Fatalf("check ref asked %v", got)
	}
	if _, ok := e.c.Result(hosts.LocalID, "ghcr.io/o/a:1", b1D('1')); ok {
		t.Fatal("the old image's row is kept")
	}
	if _, ok := e.c.Result(hosts.LocalID, "ghcr.io/o/b:1", b1D('2')); !ok {
		t.Fatal("another ref's row was dropped")
	}
	if s := e.c.Summary([]string{hosts.LocalID})[0]; s.Available != 0 || s.Stacks != 0 {
		t.Fatalf("summary after update %+v", s)
	}
}

func TestCheckerInspectsWhenListShowsImageID(t *testing.T) {
	e := newB1Env(t)
	// The engine lists a container by image ID when its tag moved; the
	// reference comes from the inspect (Config.Image).
	e.local.AddImage(dockertest.Image{ID: b1D('1'), RepoDigests: []string{"ghcr.io/o/a@" + b1D('a')}})
	e.local.AddImage(dockertest.Image{ID: b1D('2'), RepoTags: []string{"ghcr.io/o/a:1"}, RepoDigests: []string{"ghcr.io/o/a@" + b1D('b')}})
	id := e.local.AddContainer(dockertest.Container{Name: "web", Image: "ghcr.io/o/a:1", ImageID: b1D('1')})
	e.local.Containers = []docker.ContainerSummary{}
	e.local.Distribution = map[string]dockertest.DistributionResult{"ghcr.io/o/a:1": {Info: docker.DistributionInfo{Digest: b1D('b')}}}
	api := b1ListByID{e.local}
	e.reg.setAPI(hosts.LocalID, api)
	if err := e.c.CheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if c := e.result(t, hosts.LocalID, "ghcr.io/o/a:1", b1D('1')); c.Status != StatusPulled {
		t.Fatalf("%+v", c)
	}
	if !slices.ContainsFunc(e.local.Recorded(), func(s string) bool { return s == "inspect "+id }) {
		t.Fatal("not inspected")
	}
}

// b1ListByID lists containers with their image ID as the image, like the
// engine does after the tag moved.
type b1ListByID struct{ *dockertest.FakeAPI }

func (a b1ListByID) ListContainers(ctx context.Context, all bool) ([]docker.ContainerSummary, error) {
	list, err := a.FakeAPI.ListContainers(ctx, all)
	for i := range list {
		list[i].Image = list[i].ImageID
	}
	return list, err
}

// TestStartCheckShowsRunningAtOnce: a host's summary says "running" from
// the moment Check now is accepted, before the check itself starts, so a
// page that asks right away keeps watching for the result.
func TestStartCheckShowsRunningAtOnce(t *testing.T) {
	e := newB1Env(t)
	ctx := context.Background()
	for range cap(e.c.slots) { // every check slot is busy: the check waits to start
		e.c.slots <- struct{}{}
	}
	running := func() bool { return e.c.Summary([]string{hosts.LocalID})[0].Running }
	if err := e.c.StartCheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	if !running() {
		t.Fatal("Check now was accepted but the host does not show a running check")
	}
	for range cap(e.c.slots) {
		<-e.c.slots
	}
	e.c.wg.Wait()
	if running() {
		t.Fatal("the check ended but the host still shows it running")
	}
	e.clock.add(2 * time.Minute)
	for range cap(e.c.slots) {
		e.c.slots <- struct{}{}
	}
	if err := e.c.StartCheckAll(ctx); err != nil {
		t.Fatal(err)
	}
	if !running() {
		t.Fatal("Check all was accepted but the host does not show a running check")
	}
	for range cap(e.c.slots) {
		<-e.c.slots
	}
	e.c.wg.Wait()
	if running() {
		t.Fatal("check all ended but the host still shows it running")
	}
}
