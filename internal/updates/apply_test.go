package updates

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// Shared helpers of the update engine tests (prefix b2).

const (
	b2Ref  = "docker.io/library/nginx:1.27"
	b2Auth = "c2VjcmV0LWF1dGgtdmFsdWU=" // never in a job step
)

var (
	b2D1 = "sha256:" + strings.Repeat("1", 64) // the digest the container runs
	b2D2 = "sha256:" + strings.Repeat("2", 64) // the update
	b2D3 = "sha256:" + strings.Repeat("3", 64)
	b2O  = "sha256:" + strings.Repeat("a", 64) // old image ID
	b2N  = "sha256:" + strings.Repeat("b", 64) // new image ID
	b2N3 = "sha256:" + strings.Repeat("c", 64)
)

// b2Registry is a hosts.Registry with fixed hosts.
type b2Registry struct {
	hosts []hosts.Host
	apis  map[string]docker.API
}

func (r *b2Registry) List(context.Context) []hosts.Host { return append([]hosts.Host(nil), r.hosts...) }

func (r *b2Registry) Get(_ context.Context, id string) (hosts.Host, docker.API, error) {
	for _, h := range r.hosts {
		if h.ID == id {
			return h, r.apis[id], nil
		}
	}
	return hosts.Host{}, nil, hosts.ErrUnknownHost
}

type b2Ignore struct {
	host, ref, digest string
	by                int64
}

// b2Env is a store, a fake engine on host "local", jobs and an updater.
type b2Env struct {
	t      *testing.T
	ctx    context.Context
	fake   *dockertest.FakeAPI
	st     *store.Store
	reg    *b2Registry
	jobs   *Jobs
	u      *Updater
	set    settings.Server
	userID int64

	mu      sync.Mutex
	now     time.Time
	ignores []b2Ignore
	results map[string]Check // "ref imageID" → check
}

func b2NewEnv(t *testing.T) *b2Env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &b2Env{t: t, ctx: context.Background(), st: st, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
		results: map[string]Check{}}
	user, err := st.CreateUser(e.ctx, "admin", "x", true)
	if err != nil {
		t.Fatal(err)
	}
	e.userID = user.ID
	e.fake = &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}}
	e.reg = &b2Registry{
		hosts: []hosts.Host{{ID: hosts.LocalID, Name: "local", Kind: hosts.KindLocal, Status: hosts.Online}},
		apis:  map[string]docker.API{hosts.LocalID: e.fake},
	}
	e.set = settings.Defaults()
	e.set.UpdatesHealthSeconds = 5
	e.set.UpdatesStableSeconds = 0
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.jobs = NewJobs(JobsConfig{Store: st, Logger: logger, Now: e.clock})
	e.u = NewUpdater(UpdaterConfig{
		Store: st, Hosts: e.reg, Jobs: e.jobs, Logger: logger, Now: e.clock,
		Settings:   func() settings.Server { e.mu.Lock(); defer e.mu.Unlock(); return e.set },
		HealthPoll: 2 * time.Millisecond,
		Ignore: func(_ context.Context, host, ref, digest string, by int64) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.ignores = append(e.ignores, b2Ignore{host, ref, digest, by})
			return nil
		},
	})
	e.u.results = func(hostID, ref, imageID string) (Check, bool) {
		e.mu.Lock()
		defer e.mu.Unlock()
		c, ok := e.results[ref+" "+imageID]
		return c, ok
	}
	e.fake.Distribution = map[string]dockertest.DistributionResult{}
	e.fake.RegistryImages = map[string]dockertest.Image{}
	e.fake.Behaviors = map[string]dockertest.Behavior{}
	return e
}

func (e *b2Env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *b2Env) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func (e *b2Env) settings(fn func(*settings.Server)) {
	e.mu.Lock()
	fn(&e.set)
	e.mu.Unlock()
}

// result scripts the checker's result for (ref, image ID).
func (e *b2Env) result(ref, imageID string, status Status, remote string) {
	e.mu.Lock()
	e.results[ref+" "+imageID] = Check{HostID: hosts.LocalID, ImageRef: ref, ImageID: imageID, Status: status, RemoteDigest: remote}
	e.mu.Unlock()
}

// image adds an image with a tag and a repo digest (familiar forms).
func (e *b2Env) image(id, tag, repoDigest string) {
	img := dockertest.Image{ID: id}
	if tag != "" {
		img.RepoTags = []string{tag}
	}
	if repoDigest != "" {
		img.RepoDigests = []string{repoDigest}
	}
	e.fake.AddImage(img)
}

// container adds a container created from ref (with a stored request).
func (e *b2Env) container(name, ref, imageID, state string, labels map[string]string) string {
	return e.fake.AddContainer(dockertest.Container{
		Name: name, Image: ref, ImageID: imageID, State: state, Labels: labels,
		Req: docker.CreateRequest{Config: &container.Config{Image: ref, Labels: labels}, Host: &container.HostConfig{}},
	})
}

// nginx sets up container "web" from nginx:1.27 (old image b2O, digest
// b2D1) and the registry offering b2D2 → b2N.
func (e *b2Env) nginx(state string, labels map[string]string) string {
	e.image(b2O, "nginx:1.27", "nginx@"+b2D1)
	e.fake.Distribution["nginx:1.27"] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: b2D2}}
	e.fake.RegistryImages[b2D2] = dockertest.Image{ID: b2N}
	e.result(b2Ref, b2O, StatusAvailable, b2D2) // Docker Hub: confirmed by the check only
	return e.container("web", "nginx:1.27", b2O, state, labels)
}

func (e *b2Env) start(kind JobKind, target string) *JobHandle {
	e.t.Helper()
	j, err := e.jobs.Start(e.ctx, kind, hosts.LocalID, target, e.userID)
	if err != nil {
		e.t.Fatal(err)
	}
	return j
}

func (e *b2Env) containerReq(ref, digest string) ContainerRequest {
	return ContainerRequest{HostID: hosts.LocalID, Container: ref, Digest: digest,
		RegistryAuth: func(context.Context, string) (string, error) { return b2Auth, nil }}
}

// updateWeb runs a container update of "web" to digest.
func (e *b2Env) updateWeb(digest string) (Job, error) {
	j := e.start(JobContainer, "web")
	err := e.u.UpdateContainer(e.ctx, j, e.containerReq("web", digest))
	return j.Snapshot(), err
}

// tagOf is the image ID a tag points to ("" when none).
func (e *b2Env) tagOf(tag string) string {
	img, ok := e.fake.ImageByRef(tag)
	if !ok {
		return ""
	}
	for _, t := range img.RepoTags {
		if t == tag {
			return img.ID
		}
	}
	return ""
}

func (e *b2Env) mustContainer(name string) dockertest.Container {
	e.t.Helper()
	c, ok := e.fake.Container(name)
	if !ok {
		e.t.Fatalf("container %s missing", name)
	}
	return c
}

// noLeftovers fails when a "-bs-old-" container is left.
func (e *b2Env) noLeftovers() {
	e.t.Helper()
	for _, id := range e.fake.ContainerIDs() {
		if c, _ := e.fake.Container(id); strings.Contains(c.Name, "-bs-old-") {
			e.t.Fatalf("left over %s", c.Name)
		}
	}
}

// stepsText joins a job's steps.
func b2Steps(j Job) string {
	var b strings.Builder
	for _, s := range j.Steps {
		b.WriteString(s.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// b2Index returns the index of the first recorded call with prefix at or
// after from, or -1.
func b2Index(calls []string, from int, prefix string) int {
	for i := from; i < len(calls); i++ {
		if strings.HasPrefix(calls[i], prefix) {
			return i
		}
	}
	return -1
}

// b2Stack creates managed stack "blog" with the given services (service →
// image reference) and adds a running container per service.
func (e *b2Env) stack(services map[string][2]string) map[string]string {
	e.t.Helper()
	if _, err := e.st.CreateStack(e.ctx, store.StackRow{HostID: hosts.LocalID, Name: "blog", Compose: "services: {}\n",
		SourceKind: "editor", CreatedAt: e.clock(), UpdatedAt: e.clock()}, nil); err != nil {
		e.t.Fatal(err)
	}
	ids := map[string]string{}
	for svc, ri := range services {
		labels := map[string]string{stacks.LabelProject: "blog", stacks.LabelService: svc, "com.docker.compose.image": ri[1]}
		ids[svc] = e.container("blog-"+svc+"-1", ri[0], ri[1], "running", labels)
	}
	return ids
}
