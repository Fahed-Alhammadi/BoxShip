package e2e

// The Milestone 6 test environment: a fake engine that behaves enough like
// a real one for updates (uEngine), a BoxShip server that can be
// stopped and started again on the same data folder and address (upEnv),
// and a gate that cuts the server's engine connection the way a killed
// process would.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/secret"
	"github.com/fahed-alhammadi/boxship/internal/selfupdate"
	"github.com/fahed-alhammadi/boxship/internal/server"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/stacks/stackstest"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/updates/hubtest"
)

// sha is a deterministic "sha256:…" value (image IDs and digests).
func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------------
// uEngine

// uEngine is enginetest's engine (images, tags, pull by digest, the
// container life cycle, the distribution endpoint) behind a front socket
// that adds what updates need from a real engine:
//   - a scripted health status per image ID, set when a container starts
//     ("healthy", "unhealthy", "starting", or "exit": it stops at once);
//   - inspect lists the bind mounts of HostConfig (Binds and Mounts);
//   - DELETE /images/{ref} untags (it never deletes an image) and
//     GET /images/json lists the images;
//   - a started self-update helper runs selfupdate.RunHelper in process
//     against this engine, its output becomes its log and it exits;
//   - hooks see containers start and stop (an agent restarting with its
//     container).
//
// State-changing requests are serialised, so the read-modify-write of the
// container list here never loses a change.
type uEngine struct {
	*enginetest.Engine
	t    *testing.T
	Sock string
	back string
	hc   *http.Client

	mu sync.Mutex // serialises state-changing requests

	pmu           sync.Mutex
	health        map[string]string
	onStart       func(enginetest.Container)
	onStop        func(enginetest.Container)
	helperCreates []json.RawMessage
	helpers       sync.WaitGroup
}

func startUEngine(t *testing.T, name, engineID string, cs ...enginetest.Container) *uEngine {
	t.Helper()
	back, eng := enginetest.Start(t)
	eng.Lock()
	eng.ID, eng.Name = engineID, name
	eng.Tick = 25 * time.Millisecond
	eng.Logs = map[string]string{}
	eng.Distribution = map[string]enginetest.DistributionAnswer{}
	eng.RegistryImages = map[string]enginetest.Image{}
	eng.Unlock()
	eng.SetContainers(cs...)
	u := &uEngine{Engine: eng, t: t, back: back, health: map[string]string{}}
	u.hc = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", back)
	}}}
	u.Sock = filepath.Join(enginetest.ShortTempDir(t), "u.sock")
	l, err := net.Listen("unix", u.Sock)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &httputil.ReverseProxy{
		Rewrite:       func(pr *httputil.ProxyRequest) { pr.Out.URL.Scheme, pr.Out.URL.Host = "http", "engine" },
		Transport:     u.hc.Transport,
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0), // a killed server's requests end mid-way
	}
	srv := &http.Server{Handler: u.handler(proxy), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() {
		u.helpers.Wait()
		srv.Close()
	})
	return u
}

var uVersionPrefix = regexp.MustCompile(`^/v[0-9.]+/`)

func (u *uEngine) handler(proxy http.Handler) http.Handler {
	locked := func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		defer u.mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/tag") {
			// Tags are kept in the familiar form, as the engine shows them.
			q := r.URL.Query()
			q.Set("repo", familiar(q.Get("repo")))
			r.URL.RawQuery = q.Encode()
		}
		proxy.ServeHTTP(w, r)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /containers/{id}/json", func(w http.ResponseWriter, r *http.Request) { u.inspect(w, r, proxy) })
	mux.HandleFunc("POST /containers/create", func(w http.ResponseWriter, r *http.Request) { u.create(w, r, proxy) })
	mux.HandleFunc("POST /containers/{id}/{action}", func(w http.ResponseWriter, r *http.Request) { u.action(w, r, proxy) })
	mux.HandleFunc("GET /images/json", u.listImages)
	mux.HandleFunc("DELETE /images/{rest...}", u.removeImage)
	mux.HandleFunc("GET /images/{rest...}", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/images/" + familiar(r.PathValue("rest"))
		proxy.ServeHTTP(w, r)
	})
	mux.HandleFunc("POST /", locked)
	mux.HandleFunc("DELETE /", locked)
	mux.Handle("/", proxy)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loc := uVersionPrefix.FindStringIndex(r.URL.Path); loc != nil {
			r.URL.Path = r.URL.Path[loc[1]-1:]
			r.URL.RawPath = ""
		}
		mux.ServeHTTP(w, r)
	})
}

// familiar is the engine's familiar form of an image reference
// ("docker.io/library/nginx:1" → "nginx:1"); enginetest matches
// references literally.
func familiar(ref string) string {
	if r, ok := strings.CutPrefix(ref, "docker.io/library/"); ok {
		return r
	}
	if r, ok := strings.CutPrefix(ref, "docker.io/"); ok {
		return r
	}
	return ref
}

// record runs h into a recorder and copies the answer to w.
func record(w http.ResponseWriter, r *http.Request, h http.Handler) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
	return rec
}

// inspect adds the bind mounts of the container's HostConfig.
func (u *uEngine) inspect(w http.ResponseWriter, r *http.Request, proxy http.Handler) {
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
		return
	}
	var d map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		engineJSON(w, 500, map[string]string{"message": err.Error()})
		return
	}
	var hc struct {
		Binds  []string
		Mounts []struct{ Type, Source, Target string }
	}
	_ = json.Unmarshal(d["HostConfig"], &hc)
	mounts := []map[string]any{}
	for _, b := range hc.Binds {
		parts := strings.Split(b, ":")
		if len(parts) >= 2 {
			mounts = append(mounts, map[string]any{"Type": "bind", "Source": parts[0], "Destination": parts[1], "RW": true})
		}
	}
	for _, m := range hc.Mounts {
		if m.Type == "bind" {
			mounts = append(mounts, map[string]any{"Type": "bind", "Source": m.Source, "Destination": m.Target, "RW": true})
		}
	}
	d["Mounts"], _ = json.Marshal(mounts)
	engineJSON(w, 200, d)
}

// create records the create requests of self-update helpers.
func (u *uEngine) create(w http.ResponseWriter, r *http.Request, proxy http.Handler) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		engineJSON(w, 400, map[string]string{"message": err.Error()})
		return
	}
	var req struct{ Labels map[string]string }
	_ = json.Unmarshal(body, &req)
	if req.Labels[docker.HelperLabel] == selfupdate.HelperLabelValue {
		u.pmu.Lock()
		u.helperCreates = append(u.helperCreates, body)
		u.pmu.Unlock()
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	u.mu.Lock()
	defer u.mu.Unlock()
	proxy.ServeHTTP(w, r)
}

// action applies the health script on start, runs helpers and calls the
// hooks; other actions go to the engine as they are.
func (u *uEngine) action(w http.ResponseWriter, r *http.Request, proxy http.Handler) {
	act := r.PathValue("action")
	switch act {
	case "start", "stop", "kill", "restart":
	default:
		u.mu.Lock()
		defer u.mu.Unlock()
		proxy.ServeHTTP(w, r)
		return
	}
	u.mu.Lock()
	rec := record(w, r, proxy)
	var c enginetest.Container
	found := false
	if rec.Code/100 == 2 {
		c, found = u.findLocked(r.PathValue("id"))
		if found && (act == "start" || act == "restart") {
			u.pmu.Lock()
			h, scripted := u.health[c.ImageID]
			u.pmu.Unlock()
			if scripted {
				c = u.setLocked(c.ID, func(x *enginetest.Container) {
					if h == "exit" {
						x.State, x.ExitCode = "exited", 1
						return
					}
					x.Health = h
				})
			}
		}
	}
	u.mu.Unlock()
	if !found {
		return
	}
	u.pmu.Lock()
	onStart, onStop := u.onStart, u.onStop
	u.pmu.Unlock()
	switch {
	case act == "start" && c.Labels[docker.HelperLabel] == selfupdate.HelperLabelValue:
		u.helpers.Add(1)
		go func() {
			defer u.helpers.Done()
			u.runHelper(c)
		}()
	case act == "start" || act == "restart":
		if onStart != nil {
			go onStart(c)
		}
	default:
		if onStop != nil {
			go onStop(c)
		}
	}
}

// runHelper plays the updater helper container c: the real helper code,
// in process, on this engine; its output becomes its log, then it exits.
func (u *uEngine) runHelper(c enginetest.Container) {
	var cfg struct{ Cmd []string }
	_ = json.Unmarshal(c.Config, &cfg)
	var out bytes.Buffer
	code := 1
	if len(cfg.Cmd) < 1 || cfg.Cmd[0] != selfupdate.Subcommand {
		out.WriteString("not a self-update command\n")
	} else if a, err := selfupdate.ParseArgv(cfg.Cmd[1:]); err != nil {
		out.WriteString("bad argv: " + err.Error() + "\n")
	} else if api, err := docker.NewClient("unix://" + u.Sock); err != nil {
		out.WriteString("docker client: " + err.Error() + "\n")
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), a.Timeout+selfupdate.DeadlineExtra)
		if res := selfupdate.RunHelper(ctx, api, a, c.ImageID, &out); res.Outcome == selfupdate.OutcomeUpdated {
			code = 0
		}
		cancel()
	}
	u.Lock()
	u.Logs[c.ID] = out.String()
	u.Unlock()
	u.setContainer(c.ID, func(x *enginetest.Container) { x.State, x.ExitCode = "exited", code })
}

// findLocked finds a container by ID, name or ID prefix (caller holds u.mu).
func (u *uEngine) findLocked(ref string) (enginetest.Container, bool) {
	for _, c := range u.Containers() {
		if c.ID == ref || c.Name == ref || (len(ref) >= 4 && strings.HasPrefix(c.ID, ref)) {
			return c, true
		}
	}
	return enginetest.Container{}, false
}

// setLocked changes one container (caller holds u.mu) and returns it.
func (u *uEngine) setLocked(id string, fn func(*enginetest.Container)) enginetest.Container {
	cs := u.Containers()
	var out enginetest.Container
	for i := range cs {
		if cs[i].ID == id {
			fn(&cs[i])
			out = cs[i]
		}
	}
	u.SetContainers(cs...)
	return out
}

// setContainer changes one container.
func (u *uEngine) setContainer(id string, fn func(*enginetest.Container)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.setLocked(id, fn)
}

// container finds a container by name or ID.
func (u *uEngine) container(ref string) (enginetest.Container, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.findLocked(ref)
}

// mustContainer is container or a test failure.
func (u *uEngine) mustContainer(t *testing.T, ref string) enginetest.Container {
	t.Helper()
	c, ok := u.container(ref)
	if !ok {
		t.Fatalf("engine %s: no container %q (have %v)", u.Name, ref, u.names())
	}
	return c
}

func (u *uEngine) names() []string {
	var out []string
	for _, c := range u.Containers() {
		out = append(out, c.Name+"("+c.State+")")
	}
	return out
}

// addContainers adds containers to the list.
func (u *uEngine) addContainers(cs ...enginetest.Container) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.SetContainers(append(u.Containers(), cs...)...)
}

// setHealth scripts the health of containers of image id on start.
func (u *uEngine) setHealth(imageID, h string) {
	u.pmu.Lock()
	defer u.pmu.Unlock()
	u.health[imageID] = h
}

// hooks sets the start and stop hooks.
func (u *uEngine) hooks(onStart, onStop func(enginetest.Container)) {
	u.pmu.Lock()
	defer u.pmu.Unlock()
	u.onStart, u.onStop = onStart, onStop
}

// helperRequests returns the create bodies of self-update helpers.
func (u *uEngine) helperRequests() []json.RawMessage {
	u.pmu.Lock()
	defer u.pmu.Unlock()
	return slices.Clone(u.helperCreates)
}

// setDist scripts the registry's digest of ref (through this engine).
func (u *uEngine) setDist(ref string, a enginetest.DistributionAnswer) {
	u.Lock()
	defer u.Unlock()
	u.Distribution[ref] = a
}

// publish makes a pull of repo@digest produce img.
func (u *uEngine) publish(digest string, img enginetest.Image) {
	u.Lock()
	defer u.Unlock()
	u.RegistryImages[digest] = img
}

// image returns the image an ID, tag or repo digest names ("" ID: none).
func (u *uEngine) image(ref string) enginetest.Image {
	for _, img := range u.Images() {
		if img.ID == ref || slices.Contains(img.RepoTags, ref) || slices.Contains(img.RepoDigests, ref) {
			return img
		}
	}
	return enginetest.Image{}
}

// tagOf returns the image ID tag points to ("" when no image has it).
func (u *uEngine) tagOf(tag string) string { return u.image(tag).ID }

func (u *uEngine) listImages(w http.ResponseWriter, _ *http.Request) {
	out := []map[string]any{}
	for _, img := range u.Images() {
		out = append(out, map[string]any{
			"Id": img.ID, "RepoTags": orEmptyStrings(img.RepoTags), "RepoDigests": orEmptyStrings(img.RepoDigests),
			"Created": 1700000000, "Size": 1000, "SharedSize": -1, "Labels": img.Labels, "Containers": -1, "ParentId": "",
		})
	}
	engineJSON(w, 200, out)
}

func orEmptyStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// removeImage untags a tag or a repo digest; an image ID is refused while
// a container uses it (images are never deleted here).
func (u *uEngine) removeImage(w http.ResponseWriter, r *http.Request) {
	ref := familiar(r.PathValue("rest"))
	u.mu.Lock()
	defer u.mu.Unlock()
	tagged := ref
	if !strings.Contains(ref, "@") && !strings.HasPrefix(ref, "sha256:") && strings.LastIndex(ref, ":") <= strings.LastIndex(ref, "/") {
		tagged = ref + ":latest"
	}
	for _, img := range u.Images() {
		switch {
		case slices.Contains(img.RepoTags, tagged):
			img.RepoTags = slices.DeleteFunc(img.RepoTags, func(t string) bool { return t == tagged })
		case slices.Contains(img.RepoDigests, ref):
			img.RepoDigests = slices.DeleteFunc(img.RepoDigests, func(t string) bool { return t == ref })
		case img.ID == ref:
			engineJSON(w, http.StatusConflict, map[string]string{"message": "conflict: unable to delete " + ref + " (the test engine never deletes images)"})
			return
		default:
			continue
		}
		u.AddImage(img)
		engineJSON(w, 200, []map[string]string{{"Untagged": ref}})
		return
	}
	engineJSON(w, http.StatusNotFound, map[string]string{"message": "No such image: " + ref})
}

// ---------------------------------------------------------------------
// gate

// gate stands between a server instance and its local engine. freeze
// makes it behave like a server process that died: every open connection
// is cut and new ones hang until the test ends, so the instance's
// goroutines change nothing on the engine any more.
type gate struct {
	sock   string
	target string

	mu      sync.Mutex
	frozen  bool
	conns   map[net.Conn]bool
	release chan struct{}
	l       net.Listener
}

func startGate(t *testing.T, target string) *gate {
	t.Helper()
	g := &gate{sock: filepath.Join(enginetest.ShortTempDir(t), "g.sock"), target: target,
		conns: map[net.Conn]bool{}, release: make(chan struct{})}
	l, err := net.Listen("unix", g.sock)
	if err != nil {
		t.Fatal(err)
	}
	g.l = l
	go g.serve()
	t.Cleanup(g.close)
	return g
}

func (g *gate) serve() {
	for {
		c, err := g.l.Accept()
		if err != nil {
			return
		}
		g.mu.Lock()
		frozen := g.frozen
		g.conns[c] = true
		g.mu.Unlock()
		if frozen {
			go func() {
				<-g.release
				c.Close()
			}()
			continue
		}
		go func() {
			e, err := net.Dial("unix", g.target)
			if err != nil {
				c.Close()
				return
			}
			g.mu.Lock()
			g.conns[e] = true
			g.mu.Unlock()
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(e, c); done <- struct{}{} }()
			go func() { _, _ = io.Copy(c, e); done <- struct{}{} }()
			<-done
			c.Close()
			e.Close()
		}()
	}
}

// freeze cuts every connection; new ones hang.
func (g *gate) freeze() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.frozen = true
	for c := range g.conns {
		c.Close()
	}
}

func (g *gate) close() {
	select {
	case <-g.release:
	default:
		close(g.release)
	}
	g.l.Close()
}

// ---------------------------------------------------------------------
// testClock

// testClock is the checker's clock: real time plus an offset the test
// moves forward (Check now allows one check a minute).
type testClock struct{ off atomic.Int64 }

func (c *testClock) Now() time.Time { return time.Now().Add(time.Duration(c.off.Load())) }

func (c *testClock) Advance(d time.Duration) { c.off.Add(int64(d)) }

// ---------------------------------------------------------------------
// upEnv

// upEnv is a BoxShip server wired like cmd/boxship with
// Milestone 6 (jobs, checker, updater, self-update orchestrator, their
// loops), on a local uEngine and the fake Docker Hub. stop and start
// simulate a restart: same data folder, same address (agents reconnect).
type upEnv struct {
	*env
	dir     string
	addr    string
	box     *secret.Box
	localE  *uEngine
	hubFake *hubtest.Hub
	clock   *testClock
	runner  *stackstest.FakeRunner // the local host's stacks runner
	version string                 // the server version of the next start

	setMu sync.Mutex
	set   settings.Server

	inst *upInst
}

// upInst is one run of the server.
type upInst struct {
	st     *store.Store
	hub    *hosts.Hub
	gate   *gate
	jobs   *updates.Jobs
	chk    *updates.Checker
	upd    *updates.Updater
	orch   *selfupdate.Orchestrator
	srv    *httptest.Server
	cancel context.CancelFunc
	loops  sync.WaitGroup
}

// selfName is the server's own container on the local engine, when the
// test runs one.
const selfName = "boxship"

func newUpEnv(t *testing.T, cs ...enginetest.Container) *upEnv {
	t.Helper()
	e := &upEnv{
		env:     &env{t: t, logs: &syncBuf{}},
		dir:     t.TempDir(),
		hubFake: hubtest.New(t),
		clock:   &testClock{},
		version: "1.0.0",
		set:     settings.Defaults(),
	}
	// Checks run on demand only; short health waits; no stable time for
	// images without a health check.
	e.set.UpdatesCheckEnabled = false
	e.set.UpdatesHealthSeconds = 20
	e.set.UpdatesStableSeconds = 0
	e.set.SelfUpdateHealthSeconds = 30
	e.localE = startUEngine(t, "server-host", "ENGINE-LOCAL", cs...)
	compose := &stackstest.Compose{API: e.client(e.localE)}
	e.runner = &stackstest.FakeRunner{OnDeploy: compose.Deploy}

	box, err := secret.Load(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	e.box = box
	e.start()
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateUser(context.Background(), "admin", hash, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e.inst != nil {
			e.stop()
		}
		if t.Failed() {
			t.Logf("server log:\n%s", e.logs.String())
		}
	})
	e.admin = e.signIn("admin", testPassword)
	return e
}

// client is a Docker client of engine u.
func (e *upEnv) client(u *uEngine) docker.API {
	e.t.Helper()
	api, err := docker.NewClient("unix://" + u.Sock)
	if err != nil {
		e.t.Fatal(err)
	}
	return api
}

func (e *upEnv) settings() settings.Server {
	e.setMu.Lock()
	defer e.setMu.Unlock()
	return e.set
}

// selfID is the ID of the running container named selfName ("" if none).
func (e *upEnv) selfID() string {
	if c, ok := e.localE.container(selfName); ok && c.State == "running" {
		return c.ID
	}
	return ""
}

// start runs the server (again) on the data folder and address.
func (e *upEnv) start() {
	t := e.t
	t.Helper()
	logger := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	st, err := store.Open(filepath.Join(e.dir, "boxship.db"))
	if err != nil {
		t.Fatal(err)
	}
	in := &upInst{st: st, gate: startGate(t, e.localE.Sock)}
	api, err := docker.NewClient("unix://" + in.gate.sock)
	if err != nil {
		t.Fatal(err)
	}
	local := hosts.NewLocal(api, "local", e.selfID())
	in.hub = hosts.NewHub(st, logger)
	in.hub.ProbeInterval = 200 * time.Millisecond
	in.hub.ProbeTimeout = 5 * time.Second
	in.hub.SetLocal(local)
	reg := hosts.NewMulti(local, in.hub)

	ctx, cancel := context.WithCancel(context.Background())
	in.cancel = cancel
	in.jobs = updates.NewJobs(updates.JobsConfig{Store: st, Logger: logger})
	if err := in.jobs.Init(ctx); err != nil {
		t.Fatal(err)
	}
	hub := updates.NewTestHub(updates.HubConfig{Logger: logger}, e.hubFake.URL(), e.hubFake.Realm(), e.hubFake.Client().Transport)
	in.chk = updates.New(updates.Config{
		Store: st, Hosts: reg, Hub: hub, Logins: server.CheckerLogins(st, e.box, logger),
		Settings: e.settings, Logger: logger, Now: e.clock.Now,
	})
	in.upd = updates.NewUpdater(updates.UpdaterConfig{
		Store: st, Hosts: reg, Jobs: in.jobs, Checker: in.chk, Settings: e.settings, Logger: logger,
		HealthPoll: 50 * time.Millisecond,
	})
	in.orch = selfupdate.New(selfupdate.Config{
		Store: st, Hosts: reg, Hub: in.hub, Checker: in.chk, Jobs: in.jobs, Settings: e.settings,
		DataDir: e.dir, DockerHost: "unix:///var/run/docker.sock", Logger: logger, Version: e.version,
		SocketGID: func(string) (int, error) { return 998, nil },
	})
	for _, run := range []func(context.Context){in.chk.Run, in.upd.Run, in.orch.Collect} {
		in.loops.Go(func() { run(ctx) })
	}
	h := server.New(server.Deps{
		Cfg: config.Config{}, Store: st, Sessions: &auth.Sessions{Store: st},
		Limiter: &auth.LoginLimiter{Max: 100, Window: time.Minute},
		Hosts:   reg, Logger: logger, Secrets: e.box, Hub: in.hub, LocalHost: local,
		LocalStacks: e.runner,
		Updates:     in.chk, Updater: in.upd, Jobs: in.jobs, SelfUpdate: in.orch,
	})
	in.srv = httptest.NewUnstartedServer(h)
	in.srv.Listener.Close()
	in.srv.Listener = e.listen()
	in.srv.Start()

	e.inst, e.env.st, e.env.hub, e.env.srv = in, st, in.hub, in.srv
	e.env.url, _ = url.Parse(in.srv.URL)
}

// listen listens on the env's address (a new one the first time).
func (e *upEnv) listen() net.Listener {
	e.t.Helper()
	if e.addr == "" {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			e.t.Fatal(err)
		}
		e.addr = l.Addr().String()
		return l
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		l, err := net.Listen("tcp", e.addr)
		if err == nil {
			return l
		}
		if !errors.Is(err, syscall.EADDRINUSE) || time.Now().After(deadline) {
			e.t.Fatalf("listen on %s again: %v", e.addr, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// stop stops the server: agents are disconnected, loops end, the
// database is closed.
func (e *upEnv) stop() {
	in := e.inst
	e.inst = nil
	in.hub.CloseAll()
	in.srv.Close()
	in.cancel()
	in.loops.Wait()
	in.st.Close()
}

// kill stops the server as if its process died: its engine connection is
// cut first, so work in flight changes nothing more.
func (e *upEnv) kill() {
	e.inst.gate.freeze()
	e.stop()
}

// restart stops and starts the server.
func (e *upEnv) restart() {
	e.stop()
	e.start()
}

// ---------------------------------------------------------------------
// API helpers

// waitJob polls GET /api/updates/jobs/{id} until the job has a final
// status, and returns it.
func waitJob(t *testing.T, b *browser, id string, timeout time.Duration) updates.Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var j updates.Job
	for {
		if code := b.json("GET", "/api/updates/jobs/"+id, nil, &j); code != 200 {
			t.Fatalf("job %s: %d", id, code)
		}
		if j.Status.Final() {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s not finished within %s: %s", id, timeout, jobText(j))
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// jobText is a job's status, error and steps, for failure messages.
func jobText(j updates.Job) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "status %s, error %q, items %+v; steps:", j.Status, j.Error, j.Items)
	for _, s := range j.Steps {
		fmt.Fprintf(&sb, "\n  [%s] %s", s.Level, s.Text)
	}
	return sb.String()
}

// startJob sends a request that starts a job (202 {jobId}) and returns the
// job ID.
func startJob(t *testing.T, b *browser, method, path string, in any) string {
	t.Helper()
	var out struct {
		JobID string `json:"jobId"`
	}
	if code := b.json(method, path, in, &out); code != http.StatusAccepted || out.JobID == "" {
		t.Fatalf("%s %s: %d %+v", method, path, code, out)
	}
	return out.JobID
}

// hostUpdates is GET /api/hosts/{h}/updates.
func hostUpdates(t *testing.T, b *browser, hostID string) updates.HostUpdates {
	t.Helper()
	var hu updates.HostUpdates
	if code := b.json("GET", "/api/hosts/"+hostID+"/updates", nil, &hu); code != 200 {
		t.Fatalf("updates of %s: %d", hostID, code)
	}
	return hu
}

// target returns the row of (ref, image ID) ("" image ID: the first row
// of ref).
func target(t *testing.T, hu updates.HostUpdates, ref, imageID string) updates.Target {
	t.Helper()
	for _, tg := range hu.Targets {
		if tg.ImageRef == ref && (imageID == "" || tg.ImageID == imageID) {
			return tg
		}
	}
	var have []string
	for _, tg := range hu.Targets {
		have = append(have, tg.ImageRef+"@"+tg.ImageID[:min(len(tg.ImageID), 19)]+"="+string(tg.Status))
	}
	t.Fatalf("no update row for %s (%s); rows: %v", ref, imageID, have)
	return updates.Target{}
}

// checkNow runs Check now on a host and waits until it has finished.
func (e *upEnv) checkNow(b *browser, hostID string) updates.HostUpdates {
	e.t.Helper()
	before := hostUpdates(e.t, b, hostID).Summary.LastRun
	// A job that just ended re-checks its host in the background. When that
	// lands between the clock step and the request, the once-a-minute limit
	// answers 429: step the clock again and retry.
	code := 0
	for range 5 {
		e.clock.Advance(2 * time.Minute)
		if code = b.json("POST", "/api/hosts/"+hostID+"/updates/check", nil, nil); code != http.StatusTooManyRequests {
			break
		}
	}
	if code != http.StatusAccepted {
		e.t.Fatalf("check %s: %d", hostID, code)
	}
	var hu updates.HostUpdates
	eventually(e.t, 30*time.Second, "check of "+hostID+" finished", func() bool {
		hu = hostUpdates(e.t, b, hostID)
		return hu.Summary.LastRun != nil && !hu.Summary.Running && (before == nil || hu.Summary.LastRun.After(*before))
	})
	return hu
}
