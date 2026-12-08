package e2e

// Milestone 6 end to end, in process: the real server with the digest
// checker, the update engine, the update jobs and BoxShip's own
// updates, on uEngine fakes (local host and agent hosts through real
// tunnels) and the fake Docker Hub. The self-update helper runs the real
// helper code against the fake engine of its host.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/agent"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/selfupdate"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/stacks/stackstest"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/updates/hubtest"
)

// dpRef is BoxShip's own image reference.
const dpRef = "ghcr.io/fahed-alhammadi/boxship:latest"

// dpRepo is its repository.
const dpRepo = "ghcr.io/fahed-alhammadi/boxship"

// app is a running container of ref on image imageID.
func app(id, name, ref, imageID string) enginetest.Container {
	return enginetest.Container{ID: id, Name: name, Image: ref, ImageID: imageID, State: "running", Labels: map[string]string{}}
}

// img is an image with one tag and one repo digest (either may be "").
func img(id, tag, repoDigest string) enginetest.Image {
	i := enginetest.Image{ID: id, Labels: map[string]string{}}
	if tag != "" {
		i.RepoTags = []string{tag}
	}
	if repoDigest != "" {
		i.RepoDigests = []string{repoDigest}
	}
	return i
}

// dpImage is a BoxShip image of version v, pulled by digest.
func dpImage(id, digest, version string) enginetest.Image {
	return enginetest.Image{ID: id, RepoDigests: []string{dpRepo + "@" + digest}, Labels: map[string]string{
		selfupdate.LabelImageTitle:   selfupdate.ImageTitle,
		selfupdate.LabelImageSource:  "https://github.com/Fahed-Alhammadi/BoxShip",
		selfupdate.LabelImageVersion: version,
	}}
}

// agentSelf is an agent's own container (socket mounted).
func agentSelf(id, imageID string) enginetest.Container {
	return enginetest.Container{ID: id, Name: "boxship-agent", Image: dpRef, ImageID: imageID, State: "running",
		Labels:     map[string]string{},
		HostConfig: json.RawMessage(`{"Binds":["/srv/agent:/data","/var/run/docker.sock:/var/run/docker.sock"]}`)}
}

// registryUser decodes the user name of an X-Registry-Auth header ("" when
// there is none).
func registryUser(t *testing.T, header string) string {
	t.Helper()
	if header == "" {
		return ""
	}
	var raw []byte
	var err error
	for _, enc := range []*base64.Encoding{base64.URLEncoding, base64.StdEncoding, base64.RawURLEncoding} {
		if raw, err = enc.DecodeString(header); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("X-Registry-Auth %q: %v", header, err)
	}
	var a struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatalf("X-Registry-Auth %q: %v", raw, err)
	}
	return a.Username
}

// distCallsOf returns an engine's distribution calls for ref.
func distCallsOf(u *uEngine, ref string) []enginetest.DistCall {
	var out []enginetest.DistCall
	for _, c := range u.DistCalls() {
		if c.Ref == ref {
			out = append(out, c)
		}
	}
	return out
}

// addAgent adds a host, runs an agent for it on engine u (with selfID as
// its container and runner as its stacks runner) and waits until it is
// online with its container confirmed. It returns the host ID and token.
func (e *upEnv) addAgent(name string, u *uEngine, selfID, dataDir string, runner stacks.Runner) (string, string) {
	e.t.Helper()
	id, token := e.addHost(name)
	if runner == nil {
		runner = &stackstest.FakeRunner{}
	}
	e.startAgent(name, token, &xEngine{Engine: u.Engine, Sock: u.Sock}, selfID, dataDir, func(a *agent.Agent) { a.Stacks = runner })
	e.waitHost(id, "online with its container confirmed", func(h hosts.Host, ok bool) bool {
		return ok && h.Status == hosts.Online && h.SelfContainerID == selfID
	})
	return id, token
}

// TestUpdatesCheckerEndToEnd: one Check now of every host. Docker Hub is
// asked by the server with HEAD requests only, once for both hosts that
// run the same tag; other registries through each host's engine, with the
// saved logins scoped by owner decision 5 (unshared logins only on the
// local host); pinned and locally built images are not checked; a managed
// stack's stopped container is checked; a hostile agent only changes its
// own rows and cannot grow the database past the per-host cap.
func TestUpdatesCheckerEndToEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	N1, G1, B1 := sha("img-nginx-1"), sha("img-app-1"), sha("img-built")
	DN1, DN2 := sha("dig-nginx-1"), sha("dig-nginx-2")
	DG1, DG2, DEVIL := sha("dig-app-1"), sha("dig-app-2"), sha("dig-evil")
	shop := app(hexID("15"), "shop-app-1", "ghcr.io/acme/app:1", G1)
	shop.State = "exited"
	shop.Labels = map[string]string{stacks.LabelProject: "shop", stacks.LabelService: "app"}
	e := newUpEnv(t,
		app(hexID("11"), "hubweb", "nginx:1.27", N1),
		app(hexID("12"), "ghapp", "ghcr.io/acme/app:1", G1),
		app(hexID("13"), "pinned", "ghcr.io/acme/app@"+DG1, G1),
		app(hexID("14"), "built", "localbuild:dev", B1),
	)
	local := e.localE
	local.AddImage(img(N1, "nginx:1.27", "nginx@"+DN1))
	local.AddImage(img(G1, "ghcr.io/acme/app:1", "ghcr.io/acme/app@"+DG1))
	local.AddImage(img(B1, "localbuild:dev", ""))
	local.setDist("ghcr.io/acme/app:1", enginetest.DistributionAnswer{Digest: DG2})
	e.hubFake.SetManifest("library/nginx", "1.27", hubtest.Manifest{IndexDigest: DN2, ManifestDigest: sha("nginx-amd64")})

	// Saved logins: ghcr.io and priv.example:5000 unshared, shared.example:5000 shared.
	for _, r := range []map[string]any{
		{"name": "GitHub", "kind": "ghcr", "username": "gh-user", "password": "gh-pass", "shared": false},
		{"name": "Private", "kind": "v2", "address": "priv.example:5000", "username": "priv-user", "password": "priv-pass", "shared": false},
		{"name": "Shared", "kind": "v2", "address": "shared.example:5000", "username": "shared-user", "password": "shared-pass", "shared": true},
	} {
		if code := e.admin.json("POST", "/api/registries", r, nil); code != http.StatusCreated {
			t.Fatalf("add registry %v: %d", r["name"], code)
		}
	}
	createStack(t, e.admin, hosts.LocalID, "shop", "services:\n  app:\n    image: ghcr.io/acme/app:1\n", "", false)
	local.addContainers(shop) // its stopped container (deployed earlier)

	// Agent host alpha: the same Hub and ghcr images, a private registry
	// with only an unshared login, a registry with a shared login.
	P1, S1, DP1, DS1, DS2 := sha("img-priv"), sha("img-shared"), sha("dig-priv"), sha("dig-shared-1"), sha("dig-shared-2")
	selfA := hexID("a0")
	engA := startUEngine(t, "alpha", "ENGINE-ALPHA", agentSelf(selfA, sha("dp-agent")),
		app(hexID("21"), "ghapp", "ghcr.io/acme/app:1", G1), app(hexID("22"), "hubweb", "nginx:1.27", N1),
		app(hexID("23"), "priv", "priv.example:5000/team/x:1", P1), app(hexID("24"), "shared", "shared.example:5000/team/y:1", S1))
	engA.AddImage(img(N1, "nginx:1.27", "nginx@"+DN1))
	engA.AddImage(img(G1, "ghcr.io/acme/app:1", "ghcr.io/acme/app@"+DG1))
	engA.AddImage(img(P1, "priv.example:5000/team/x:1", "priv.example:5000/team/x@"+DP1))
	engA.AddImage(img(S1, "shared.example:5000/team/y:1", "shared.example:5000/team/y@"+DS1))
	engA.setDist("ghcr.io/acme/app:1", enginetest.DistributionAnswer{Digest: DG2})
	engA.setDist("priv.example:5000/team/x:1", enginetest.DistributionAnswer{Status: http.StatusUnauthorized, Message: "unauthorized: authentication required"})
	engA.setDist("shared.example:5000/team/y:1", enginetest.DistributionAnswer{Digest: DS2})
	idA, _ := e.addAgent("alpha", engA, selfA, "", nil)

	// Agent host evil: lies about ghcr.io/acme/app:1, answers a huge
	// descriptor, and lists far more images than the checker keeps.
	selfB := hexID("b0")
	X1 := sha("img-bad")
	evil := []enginetest.Container{agentSelf(selfB, sha("dp-agent")),
		app(hexID("31"), "ghapp", "ghcr.io/acme/app:1", G1), app(hexID("32"), "bad", "ghcr.io/acme/bad:1", X1)}
	for i := range 1100 {
		evil = append(evil, app(fmt.Sprintf("%064x", 0xf000+i), fmt.Sprintf("flood%04d", i),
			fmt.Sprintf("ghcr.io/evil/f%04d:1", i), sha(fmt.Sprintf("flood-%d", i))))
	}
	engB := startUEngine(t, "evil", "ENGINE-EVIL", evil...)
	engB.AddImage(img(G1, "ghcr.io/acme/app:1", "ghcr.io/acme/app@"+DG1))
	engB.AddImage(img(X1, "ghcr.io/acme/bad:1", "ghcr.io/acme/bad@"+sha("dig-bad")))
	engB.setDist("ghcr.io/acme/app:1", enginetest.DistributionAnswer{Digest: DEVIL})
	engB.setDist("ghcr.io/acme/bad:1", enginetest.DistributionAnswer{Body: `{"Descriptor":{"digest":"` + strings.Repeat("x", 2<<20) + `"}}`})
	idB, _ := e.addAgent("evil", engB, selfB, "", nil)

	carol := e.createUser("carol")
	grant(t, e.env, carol, hosts.LocalID)
	carolB := e.signIn("carol", testPassword)

	t.Run("a regular user cannot check every host", func(t *testing.T) {
		if code := carolB.json("POST", "/api/updates/check", nil, nil); code != http.StatusForbidden {
			t.Fatalf("POST /api/updates/check as a user: %d, want 403", code)
		}
	})

	if code := e.admin.json("POST", "/api/updates/check", nil, nil); code != http.StatusAccepted {
		t.Fatalf("check all: %d", code)
	}
	var sum updates.Summary
	eventually(t, 60*time.Second, "every host checked", func() bool {
		if code := e.admin.json("GET", "/api/updates/summary", nil, &sum); code != 200 {
			t.Fatalf("summary: %d", code)
		}
		done := 0
		for _, h := range sum.Hosts {
			if h.LastRun != nil && !h.Running {
				done++
			}
		}
		return done == 3
	})

	t.Run("local host", func(t *testing.T) {
		hu := hostUpdates(t, e.admin, hosts.LocalID)
		ng := target(t, hu, "docker.io/library/nginx:1.27", N1)
		if ng.Status != updates.StatusAvailable || ng.RemoteDigest != DN2 || ng.Source != updates.SourceHub {
			t.Fatalf("nginx: %+v", ng.Check)
		}
		gh := target(t, hu, "ghcr.io/acme/app:1", G1)
		if gh.Status != updates.StatusAvailable || gh.RemoteDigest != DG2 || gh.Source != updates.SourceEngine {
			t.Fatalf("ghcr app: %+v", gh.Check)
		}
		var managed bool
		for _, c := range gh.Containers {
			if c.Name == "shop-app-1" && c.Managed && c.Stack == "shop" && c.State == "exited" {
				managed = true
			}
		}
		if !managed {
			t.Fatalf("the managed stack's stopped container is not checked: %+v", gh.Containers)
		}
		for _, tg := range hu.Targets {
			switch {
			case strings.Contains(tg.ImageRef, "@sha256:"):
				if tg.Status != updates.StatusNotCheckable || !strings.Contains(tg.Reason, "pinned") {
					t.Errorf("pinned image: %+v", tg.Check)
				}
			case strings.Contains(tg.ImageRef, "localbuild"):
				if tg.Status != updates.StatusNotCheckable || !strings.Contains(tg.Reason, "built") {
					t.Errorf("built image: %+v", tg.Check)
				}
			}
		}
		// The engine was asked for ghcr only, with the unshared login (local host).
		for _, c := range local.DistCalls() {
			if strings.Contains(c.Ref, "nginx") || strings.Contains(c.Ref, "docker.io") {
				t.Errorf("the local engine was asked for a Docker Hub image: %+v", c)
			}
		}
		calls := distCallsOf(local, "ghcr.io/acme/app:1")
		if len(calls) != 1 || registryUser(t, calls[0].Auth) != "gh-user" {
			t.Fatalf("local ghcr calls: %+v", calls)
		}
	})

	t.Run("agent host: shared logins only", func(t *testing.T) {
		hu := hostUpdates(t, e.admin, idA)
		if tg := target(t, hu, "ghcr.io/acme/app:1", G1); tg.Status != updates.StatusAvailable || tg.RemoteDigest != DG2 {
			t.Errorf("ghcr app on alpha: %+v", tg.Check)
		}
		if tg := target(t, hu, "docker.io/library/nginx:1.27", N1); tg.Status != updates.StatusAvailable || tg.Source != updates.SourceHub {
			t.Errorf("nginx on alpha: %+v", tg.Check)
		}
		if tg := target(t, hu, "priv.example:5000/team/x:1", P1); tg.Status != updates.StatusError || !strings.Contains(tg.Reason, "not shared") {
			t.Errorf("private registry with an unshared login on alpha: %+v", tg.Check)
		}
		if tg := target(t, hu, "shared.example:5000/team/y:1", S1); tg.Status != updates.StatusAvailable || tg.RemoteDigest != DS2 {
			t.Errorf("shared registry on alpha: %+v", tg.Check)
		}
		for ref, user := range map[string]string{"ghcr.io/acme/app:1": "", "priv.example:5000/team/x:1": "", "shared.example:5000/team/y:1": "shared-user"} {
			calls := distCallsOf(engA, ref)
			if len(calls) == 0 {
				t.Errorf("alpha's engine was not asked for %s", ref)
			}
			for _, c := range calls {
				if got := registryUser(t, c.Auth); got != user {
					t.Errorf("alpha's engine got login %q for %s, want %q", got, ref, user)
				}
			}
		}
		for _, c := range engA.DistCalls() {
			if strings.Contains(c.Ref, "nginx") {
				t.Errorf("alpha's engine was asked for a Docker Hub image: %+v", c)
			}
		}
	})

	t.Run("Docker Hub: HEAD only, one request for both hosts", func(t *testing.T) {
		if m := e.hubFake.Methods(); !slices.Equal(m, []string{http.MethodHead}) {
			t.Fatalf("manifest methods: %v", m)
		}
		n := 0
		for _, r := range e.hubFake.Requests() {
			if r.Path == "/v2/library/nginx/manifests/1.27" && r.Auth == "bearer" {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("signed manifest HEADs for library/nginx:1.27: %d, want 1 (shared by both hosts)", n)
		}
	})

	t.Run("a hostile agent changes only its own rows", func(t *testing.T) {
		hu := hostUpdates(t, e.admin, idB)
		if tg := target(t, hu, "ghcr.io/acme/app:1", G1); tg.RemoteDigest != DEVIL {
			t.Errorf("evil's own row: %+v", tg.Check)
		}
		if tg := target(t, hu, "ghcr.io/acme/bad:1", X1); tg.Status != updates.StatusError {
			t.Errorf("a huge descriptor: %+v", tg.Check)
		}
		for _, h := range []string{hosts.LocalID, idA} {
			if tg := target(t, hostUpdates(t, e.admin, h), "ghcr.io/acme/app:1", G1); tg.RemoteDigest != DG2 {
				t.Errorf("host %s took evil's digest: %+v", h, tg.Check)
			}
		}
		rows, err := e.st.Checks(ctx, idB)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) > 1000 {
			t.Fatalf("evil grew the database to %d rows", len(rows))
		}
		if len(rows) < 500 {
			t.Fatalf("only %d rows for evil: the flood was not checked as expected", len(rows))
		}
		other, err := e.st.Checks(ctx, hosts.LocalID)
		if err != nil {
			t.Fatal(err)
		}
		if len(other) != 4 {
			t.Fatalf("local rows: %d, want 4", len(other))
		}
	})

	t.Run("users see only their hosts", func(t *testing.T) {
		var s updates.Summary
		if code := carolB.json("GET", "/api/updates/summary", nil, &s); code != 200 {
			t.Fatalf("summary as carol: %d", code)
		}
		if len(s.Hosts) != 1 || s.Hosts[0].HostID != hosts.LocalID {
			t.Fatalf("carol's summary: %+v", s.Hosts)
		}
		for _, p := range []string{"/api/hosts/" + idB + "/updates", "/api/hosts/" + idA + "/updates/jobs"} {
			if code := carolB.json("GET", p, nil, nil); code != http.StatusNotFound {
				t.Errorf("GET %s as carol: %d, want 404", p, code)
			}
		}
		if code := carolB.json("POST", "/api/hosts/"+idA+"/updates/check", nil, nil); code != http.StatusNotFound {
			t.Errorf("check alpha as carol: %d, want 404", code)
		}
	})
}

// TestUpdatesApplyEndToEnd: container update, automatic rollback to the
// same container, manual rollback, Update all stopping at the first
// failure, a stack update on an agent host with the no-pull redeploy and
// its rollbacks, and who may do what.
func TestUpdatesApplyEndToEnd(t *testing.T) {
	t.Parallel()
	const web = "ghcr.io/acme/web:1"
	W1, W2, W3 := sha("web-1"), sha("web-2"), sha("web-3")
	DW1, DW2, DW3 := sha("dig-web-1"), sha("dig-web-2"), sha("dig-web-3")
	e := newUpEnv(t, app(hexID("41"), "web", web, W1))
	local := e.localE
	local.AddImage(img(W1, web, "ghcr.io/acme/web@"+DW1))
	local.publish(DW2, enginetest.Image{ID: W2, Labels: map[string]string{}})
	local.publish(DW3, enginetest.Image{ID: W3, Labels: map[string]string{}})
	local.setHealth(W2, "healthy")
	local.setHealth(W3, "unhealthy")
	local.setDist(web, enginetest.DistributionAnswer{Digest: DW2})

	// Agent host alpha with a two-service stack.
	const shopRef, dbRef = "ghcr.io/acme/shop:1", "ghcr.io/acme/db:1"
	S1, S2, S3, D1 := sha("shop-1"), sha("shop-2"), sha("shop-3"), sha("db-1")
	DS1, DS2, DS3, DD1 := sha("dig-shop-1"), sha("dig-shop-2"), sha("dig-shop-3"), sha("dig-db-1")
	selfA := hexID("a1")
	engA := startUEngine(t, "alpha", "ENGINE-ALPHA", agentSelf(selfA, sha("dp-agent")))
	engA.AddImage(img(S1, shopRef, "ghcr.io/acme/shop@"+DS1))
	engA.AddImage(img(D1, dbRef, "ghcr.io/acme/db@"+DD1))
	engA.publish(DS2, enginetest.Image{ID: S2, Labels: map[string]string{}})
	engA.publish(DS3, enginetest.Image{ID: S3, Labels: map[string]string{}})
	engA.setHealth(S2, "healthy")
	engA.setHealth(S3, "unhealthy")
	engA.setDist(shopRef, enginetest.DistributionAnswer{Digest: DS2})
	engA.setDist(dbRef, enginetest.DistributionAnswer{Digest: DD1})
	runnerA := &stackstest.FakeRunner{OnDeploy: (&stackstest.Compose{API: e.client(engA)}).Deploy}
	idA, _ := e.addAgent("alpha", engA, selfA, "", runnerA)

	alice, bob := e.createUser("alice"), e.createUser("bob")
	grant(t, e.env, alice, hosts.LocalID, idA)
	grant(t, e.env, bob, hosts.LocalID)
	aliceB, bobB := e.signIn("alice", testPassword), e.signIn("bob", testPassword)

	noOld := func(t *testing.T, u *uEngine) {
		t.Helper()
		for _, c := range u.Containers() {
			if strings.Contains(c.Name, "-bs-old-") {
				t.Fatalf("an old container is left: %s (%s)", c.Name, c.State)
			}
		}
	}

	var webAfterUpdate string
	t.Run("container update as a user with host access", func(t *testing.T) {
		tg := target(t, e.checkNow(aliceB, hosts.LocalID), web, W1)
		if tg.Status != updates.StatusAvailable || tg.RemoteDigest != DW2 {
			t.Fatalf("before: %+v", tg.Check)
		}
		j := waitJob(t, aliceB, startJob(t, aliceB, "POST", "/api/hosts/local/containers/web/update", map[string]string{"digest": DW2}), time.Minute)
		if j.Status != updates.JobDone {
			t.Fatalf("update: %s", jobText(j))
		}
		c := local.mustContainer(t, "web")
		if c.ID == hexID("41") || c.ImageID != W2 || c.State != "running" {
			t.Fatalf("web after the update: %s on %s, %s", c.ID, c.ImageID, c.State)
		}
		webAfterUpdate = c.ID
		if !slices.Contains(local.Pulls(), "ghcr.io/acme/web@"+DW2) {
			t.Fatalf("not pulled by digest: %v", local.Pulls())
		}
		if got := local.tagOf(web); got != W2 {
			t.Fatalf("%s points to %s, want W2", web, got)
		}
		if got := local.tagOf("boxship-rollback:c.web"); got != W1 {
			t.Fatalf("rollback pin points to %q, want W1", got)
		}
		// The job's own refresh of the host's rows is a Check now, refused
		// within a minute of the last one; check again to see the new row.
		after := target(t, e.checkNow(aliceB, hosts.LocalID), web, W2)
		if after.Rollback == nil || after.Rollback.OldImageID != W1 {
			t.Fatalf("no manual rollback offered after the update: %+v", after)
		}
		noOld(t, local)
	})

	t.Run("an unhealthy new version rolls back to the same container", func(t *testing.T) {
		local.setDist(web, enginetest.DistributionAnswer{Digest: DW3})
		j := waitJob(t, aliceB, startJob(t, aliceB, "POST", "/api/hosts/local/containers/web/update", map[string]string{"digest": DW3}), time.Minute)
		if j.Status != updates.JobRolledBack {
			t.Fatalf("update to an unhealthy image: %s", jobText(j))
		}
		c := local.mustContainer(t, "web")
		if c.ID != webAfterUpdate || c.ImageID != W2 || c.State != "running" {
			t.Fatalf("web after the rollback: %s on %s (%s), want the same container %s on W2", c.ID, c.ImageID, c.State, webAfterUpdate)
		}
		if got := local.tagOf(web); got != W2 {
			t.Fatalf("%s points to %s after the rollback, want W2", web, got)
		}
		noOld(t, local)
	})

	t.Run("manual rollback", func(t *testing.T) {
		j := waitJob(t, aliceB, startJob(t, aliceB, "POST", "/api/hosts/local/containers/web/rollback", nil), time.Minute)
		if j.Status != updates.JobDone {
			t.Fatalf("rollback: %s", jobText(j))
		}
		c := local.mustContainer(t, "web")
		if c.ImageID != W1 || c.State != "running" {
			t.Fatalf("web after the manual rollback: %s (%s)", c.ImageID, c.State)
		}
		if got := local.tagOf(web); got != W1 {
			t.Fatalf("%s points to %s after the manual rollback, want W1", web, got)
		}
		ign, err := e.st.Ignored(context.Background(), hosts.LocalID)
		if err != nil {
			t.Fatal(err)
		}
		if !ign[[2]string{web, DW2}] {
			t.Fatalf("the rolled-back digest is not ignored: %v", ign)
		}
		local.setDist(web, enginetest.DistributionAnswer{Digest: DW2})
		if tg := target(t, e.checkNow(aliceB, hosts.LocalID), web, W1); tg.Status != updates.StatusIgnored {
			t.Fatalf("after a manual rollback the same version shows %s", tg.Status)
		}
		noOld(t, local)
	})

	t.Run("Update all stops at the first failure", func(t *testing.T) {
		local.addContainers(app(hexID("42"), "aaa", web, W1), app(hexID("43"), "bbb", web, W1))
		local.setDist(web, enginetest.DistributionAnswer{Digest: DW3})
		if tg := target(t, e.checkNow(aliceB, hosts.LocalID), web, W1); tg.Status != updates.StatusAvailable || len(tg.Containers) != 3 {
			t.Fatalf("before Update all: %+v", tg)
		}
		j := waitJob(t, aliceB, startJob(t, aliceB, "POST", "/api/hosts/local/updates/all", nil), 2*time.Minute)
		if j.Status == updates.JobDone || len(j.Items) != 3 {
			t.Fatalf("Update all: %s", jobText(j))
		}
		want := []updates.JobStatus{updates.JobRolledBack, updates.JobSkipped, updates.JobSkipped}
		for i, it := range j.Items {
			if it.Target != []string{"aaa", "bbb", "web"}[i] || it.Status != want[i] {
				t.Fatalf("Update all items: %s", jobText(j))
			}
		}
		for name, id := range map[string]string{"aaa": hexID("42"), "bbb": hexID("43")} {
			if c := local.mustContainer(t, name); c.ID != id || c.ImageID != W1 || c.State != "running" {
				t.Fatalf("%s after Update all: %s on %s (%s)", name, c.ID, c.ImageID, c.State)
			}
		}
		noOld(t, local)
	})

	var stackJob string
	t.Run("stack update on an agent host redeploys without pulling", func(t *testing.T) {
		labels := func(svc, imageID string) map[string]string {
			return map[string]string{stacks.LabelProject: "shop", stacks.LabelService: svc, stackstest.ComposeImageLabel: imageID}
		}
		appC, dbC := app(hexID("51"), "shop-app-1", shopRef, S1), app(hexID("52"), "shop-db-1", dbRef, D1)
		appC.Labels, dbC.Labels = labels("app", S1), labels("db", D1)
		compose := "services:\n  app:\n    image: " + shopRef + "\n    pull_policy: always\n  db:\n    image: " + dbRef + "\n"
		createStack(t, aliceB, idA, "shop", compose, "", false)
		engA.addContainers(appC, dbC) // what the first deploy's `up` makes
		stackOp(t, aliceB, "POST", "/api/hosts/"+idA+"/stacks/shop/deploy", "")
		if tg := target(t, e.checkNow(aliceB, idA), shopRef, S1); tg.Status != updates.StatusAvailable {
			t.Fatalf("shop app before: %+v", tg.Check)
		}
		stackJob = startJob(t, aliceB, "POST", "/api/hosts/"+idA+"/stacks/shop/update", nil)
		if j := waitJob(t, aliceB, stackJob, time.Minute); j.Status != updates.JobDone {
			t.Fatalf("stack update: %s", jobText(j))
		}
		if c := engA.mustContainer(t, "shop-app-1"); c.ImageID != S2 || c.State != "running" {
			t.Fatalf("shop app after the update: %s (%s)", c.ImageID, c.State)
		}
		if c := engA.mustContainer(t, "shop-db-1"); c.ID != hexID("52") || c.ImageID != D1 {
			t.Fatalf("shop db was recreated: %s on %s", c.ID, c.ImageID)
		}
		deploys := runnerA.CallsOf("deploy")
		if last := deploys[len(deploys)-1].Deploy; !last.NoPull || last.Pull {
			t.Fatalf("the update's redeploy: pull=%t noPull=%t", last.Pull, last.NoPull)
		}
		if !slices.Contains(engA.Pulls(), "ghcr.io/acme/shop@"+DS2) {
			t.Fatalf("not pulled by digest on the agent host: %v", engA.Pulls())
		}
	})

	t.Run("an unhealthy stack update puts the services back", func(t *testing.T) {
		engA.setDist(shopRef, enginetest.DistributionAnswer{Digest: DS3})
		if tg := target(t, e.checkNow(aliceB, idA), shopRef, S2); tg.Status != updates.StatusAvailable || tg.RemoteDigest != DS3 {
			t.Fatalf("shop app before: %+v", tg.Check)
		}
		n := len(runnerA.CallsOf("deploy"))
		j := waitJob(t, aliceB, startJob(t, aliceB, "POST", "/api/hosts/"+idA+"/stacks/shop/update", nil), time.Minute)
		if j.Status != updates.JobRolledBack {
			t.Fatalf("stack update to an unhealthy image: %s", jobText(j))
		}
		if c := engA.mustContainer(t, "shop-app-1"); c.ImageID != S2 || c.State != "running" {
			t.Fatalf("shop app after the rollback: %s (%s)", c.ImageID, c.State)
		}
		if c := engA.mustContainer(t, "shop-db-1"); c.ID != hexID("52") {
			t.Fatalf("shop db was recreated: %s", c.ID)
		}
		if got := engA.tagOf(shopRef); got != S2 {
			t.Fatalf("%s points to %s, want S2", shopRef, got)
		}
		for _, c := range runnerA.CallsOf("deploy")[n:] {
			if !c.Deploy.NoPull || c.Deploy.Pull {
				t.Fatalf("a rollback redeploy may pull: %+v", c.Deploy)
			}
		}
		noOld(t, engA)
	})

	t.Run("stack rollback", func(t *testing.T) {
		j := waitJob(t, aliceB, startJob(t, aliceB, "POST", "/api/hosts/"+idA+"/stacks/shop/rollback", nil), time.Minute)
		if j.Status != updates.JobDone {
			t.Fatalf("stack rollback: %s", jobText(j))
		}
		if c := engA.mustContainer(t, "shop-app-1"); c.ImageID != S1 || c.State != "running" {
			t.Fatalf("shop app after the stack rollback: %s (%s)", c.ImageID, c.State)
		}
		if got := engA.tagOf(shopRef); got != S1 {
			t.Fatalf("%s points to %s, want S1", shopRef, got)
		}
	})

	t.Run("access", func(t *testing.T) {
		// bob has no access to alpha: its routes and jobs do not exist for him.
		for _, r := range []struct{ method, path string }{
			{"GET", "/api/updates/jobs/" + stackJob},
			{"GET", "/api/hosts/" + idA + "/updates"},
			{"GET", "/api/hosts/" + idA + "/updates/jobs"},
			{"POST", "/api/hosts/" + idA + "/updates/check"},
			{"POST", "/api/hosts/" + idA + "/updates/all"},
			{"POST", "/api/hosts/" + idA + "/stacks/shop/update"},
			{"POST", "/api/hosts/" + idA + "/stacks/shop/rollback"},
			{"POST", "/api/hosts/" + idA + "/containers/shop-app-1/rollback"},
		} {
			var in any
			if r.method == "POST" {
				in = map[string]any{}
			}
			if code := bobB.json(r.method, r.path, in, nil); code != http.StatusNotFound {
				t.Errorf("%s %s as bob: %d, want 404", r.method, r.path, code)
			}
		}
		if code := bobB.json("POST", "/api/hosts/"+idA+"/containers/shop-app-1/update", map[string]string{"digest": DS2}, nil); code != http.StatusNotFound {
			t.Errorf("container update on alpha as bob: %d, want 404", code)
		}
		// Local jobs are visible to every user with access to the local host.
		jobs := []updates.Job{}
		if code := bobB.json("GET", "/api/hosts/local/updates/jobs", nil, &jobs); code != 200 || len(jobs) == 0 {
			t.Fatalf("local jobs as bob: %d, %d jobs", code, len(jobs))
		}
		if code := bobB.json("GET", "/api/updates/jobs/"+jobs[0].ID, nil, nil); code != 200 {
			t.Errorf("a local job as bob: %d", code)
		}
		// BoxShip's own updates and the global check are admin only.
		for _, r := range []struct {
			method, path string
			body         any
		}{
			{"GET", "/api/system/update", nil},
			{"POST", "/api/system/update/check", nil},
			{"POST", "/api/system/update", map[string]string{"digest": sha("x")}},
			{"POST", "/api/hosts/" + idA + "/agent/update", map[string]string{}},
			{"POST", "/api/agents/update", nil},
			{"POST", "/api/updates/check", nil},
		} {
			if code := aliceB.json(r.method, r.path, r.body, nil); code != http.StatusForbidden {
				t.Errorf("%s %s as alice: %d, want 403", r.method, r.path, code)
			}
		}
	})
}

// TestUpdatesRestartRecovery: the server stops while an update waits for
// the new container's health. When the new container died meanwhile, the
// restarted server restores the old one (same ID) and puts the tag back;
// when it still runs, the job explains how to keep it or go back.
func TestUpdatesRestartRecovery(t *testing.T) {
	t.Parallel()
	const ref = "ghcr.io/acme/slow:1"
	R1, R2, DR1, DR2 := sha("slow-1"), sha("slow-2"), sha("dig-slow-1"), sha("dig-slow-2")
	// Two containers: a stopped server leaves its in-process locks behind
	// in this test process (a real restart does not), so each case updates
	// its own container.
	orig, orig2 := hexID("61"), hexID("62")
	e := newUpEnv(t, app(orig, "slow", ref, R1), app(orig2, "slow2", ref, R1))
	e.setMu.Lock()
	e.set.UpdatesHealthSeconds = 300
	e.setMu.Unlock()
	local := e.localE
	local.AddImage(img(R1, ref, "ghcr.io/acme/slow@"+DR1))
	local.publish(DR2, enginetest.Image{ID: R2, Labels: map[string]string{}})
	local.setHealth(R2, "starting") // never healthy
	local.setDist(ref, enginetest.DistributionAnswer{Digest: DR2})

	// interrupt starts an update, waits until it waits for the new
	// container's health, and kills the server.
	interrupt := func(t *testing.T, name string) (jobID, newID string) {
		t.Helper()
		jobID = startJob(t, e.admin, "POST", "/api/hosts/local/containers/"+name+"/update", map[string]string{"digest": DR2})
		eventually(t, 30*time.Second, "the new container waits for its health", func() bool {
			c, ok := local.container(name)
			if !ok || c.ImageID != R2 || c.State != "running" {
				return false
			}
			newID = c.ID
			for _, o := range local.Containers() {
				if strings.HasPrefix(o.Name, name+"-bs-old-") {
					return true
				}
			}
			return false
		})
		time.Sleep(200 * time.Millisecond)
		e.kill()
		return jobID, newID
	}
	recovered := func(t *testing.T, jobID, text string) updates.Job {
		t.Helper()
		var j updates.Job
		eventually(t, 30*time.Second, "the interrupted job is explained", func() bool {
			if code := e.admin.json("GET", "/api/updates/jobs/"+jobID, nil, &j); code != 200 {
				t.Fatalf("job: %d", code)
			}
			return strings.Contains(j.Error, text)
		})
		if j.Status != updates.JobInterrupted {
			t.Fatalf("recovered job: %s", jobText(j))
		}
		return j
	}

	t.Run("the new container died: the old one is restored", func(t *testing.T) {
		jobID, newID := interrupt(t, "slow")
		local.setContainer(newID, func(c *enginetest.Container) { c.State, c.ExitCode = "exited", 137 })
		e.start()
		recovered(t, jobID, "was restored")
		c := local.mustContainer(t, "slow")
		if c.ID != orig || c.ImageID != R1 || c.State != "running" {
			t.Fatalf("slow after recovery: %s on %s (%s), want %s on R1 running", c.ID, c.ImageID, c.State, orig)
		}
		if got := local.tagOf(ref); got != R1 {
			t.Fatalf("%s points to %s after recovery, want R1", ref, got)
		}
		for _, o := range local.Containers() {
			if o.ID == newID || strings.Contains(o.Name, "-bs-old-") {
				t.Fatalf("left over after recovery: %s (%s)", o.Name, o.ID)
			}
		}
		// The admin's session survived the restart (it is in the database).
		if code := e.admin.json("GET", "/api/auth/me", nil, nil); code != 200 {
			t.Fatalf("session after restart: %d", code)
		}
	})

	t.Run("the new container runs: the job says how to keep it or go back", func(t *testing.T) {
		jobID, newID := interrupt(t, "slow2")
		e.start()
		j := recovered(t, jobID, "To go back")
		if c := local.mustContainer(t, "slow2"); c.ID != newID || c.State != "running" {
			t.Fatalf("slow after recovery: %s (%s), want the new container left alone", c.ID, c.State)
		}
		kept := false
		for _, o := range local.Containers() {
			if o.ID == orig2 && strings.HasPrefix(o.Name, "slow2-bs-old-") && strings.Contains(j.Error, o.Name) {
				kept = true
			}
		}
		if !kept {
			t.Fatalf("the previous container is not kept under the name the job gives: %s; containers %v", j.Error, local.names())
		}
	})
}

// agentProc runs the agent of one host the way its container would: a
// new agent process when a BoxShip agent container starts (unless
// its image is scripted unhealthy), the process stops with its container.
type agentProc struct {
	e       *upEnv
	name    string
	token   string
	dataDir string
	eng     *uEngine

	mu     sync.Mutex
	cur    *runningAgent
	selfID string
}

func (p *agentProc) startFor(c enginetest.Container) {
	p.eng.pmu.Lock()
	h := p.eng.health[c.ImageID]
	p.eng.pmu.Unlock()
	if c.Name != "boxship-agent" || h == "unhealthy" || h == "exit" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur != nil && p.selfID == c.ID {
		return
	}
	if p.cur != nil {
		p.cur.stop(p.e.t)
	}
	p.cur = p.e.startAgent(p.name, p.token, &xEngine{Engine: p.eng.Engine, Sock: p.eng.Sock}, c.ID, p.dataDir,
		func(a *agent.Agent) { a.Stacks = &stackstest.FakeRunner{} })
	p.selfID = c.ID
}

func (p *agentProc) stopFor(c enginetest.Container) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur != nil && p.selfID == c.ID {
		p.cur.stop(p.e.t)
		p.cur, p.selfID = nil, ""
	}
}

// TestSelfUpdateEndToEnd: agents are updated through their tunnels by the
// real updater helper on their own hosts (Update all agents stops at the
// first agent whose new container is unhealthy, and that one is restored);
// then the server updates itself: the helper recreates its container with
// the same configuration and compose labels, the restarted server finishes
// the job from the helper's log, and a broken release rolls back to the
// same container.
func TestSelfUpdateEndToEnd(t *testing.T) {
	t.Parallel()
	DP1, DP2, DP3, DP4 := sha("dp-1.0.0"), sha("dp-1.1.0"), sha("dp-1.2.0"), sha("dp-1.3.0")
	Dv1, Dv2, Dv3, Dv4 := sha("dig-dp-1.0.0"), sha("dig-dp-1.1.0"), sha("dig-dp-1.2.0"), sha("dig-dp-1.3.0")
	selfS := hexID("70")
	server := enginetest.Container{ID: selfS, Name: selfName, Image: dpRef, ImageID: DP2, State: "running",
		Labels: map[string]string{
			stacks.LabelProject: "dp", stacks.LabelService: "boxship", stackstest.ComposeImageLabel: DP2,
			"com.docker.compose.config-hash": "abc123",
		},
		HostConfig: json.RawMessage(`{"Binds":["/srv/dp/data:/data","/var/run/docker.sock:/var/run/docker.sock"],` +
			`"ReadonlyRootfs":true,"CapDrop":["ALL"],"CapAdd":["CHOWN","SETUID","SETGID"],"SecurityOpt":["no-new-privileges:true"]}`),
	}
	e := newUpEnv(t, server)
	e.version = "1.1.0"
	e.restart() // the server now knows it runs in selfS, as version 1.1.0
	local := e.localE
	dp2 := dpImage(DP2, Dv2, "1.1.0")
	dp2.RepoTags = []string{dpRef}
	local.AddImage(dp2)
	local.publish(Dv3, dpImage(DP3, Dv3, "1.2.0"))
	local.publish(Dv4, dpImage(DP4, Dv4, "1.3.0"))
	local.setHealth(DP3, "healthy")
	local.setHealth(DP4, "unhealthy")
	local.setDist(dpRef, enginetest.DistributionAnswer{Digest: Dv3})

	// Three agents on 1.0.0. On bravo's host the new version is unhealthy.
	procs := map[string]*agentProc{}
	ids := map[string]string{}
	for i, name := range []string{"alpha", "bravo", "charlie"} {
		self := hexID(fmt.Sprintf("8%d", i))
		eng := startUEngine(t, name, "ENGINE-"+strings.ToUpper(name), agentSelf(self, DP1))
		dp1 := dpImage(DP1, Dv1, "1.0.0")
		dp1.RepoTags = []string{dpRef}
		eng.AddImage(dp1)
		eng.publish(Dv2, dpImage(DP2, Dv2, "1.1.0"))
		if name == "bravo" {
			eng.setHealth(DP2, "unhealthy")
		}
		p := &agentProc{e: e, name: name, dataDir: t.TempDir(), eng: eng}
		ids[name], p.token = e.addHost(name)
		p.startFor(agentSelf(self, DP1))
		e.waitHost(ids[name], "online with its container confirmed", func(h hosts.Host, ok bool) bool {
			return ok && h.Status == hosts.Online && h.SelfContainerID == self
		})
		eng.hooks(p.startFor, p.stopFor)
		procs[name] = p
	}

	var st selfupdate.SystemUpdate
	if code := e.admin.json("GET", "/api/system/update", nil, &st); code != 200 {
		t.Fatalf("system update status: %d", code)
	}
	if !st.Supported || st.Current.Version != "1.1.0" || st.Current.Digest != Dv2 || len(st.Agents) != 3 {
		t.Fatalf("status: %+v", st)
	}
	for _, a := range st.Agents {
		if !a.CanUpdate {
			t.Fatalf("agent %s cannot be updated: %s", a.Name, a.Reason)
		}
	}

	agentRuns := func(t *testing.T, name, imageID string) enginetest.Container {
		t.Helper()
		c := procs[name].eng.mustContainer(t, "boxship-agent")
		if c.ImageID != imageID || c.State != "running" {
			t.Fatalf("%s's agent container: %s (%s)", name, c.ImageID, c.State)
		}
		e.waitHost(ids[name], "back online with its container", func(h hosts.Host, ok bool) bool {
			return ok && h.Status == hosts.Online && h.SelfContainerID == c.ID
		})
		for _, o := range procs[name].eng.Containers() {
			if o.Labels["boxship.helper"] != "" || strings.Contains(o.Name, "-bs-old-") {
				t.Fatalf("left on %s: %s (%s)", name, o.Name, o.State)
			}
		}
		if got := procs[name].eng.tagOf(dpRef); got != imageID {
			t.Fatalf("%s on %s points to %s", dpRef, name, got)
		}
		return c
	}

	t.Run("Update all agents stops at the first unhealthy agent", func(t *testing.T) {
		bravoBefore := procs["bravo"].eng.mustContainer(t, "boxship-agent").ID
		j := waitJob(t, e.admin, startJob(t, e.admin, "POST", "/api/agents/update", nil), 3*time.Minute)
		if j.Status != updates.JobRolledBack || len(j.Items) != 3 {
			t.Fatalf("update all agents: %s", jobText(j))
		}
		want := map[string]updates.JobStatus{"alpha": updates.JobDone, "bravo": updates.JobRolledBack, "charlie": updates.JobSkipped}
		for _, it := range j.Items {
			if want[it.Target] != it.Status {
				t.Fatalf("items: %s", jobText(j))
			}
		}
		agentRuns(t, "alpha", DP2)
		if c := agentRuns(t, "bravo", DP1); c.ID != bravoBefore {
			t.Fatalf("bravo's agent container is %s, want the same %s", c.ID, bravoBefore)
		}
		agentRuns(t, "charlie", DP1)
		if len(local.helperRequests()) != 0 {
			t.Fatal("an agent's updater was created on the server's engine")
		}
		if len(procs["alpha"].eng.helperRequests()) != 1 || len(procs["bravo"].eng.helperRequests()) != 1 ||
			len(procs["charlie"].eng.helperRequests()) != 0 {
			t.Fatal("the updaters were not created on the agents' own hosts")
		}
	})

	t.Run("update one agent", func(t *testing.T) {
		j := waitJob(t, e.admin, startJob(t, e.admin, "POST", "/api/hosts/"+ids["charlie"]+"/agent/update", nil), 2*time.Minute)
		if j.Status != updates.JobDone {
			t.Fatalf("update charlie: %s", jobText(j))
		}
		agentRuns(t, "charlie", DP2)
	})

	// offered checks for a new version and waits until it is downloaded.
	offered := func(t *testing.T, version, digest string) {
		t.Helper()
		if code := e.admin.json("POST", "/api/system/update/check", nil, nil); code != http.StatusOK && code != http.StatusAccepted {
			t.Fatalf("check for a new version: %d", code)
		}
		eventually(t, 30*time.Second, "version "+version+" downloaded", func() bool {
			var s selfupdate.SystemUpdate
			e.admin.json("GET", "/api/system/update", nil, &s)
			return s.Available != nil && s.Available.Version == version && s.Available.Digest == digest && s.Available.Downloaded
		})
	}
	// serverUpdate updates the server to digest, waits for the helper to
	// exit and restarts the server (the new or the restored container).
	serverUpdate := func(t *testing.T, digest string) updates.Job {
		t.Helper()
		n := len(local.helperRequests())
		jobID := startJob(t, e.admin, "POST", "/api/system/update", map[string]string{"digest": digest})
		eventually(t, 2*time.Minute, "the updater has exited", func() bool {
			if len(local.helperRequests()) == n {
				return false
			}
			for _, c := range local.Containers() {
				if c.Labels["boxship.helper"] == selfupdate.HelperLabelValue && c.State == "exited" {
					return true
				}
			}
			return false
		})
		e.restart()
		return waitJob(t, e.admin, jobID, time.Minute)
	}

	var serverAfter string
	t.Run("server update", func(t *testing.T) {
		offered(t, "1.2.0", Dv3)
		e.version = "1.2.0"
		j := serverUpdate(t, Dv3)
		if j.Status != updates.JobDone {
			t.Fatalf("server update: %s", jobText(j))
		}
		c := local.mustContainer(t, selfName)
		serverAfter = c.ID
		if c.ID == selfS || c.ImageID != DP3 || c.State != "running" {
			t.Fatalf("server container: %s on %s (%s)", c.ID, c.ImageID, c.State)
		}
		for k, v := range map[string]string{stacks.LabelProject: "dp", stacks.LabelService: "boxship",
			stackstest.ComposeImageLabel: DP3, "com.docker.compose.config-hash": "abc123"} {
			if c.Labels[k] != v {
				t.Errorf("label %s = %q, want %q", k, c.Labels[k], v)
			}
		}
		var hc struct {
			Binds          []string
			ReadonlyRootfs bool
			CapDrop        []string
			SecurityOpt    []string
		}
		_ = json.Unmarshal(c.HostConfig, &hc)
		if !slices.Equal(hc.Binds, []string{"/srv/dp/data:/data", "/var/run/docker.sock:/var/run/docker.sock"}) ||
			!hc.ReadonlyRootfs || !slices.Equal(hc.CapDrop, []string{"ALL"}) || !slices.Contains(hc.SecurityOpt, "no-new-privileges:true") {
			t.Errorf("the new container's host config changed: %s", c.HostConfig)
		}
		if got := local.tagOf(dpRef); got != DP3 {
			t.Errorf("%s points to %s, want DP3", dpRef, got)
		}
		if got := local.tagOf("boxship-rollback:server"); got != DP2 {
			t.Errorf("boxship-rollback:server points to %q, want DP2", got)
		}
		if bs, _ := filepath.Glob(filepath.Join(e.dir, "backups", "backup-1.1.0-to-1.2.0-*.db")); len(bs) != 1 {
			t.Errorf("pre-update backups: %v", bs)
		} else if fi, err := os.Stat(bs[0]); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("backup %s: %v %v", bs[0], fi.Mode(), err)
		}
		// The job is finished before the updater container is removed
		// (selfupdate.collect), so give the removal a moment.
		var left []string
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			left = left[:0]
			for _, o := range local.Containers() {
				if o.Labels["boxship.helper"] != "" || strings.Contains(o.Name, "-bs-old-") {
					left = append(left, o.Name+" ("+o.State+")")
				}
			}
			if len(left) == 0 || time.Now().After(deadline) {
				break
			}
		}
		if len(left) > 0 {
			t.Errorf("left on the server's host: %v", left)
		}
		// The restarted server (same database: the admin's session is still
		// valid, waitJob used it) recorded the rollback.
		rbs, err := e.st.Rollbacks(context.Background(), hosts.LocalID)
		if err != nil || len(rbs) != 1 || rbs[0].Kind != store.RollbackServer || rbs[0].OldImageID != DP2 || rbs[0].NewImageID != DP3 {
			t.Errorf("rollback records: %+v %v", rbs, err)
		}

		// The helper ran the server's current image, locked down.
		var req struct {
			Image      string
			Entrypoint []string
			Cmd        []string
			User       string
			HostConfig struct {
				NetworkMode    string
				ReadonlyRootfs bool
				CapDrop        []string
				CapAdd         []string
				GroupAdd       []string
				SecurityOpt    []string
				Binds          []string
				Mounts         []struct{ Type, Source, Target string }
			}
		}
		reqs := local.helperRequests()
		if err := json.Unmarshal(reqs[len(reqs)-1], &req); err != nil {
			t.Fatal(err)
		}
		h := req.HostConfig
		var binds []string
		for _, m := range h.Mounts {
			if m.Type == "bind" {
				binds = append(binds, m.Source+":"+m.Target)
			}
		}
		binds = append(binds, h.Binds...)
		if req.Image != DP2 || !slices.Equal(req.Entrypoint, []string{"/usr/local/bin/boxship"}) || len(req.Cmd) == 0 ||
			req.Cmd[0] != selfupdate.Subcommand || req.User != "0:0" || h.NetworkMode != "none" || !h.ReadonlyRootfs ||
			!slices.Equal(h.CapDrop, []string{"ALL"}) || len(h.CapAdd) != 0 || !slices.Equal(h.GroupAdd, []string{"998"}) ||
			!slices.Contains(h.SecurityOpt, "no-new-privileges:true") ||
			!slices.Equal(binds, []string{"/var/run/docker.sock:/var/run/docker.sock"}) {
			t.Errorf("helper request: %s", reqs[len(reqs)-1])
		}
	})

	t.Run("a broken release rolls back to the same container", func(t *testing.T) {
		local.setDist(dpRef, enginetest.DistributionAnswer{Digest: Dv4})
		offered(t, "1.3.0", Dv4)
		j := serverUpdate(t, Dv4)
		if j.Status != updates.JobRolledBack {
			t.Fatalf("broken release: %s", jobText(j))
		}
		c := local.mustContainer(t, selfName)
		if c.ID != serverAfter || c.ImageID != DP3 || c.State != "running" {
			t.Fatalf("server container after the rollback: %s on %s (%s), want %s on DP3", c.ID, c.ImageID, c.State, serverAfter)
		}
		if got := local.tagOf(dpRef); got != DP3 {
			t.Errorf("%s points to %s after the rollback, want DP3", dpRef, got)
		}
	})
}
