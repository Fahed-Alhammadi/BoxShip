package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/stacks/stackstest"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

var (
	b2uD1 = "sha256:" + strings.Repeat("1", 64)
	b2uD2 = "sha256:" + strings.Repeat("2", 64)
	b2uO  = "sha256:" + strings.Repeat("a", 64)
	b2uN  = "sha256:" + strings.Repeat("b", 64)
)

// b2uEnv is the stacks test env with the update engine wired.
type b2uEnv struct {
	*b2sEnv
	jobs    *updates.Jobs
	compose *stackstest.Compose
	deps    Deps

	mu        sync.Mutex
	authUsers []string // the signed-in user seen by each registry login lookup
	onAuth    func()   // called by each lookup: an update or a pull has begun
}

func b2uSettings() settings.Server {
	s := settings.Defaults()
	s.UpdatesHealthSeconds = 5
	s.UpdatesStableSeconds = 0
	// No checker here: Docker Hub digests are confirmed through the fake
	// engine (in production only when the admin switched this on).
	s.UpdatesHubThroughEngine = true
	return s
}

func b2uNewEnv(t *testing.T, selfID string) *b2uEnv {
	t.Helper()
	e := &b2uEnv{}
	e.b2sEnv = b2sNewEnv(t, func(f *dockertest.FakeAPI) {
		f.Distribution = map[string]dockertest.DistributionResult{
			"nginx:1.27": {Info: docker.DistributionInfo{Digest: b2uD2}},
		}
		f.RegistryImages = map[string]dockertest.Image{b2uD2: {ID: b2uN}}
		f.AddImage(dockertest.Image{ID: b2uO, RepoTags: []string{"nginx:1.27"}, RepoDigests: []string{"nginx@" + b2uD1}})
	}, selfID, func(d *Deps) {
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		e.jobs = updates.NewJobs(updates.JobsConfig{Store: d.Store, Logger: logger})
		d.Jobs = e.jobs
		d.Updater = updates.NewUpdater(updates.UpdaterConfig{Store: d.Store, Hosts: d.Hosts, Jobs: e.jobs,
			Settings: b2uSettings, Logger: logger, HealthPoll: 2 * time.Millisecond})
		d.RegistryAuth = func(ctx context.Context, hostID, ref string) (string, error) {
			u, _ := currentUser(ctx)
			e.mu.Lock()
			e.authUsers = append(e.authUsers, u.Username)
			hook := e.onAuth
			e.mu.Unlock()
			if hook != nil {
				hook()
			}
			return "", nil
		}
		e.deps = *d
	})
	e.compose = &stackstest.Compose{API: e.fake}
	e.runner.OnDeploy = e.compose.Deploy
	return e
}

func (e *b2uEnv) addContainer(name string, labels map[string]string) string {
	return e.fake.AddContainer(dockertest.Container{Name: name, Image: "nginx:1.27", ImageID: b2uO, Labels: labels,
		Req: docker.CreateRequest{Config: &container.Config{Image: "nginx:1.27", Labels: labels}, Host: &container.HostConfig{}}})
}

// b2uWant checks an error answer's code and that its message contains msg.
func b2uWant(t *testing.T, rec *httptest.ResponseRecorder, code int, msg string) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != code || !strings.Contains(body.Error, msg) {
		t.Fatalf("%d %s, want %d with %q", rec.Code, rec.Body, code, msg)
	}
}

// b2uWait polls a job until it ends.
func b2uWait(t *testing.T, h http.Handler, s session, id string) updates.Job {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		rec := s.do(h, "GET", "/api/updates/jobs/"+id, "")
		if rec.Code != 200 {
			t.Fatalf("job %s: %d %s", id, rec.Code, rec.Body)
		}
		var j updates.Job
		if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil {
			t.Fatal(err)
		}
		if j.Status.Final() {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s still %s", id, j.Status)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *b2uEnv) session() session { return session{cookie: e.cookie, csrf: e.csrf} }

func b2uJobID(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	if rec.Code != http.StatusAccepted {
		t.Fatalf("code %d: %s", rec.Code, rec.Body)
	}
	var v jobStarted
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.JobID) != 16 {
		t.Fatalf("answer %s", rec.Body)
	}
	return v.JobID
}

func TestB2uContainerUpdateAndRollback(t *testing.T) {
	e := b2uNewEnv(t, "")
	oldID := e.addContainer("web", nil)
	s := e.session()

	id := b2uJobID(t, s.do(e.h, "POST", "/api/hosts/local/containers/web/update", `{"digest":"`+b2uD2+`"}`))
	j := b2uWait(t, e.h, s, id)
	if j.Status != updates.JobDone || j.Kind != updates.JobContainer || j.Target != "web" || j.HostID != "local" {
		t.Fatalf("job %+v", j)
	}
	web, _ := e.fake.Container("web")
	if web.ID == oldID || web.ImageID != b2uN {
		t.Fatalf("web %+v", web)
	}
	e.mu.Lock()
	users := strings.Join(e.authUsers, ",")
	e.mu.Unlock()
	if !strings.Contains(users, "Admin") {
		t.Fatalf("registry logins looked up as %q, want the acting user", users)
	}

	// The host's jobs list it.
	rec := s.do(e.h, "GET", "/api/hosts/local/updates/jobs?limit=5", "")
	var list []updates.Job
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 1 || list[0].ID != id {
		t.Fatalf("jobs %d %s", rec.Code, rec.Body)
	}
	for _, bad := range []string{"0", "101", "x"} {
		if rec := s.do(e.h, "GET", "/api/hosts/local/updates/jobs?limit="+bad, ""); rec.Code != 400 {
			t.Errorf("limit %s: %d", bad, rec.Code)
		}
	}

	// Manual rollback.
	id = b2uJobID(t, s.do(e.h, "POST", "/api/hosts/local/containers/web/rollback", ""))
	if j := b2uWait(t, e.h, s, id); j.Status != updates.JobDone || j.Kind != updates.JobRollbackContainer {
		t.Fatalf("rollback %+v", j)
	}
	if web, _ := e.fake.Container("web"); web.ImageID != b2uO {
		t.Fatal("not rolled back")
	}
	// Nothing kept any more.
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/containers/web/rollback", ""), 404, updates.ErrNoRollback.Error())
	b2uWant(t, s.do(e.h, "DELETE", "/api/hosts/local/containers/web/rollback", ""), 404, updates.ErrNoRollback.Error())
}

// TestB2uRollbackAfterEditRefused: the container was changed since the
// update: 409, nothing started.
func TestB2uRollbackAfterEditRefused(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.addContainer("web", nil)
	s := e.session()
	b2uWait(t, e.h, s, b2uJobID(t, s.do(e.h, "POST", "/api/hosts/local/containers/web/update", `{"digest":"`+b2uD2+`"}`)))
	web, _ := e.fake.Container("web")
	if err := e.fake.RemoveContainer(context.Background(), web.ID, true, false); err != nil {
		t.Fatal(err)
	}
	e.addContainer("web", nil) // recreated by hand from the old image
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/containers/web/rollback", ""), 409, updates.ErrChangedSinceUpdate.Error())
	if _, ok := e.jobs.Running("local"); ok {
		t.Fatal("a job started")
	}
}

func TestB2uContainerForgetRollback(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.addContainer("web", nil)
	s := e.session()
	b2uWait(t, e.h, s, b2uJobID(t, s.do(e.h, "POST", "/api/hosts/local/containers/web/update", `{"digest":"`+b2uD2+`"}`)))
	if rec := s.do(e.h, "DELETE", "/api/hosts/local/containers/web/rollback", ""); rec.Code != 204 {
		t.Fatalf("forget %d %s", rec.Code, rec.Body)
	}
	if _, ok := e.fake.ImageByRef("boxship-rollback:c.web"); ok {
		t.Fatal("pin kept")
	}
}

func TestB2uContainerUpdateRefusals(t *testing.T) {
	e := b2uNewEnv(t, "")
	s := e.session()
	e.addContainer("web", nil)

	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/containers/web/update", `{"digest":"sha256:x"}`), 400, "invalid digest")
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/containers/web/update", `{"digest":"`+b2uD2+`","x":1}`), 400, "invalid request body")
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/containers/nope/update", `{"digest":"`+b2uD2+`"}`), 404, "")
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/zzzzzzzzzzzz/containers/web/update", `{"digest":"`+b2uD2+`"}`), 404, "unknown host")

	// BoxShip's own container.
	self := strings.Repeat("d", 64)
	p := b2uNewEnv(t, self)
	p.fake.AddContainer(dockertest.Container{ID: self, Name: "dp", Image: "nginx:1.27", ImageID: b2uO,
		Req: docker.CreateRequest{Config: &container.Config{Image: "nginx:1.27"}, Host: &container.HostConfig{}}})
	b2uWant(t, p.session().do(p.h, "POST", "/api/hosts/local/containers/dp/update", `{"digest":"`+b2uD2+`"}`),
		409, "BoxShip updates")
	b2uWant(t, p.session().do(p.h, "DELETE", "/api/hosts/local/containers/dp/rollback", ""), 409, "BoxShip updates")

	// A managed stack's container: update the stack.
	e.create(t, "blog", b2sCompose, "GREETING=hi\n")
	e.fake.AddContainer(dockertest.Container{Name: "blog-web-1", Image: "nginx:1.27", ImageID: b2uO,
		Labels: map[string]string{stacks.LabelProject: "blog", stacks.LabelService: "web"}})
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/containers/blog-web-1/update", `{"digest":"`+b2uD2+`"}`),
		409, "update the stack")

	// Busy host: 409.
	j, err := e.jobs.Start(context.Background(), updates.JobContainer, "local", "x", 0)
	if err != nil {
		t.Fatal(err)
	}
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/containers/web/update", `{"digest":"`+b2uD2+`"}`), 409, updates.ErrHostBusy.Error())
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/updates/all", ""), 409, updates.ErrHostBusy.Error())
	j.Finish(updates.JobDone, nil)
}

func TestB2uUpdatesUnavailable(t *testing.T) {
	e := b2sNewEnv(t, nil, "", nil)
	for _, rt := range []struct{ method, path string }{
		{"POST", "/api/hosts/local/containers/web/update"},
		{"POST", "/api/hosts/local/containers/web/rollback"},
		{"DELETE", "/api/hosts/local/containers/web/rollback"},
		{"POST", "/api/hosts/local/stacks/blog/update"},
		{"POST", "/api/hosts/local/stacks/blog/rollback"},
		{"DELETE", "/api/hosts/local/stacks/blog/rollback"},
		{"POST", "/api/hosts/local/updates/all"},
		{"GET", "/api/hosts/local/updates/jobs"},
		{"GET", "/api/updates/jobs/0123456789abcdef"},
	} {
		if rec := e.send(rt.method, rt.path, `{}`); rec.Code != 503 {
			t.Errorf("%s %s: %d %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
}

// b2uStack creates and "deploys" stack blog with service web (nginx:1.27).
func (e *b2uEnv) b2uStack(t *testing.T) string {
	t.Helper()
	e.create(t, "blog", b2sCompose, "GREETING=hi\n")
	row := b2sMustRow(t, e.st, "blog")
	if err := e.st.RecordDeploy(context.Background(), row.ID, stacks.ContentHash(row.Compose, "GREETING=hi\n"), time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	return e.addContainer("blog-web-1", map[string]string{stacks.LabelProject: "blog", stacks.LabelService: "web",
		"com.docker.compose.image": b2uO})
}

func TestB2uStackUpdateAndRollback(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.b2uStack(t)
	s := e.session()

	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/stacks/blog/update", `{"services":{"web":"sha256:x"}}`), 400, "invalid digest")
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/stacks/blog/update", `{"services":{"-x":"`+b2uD2+`"}}`), 400, "invalid service")
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/stacks/nope/update", ""), 404, "stack not found")
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/stacks/blog/rollback", ""), 404, updates.ErrNoRollback.Error())

	id := b2uJobID(t, s.do(e.h, "POST", "/api/hosts/local/stacks/blog/update", `{"services":{"web":"`+b2uD2+`"}}`))
	j := b2uWait(t, e.h, s, id)
	if j.Status != updates.JobDone || j.Kind != updates.JobStack || j.Target != "blog" {
		t.Fatalf("job %+v", j)
	}
	if web, _ := e.fake.Container("blog-web-1"); web.ImageID != b2uN || web.Labels["com.docker.compose.image"] != b2uN {
		t.Fatalf("web %+v", web)
	}
	deploys := e.runner.CallsOf("deploy")
	if len(deploys) != 1 || deploys[0].Deploy.Pull {
		t.Fatalf("deploys %+v", deploys)
	}
	if row := b2sMustRow(t, e.st, "blog"); row.DeployedHash == nil || row.LastError != "" {
		t.Fatalf("deploy not recorded %+v", row)
	}
	// The services that go back are named before (GET), checked (body) and
	// confirmed (answer).
	var hu updates.HostUpdates
	b2uCheck(t, e, s, &hu)
	if len(hu.StackRollbacks) != 1 || hu.StackRollbacks[0].Stack != "blog" || strings.Join(hu.StackRollbacks[0].ServiceNames(), ",") != "web" ||
		hu.StackRollbacks[0].Services[0].FromImage != b2uN || hu.StackRollbacks[0].Services[0].ToImage != b2uO {
		t.Fatalf("offers %+v", hu.StackRollbacks)
	}
	if rec := s.do(e.h, "POST", "/api/hosts/local/stacks/blog/rollback", `{"services":["db","web"]}`); rec.Code != 409 || !strings.Contains(rec.Body.String(), `"code":"plan-changed"`) {
		t.Fatalf("other services: %d %s", rec.Code, rec.Body)
	}
	rec := s.do(e.h, "POST", "/api/hosts/local/stacks/blog/rollback", `{"services":["web"]}`)
	if !strings.Contains(rec.Body.String(), `"services":["web"]`) {
		t.Fatalf("answer %s", rec.Body)
	}
	id = b2uJobID(t, rec)
	if j := b2uWait(t, e.h, s, id); j.Status != updates.JobDone || j.Kind != updates.JobRollbackStack {
		t.Fatalf("rollback %+v", j)
	}
	if web, _ := e.fake.Container("blog-web-1"); web.ImageID != b2uO {
		t.Fatal("not rolled back")
	}
	b2uWant(t, s.do(e.h, "DELETE", "/api/hosts/local/stacks/blog/rollback", ""), 404, updates.ErrNoRollback.Error())
}

func TestB2uStackUpdateRefusesUndeployedChanges(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.create(t, "blog", b2sCompose, "GREETING=hi\n")
	s := e.session()
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/stacks/blog/update", ""), 409, "never deployed")
	row := b2sMustRow(t, e.st, "blog")
	if err := e.st.RecordDeploy(context.Background(), row.ID, []byte("an older hash"), time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/stacks/blog/update", ""), 409, "not deployed")
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/stacks/blog/rollback", ""), 409, "not deployed")
	if len(e.runner.CallsOf("deploy")) != 0 {
		t.Fatal("deployed")
	}
	// The lock was released: a stack operation is not refused as busy.
	if rec := s.do(e.h, "POST", "/api/hosts/local/stacks/blog/stop", ""); rec.Code != 200 {
		t.Fatalf("stack lock leaked: %d %s", rec.Code, rec.Body)
	}
}

func TestB2uStackUpdateOwnProject(t *testing.T) {
	self := strings.Repeat("d", 64)
	e := b2uNewEnv(t, self)
	e.b2uStack(t)
	e.fake.AddContainer(dockertest.Container{ID: self, Name: "dp", Labels: map[string]string{stacks.LabelProject: "blog"}})
	b2uWant(t, e.session().do(e.h, "POST", "/api/hosts/local/stacks/blog/update", ""), 409, stackOwnProjectMessage)
}

func TestB2uUpdateAll(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.addContainer("web", nil)
	s := e.session()
	id := b2uJobID(t, s.do(e.h, "POST", "/api/hosts/local/updates/all", ""))
	// No check results yet (the checker is not wired here): nothing to do.
	if j := b2uWait(t, e.h, s, id); j.Status != updates.JobDone || j.Kind != updates.JobHostAll || len(j.Items) != 0 {
		t.Fatalf("job %+v", j)
	}
}

// TestB2uPrepareStackUpdate covers the per-stack preparation Update all
// uses outside a request.
func TestB2uPrepareStackUpdate(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.b2uStack(t)
	srv := e.srv()
	admin, err := e.st.UserByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	prep := srv.prepareStackUpdate("local", admin)
	redeploy, release, err := prep(context.Background(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := prep(context.Background(), "blog"); err == nil || err.Error() != stackBusyMessage {
		t.Fatalf("second prepare: %v", err)
	}
	if err := redeploy(context.Background(), stacks.Discard); err != nil {
		t.Fatal(err)
	}
	release()
	if _, _, err := prep(context.Background(), "nope"); err == nil {
		t.Fatal("unknown stack prepared")
	}
	row := b2sMustRow(t, e.st, "blog")
	if err := e.st.RecordDeploy(context.Background(), row.ID, []byte("x"), time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := prep(context.Background(), "blog"); err == nil || !strings.Contains(err.Error(), "not deployed") {
		t.Fatalf("undeployed changes: %v", err)
	}
	if r, ok := srv.tryLockStack("local", "blog"); !ok {
		t.Fatal("lock leaked")
	} else {
		r()
	}
}

// TestB2uJobVisibility: admins, or users with access to the job's host now;
// everyone else gets 404, the starter included (a revoked grant hides the
// job). Jobs that update BoxShip itself are admin only, also in the list.
func TestB2uJobVisibility(t *testing.T) {
	var jobs *updates.Jobs
	e := newAccessEnv(t, func(d *Deps) {
		jobs = updates.NewJobs(updates.JobsConfig{Store: d.Store, Logger: d.Logger})
		d.Jobs = jobs
		d.Updater = updates.NewUpdater(updates.UpdaterConfig{Store: d.Store, Hosts: d.Hosts, Jobs: jobs, Logger: d.Logger})
	})
	ctx := context.Background()
	admin, err := e.st.UserByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	local, err := jobs.Start(ctx, updates.JobContainer, "local", "web", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	local.Finish(updates.JobDone, nil)
	byBob, err := jobs.Start(ctx, updates.JobContainer, remoteID, "app", e.bobID)
	if err != nil {
		t.Fatal(err)
	}
	path := func(j *updates.JobHandle) string { return "/api/updates/jobs/" + j.ID() }

	if rec := e.admin.do(e.h, "GET", path(local), ""); rec.Code != 200 {
		t.Fatalf("admin: %d", rec.Code)
	}
	b2uWant(t, e.bob.do(e.h, "GET", path(local), ""), 404, "job not found")
	// Bob started it but has no grant on that host (any more): hidden.
	b2uWant(t, e.bob.do(e.h, "GET", path(byBob), ""), 404, "job not found")
	b2uWant(t, e.bob.do(e.h, "GET", "/api/updates/jobs/"+strings.Repeat("0", 16), ""), 404, "job not found")
	b2uWant(t, e.bob.do(e.h, "GET", "/api/hosts/local/updates/jobs", ""), 404, "unknown host")
	byBob.Finish(updates.JobDone, nil) // a BoxShip update waits for other jobs
	server, err := jobs.Start(ctx, updates.JobServer, "local", "boxship", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	server.Finish(updates.JobDone, nil)
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	if rec := e.bob.do(e.h, "GET", path(local), ""); rec.Code != 200 {
		t.Fatalf("with host access: %d", rec.Code)
	}
	b2uWant(t, e.bob.do(e.h, "GET", path(server), ""), 404, "job not found")
	rec := e.bob.do(e.h, "GET", "/api/hosts/local/updates/jobs", "")
	if rec.Code != 200 {
		t.Fatalf("host jobs with access: %d", rec.Code)
	}
	if body := rec.Body.String(); strings.Contains(body, server.ID()) || !strings.Contains(body, local.ID()) {
		t.Fatalf("non-admin host job list must hide the server update: %s", body)
	}
	if body := e.admin.do(e.h, "GET", "/api/hosts/local/updates/jobs", "").Body.String(); !strings.Contains(body, server.ID()) {
		t.Fatalf("admins see the server update: %s", body)
	}
	if rec := e.admin.do(e.h, "GET", path(server), ""); rec.Code != 200 {
		t.Fatalf("admin server job: %d", rec.Code)
	}
}

// TestB2uRoutesNeedHostAccess: every B2 host route answers "unknown host"
// to a user without access, before anything else.
func TestB2uRoutesNeedHostAccess(t *testing.T) {
	var jobs *updates.Jobs
	e := newAccessEnv(t, func(d *Deps) {
		jobs = updates.NewJobs(updates.JobsConfig{Store: d.Store, Logger: d.Logger})
		d.Jobs = jobs
		d.Updater = updates.NewUpdater(updates.UpdaterConfig{Store: d.Store, Hosts: d.Hosts, Jobs: jobs, Logger: d.Logger})
	})
	before := len(e.fake.Recorded())
	for _, rt := range []struct{ method, path string }{
		{"POST", "/api/hosts/local/containers/web/update"},
		{"POST", "/api/hosts/local/containers/web/rollback"},
		{"DELETE", "/api/hosts/local/containers/web/rollback"},
		{"POST", "/api/hosts/local/stacks/blog/update"},
		{"POST", "/api/hosts/local/stacks/blog/rollback"},
		{"DELETE", "/api/hosts/local/stacks/blog/rollback"},
		{"POST", "/api/hosts/local/updates/all"},
		{"GET", "/api/hosts/local/updates/jobs"},
	} {
		if rec := e.bob.do(e.h, rt.method, rt.path, fmt.Sprintf(`{"digest":"%s"}`, b2uD2)); !isUnknownHost(rec) {
			t.Errorf("%s %s: %d %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
	if calls := e.fake.Recorded()[before:]; len(calls) != 0 {
		t.Fatalf("the engine was called: %v", calls)
	}
	if _, ok := jobs.Running("local"); ok {
		t.Fatal("a job started")
	}
	// CSRF is required.
	if rec := do(e.h, "POST", "/api/hosts/local/updates/all", "", nil, e.admin.cookie); rec.Code != 403 {
		t.Fatalf("no CSRF: %d", rec.Code)
	}
}

// srv is a server on the env's dependencies, for helpers that are not
// routes (its stack locks are its own).
func (e *b2uEnv) srv() *server {
	d := e.deps
	d.Settings, _ = settings.New(context.Background(), nil, nil)
	d.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return &server{Deps: d}
}

// b2uCheck checks the host (GET …/updates needs a checker) and reads its
// updates.
func b2uCheck(t *testing.T, e *b2uEnv, s session, hu *updates.HostUpdates) {
	t.Helper()
	// No Docker Hub here: the check ends with an error row, which names the
	// container's image all the same.
	c := updates.New(updates.Config{Store: e.deps.Store, Hosts: e.deps.Hosts, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hub: updates.NewTestHub(updates.HubConfig{}, "http://127.0.0.1:1", "http://127.0.0.1:1/token", http.DefaultTransport)})
	if err := c.CheckHost(context.Background(), "local"); err != nil {
		t.Fatal(err)
	}
	d := e.deps
	d.Updates = c
	rec := s.do(New(d), "GET", "/api/hosts/local/updates", "")
	if rec.Code != 200 {
		t.Fatalf("updates: %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), hu); err != nil {
		t.Fatal(err)
	}
}

// Saving a container's settings: BoxShip's own update cannot start
// meanwhile, a clean end leaves nothing in the history, and a container
// that could not be put back is recovered.
func TestRecreateIsRecovered(t *testing.T) {
	e := b2uNewEnv(t, "")
	id := e.addContainer("web", nil)
	s := e.session()
	spec := s.do(e.h, "GET", "/api/hosts/local/containers/web/spec", "").Body.String()
	body := `{"spec":` + spec + `}`
	jobs := func() []updates.Job {
		t.Helper()
		list, err := e.jobs.HostJobs(context.Background(), "local", 10)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}

	srv, err := e.jobs.Start(context.Background(), updates.JobServer, "local", "boxship", 0)
	if err != nil {
		t.Fatal(err)
	}
	b2uWant(t, s.do(e.h, "POST", recreatePath("web"), body), 409, "a BoxShip update is running")
	srv.Finish(updates.JobDone, nil)
	n := len(jobs())

	if rec := s.do(e.h, "POST", recreatePath("web"), body); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := jobs(); len(got) != n {
		t.Fatalf("jobs %+v", got)
	}

	web, _ := e.fake.Container("web")
	if web.ID == id {
		t.Fatal("not recreated")
	}
	id = web.ID
	e.fake.Errs = map[string]error{"CreateContainer": errors.New("connection lost"), "ContainerAction:start": errors.New("connection lost")}
	b2uWant(t, s.do(e.h, "POST", recreatePath("web"), body), 502, "BoxShip looks at the container again")
	got := jobs()
	if len(got) != n+1 || got[0].Kind != updates.JobEditContainer || got[0].Status != updates.JobFailed {
		t.Fatalf("jobs %+v", got)
	}
	e.fake.Errs = nil
	if err := e.deps.Updater.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if web, _ := e.fake.Container("web"); web.ID != id || web.State != "running" {
		t.Fatalf("web %+v", web)
	}
}

// A stack that was deployed by an earlier version and would be refused now
// is refused before anything is downloaded, on every way to update it.
func TestStackUpdateRefusesWhatCannotDeploy(t *testing.T) {
	ctx := context.Background()
	const home = "services:\n  web:\n    image: nginx:1.27\n    volumes: ['~/a:/a']\n"
	for _, tt := range []struct{ name, env, want string }{
		{"no HOME", "", "HOME=/home/you"},
		{"old agent", "HOME=/home/you\n", "too old"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := b2uNewEnv(t, "")
			e.create(t, "blog", b2sCompose, tt.env)
			row := b2sMustRow(t, e.st, "blog")
			seal, err := e.srv().sealStackEnv(tt.env)
			if err != nil {
				t.Fatal(err)
			}
			row.Compose = home
			if err := e.st.UpdateStack(ctx, row, row.UpdatedAt, seal); err != nil {
				t.Fatal(err)
			}
			if err := e.st.RecordDeploy(ctx, row.ID, stacks.ContentHash(home, tt.env), time.Now(), ""); err != nil {
				t.Fatal(err)
			}
			e.addContainer("blog-web-1", map[string]string{stacks.LabelProject: "blog", stacks.LabelService: "web"})
			s := e.session()
			for _, path := range []string{"update", "rollback"} {
				rec := s.do(e.h, "POST", "/api/hosts/local/stacks/blog/"+path, "")
				if (rec.Code != 400 && rec.Code != 409) || !strings.Contains(rec.Body.String(), tt.want) {
					t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
				}
			}
			srv := e.srv()
			admin, err := e.st.UserByUsername(ctx, "admin")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := srv.prepareStackUpdate("local", admin)(ctx, "blog"); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("prepare: %v", err)
			}
			if r, ok := srv.tryLockStack("local", "blog"); !ok {
				t.Fatal("lock leaked")
			} else {
				r()
			}
			if n := e.fake.Calls("PullImage"); n != 0 {
				t.Fatalf("%d pulls", n)
			}
			if len(e.runner.CallsOf("deploy")) != 0 {
				t.Fatal("deployed")
			}
		})
	}
}
