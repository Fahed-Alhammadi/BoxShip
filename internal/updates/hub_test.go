package updates

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/updates/hubtest"
)

const b1Secret = "s3cr3t-hub-password"

// b1Hub returns a client pointed at the fake Hub, logging into logs.
func b1Hub(t *testing.T, fake *hubtest.Hub, logs *bytes.Buffer) *Hub {
	t.Helper()
	var w = &bytes.Buffer{}
	if logs != nil {
		w = logs
	}
	return newHub(HubConfig{Logger: slog.New(slog.NewTextHandler(w, nil))}, fake.URL(), fake.Realm(), fake.Client().Transport)
}

func TestHubAnonymousIndexDigestAndTokenReuse(t *testing.T) {
	fake := hubtest.New(t)
	fake.SetManifest("library/nginx", "1.27", hubtest.Manifest{IndexDigest: b1D('a'), ManifestDigest: b1D('b')})
	h := b1Hub(t, fake, nil)
	for i := range 3 {
		d, err := h.Digest(context.Background(), "library/nginx", "1.27", nil)
		if err != nil || d != b1D('a') {
			t.Fatalf("call %d: %q %v", i, d, err)
		}
	}
	if n := fake.TokenRequests(); n != 1 {
		t.Fatalf("token requests %d, want 1 (cached)", n)
	}
	if m := fake.Methods(); len(m) != 1 || m[0] != "HEAD" {
		t.Fatalf("methods %v", m)
	}
	for _, r := range fake.Requests() {
		if strings.Contains(r.Path, "/manifests/") && r.Auth == "bearer" && !strings.Contains(r.Accept, hubtest.MediaOCIIndex) {
			t.Fatalf("accept %q", r.Accept)
		}
		if r.Auth == "basic" {
			t.Fatalf("anonymous flow sent basic auth: %+v", r)
		}
	}
	// A single-platform image answers its manifest digest.
	fake.SetManifest("o/single", "1", hubtest.Manifest{ManifestDigest: b1D('c')})
	if d, err := h.Digest(context.Background(), "o/single", "1", nil); err != nil || d != b1D('c') {
		t.Fatalf("single: %q %v", d, err)
	}
}

func TestHubSignedInAndPrivate(t *testing.T) {
	fake := hubtest.New(t)
	fake.AddUser("alice", b1Secret)
	fake.SetManifest("alice/app", "1", hubtest.Manifest{ManifestDigest: b1D('a'), Private: true})
	var logs bytes.Buffer
	h := b1Hub(t, fake, &logs)
	ctx := context.Background()
	// Anonymous: the token works for public repos only.
	_, err := h.Digest(ctx, "alice/app", "1", nil)
	if !errors.Is(err, docker.ErrUnauthorized) || !strings.Contains(err.Error(), "Settings → Registries") {
		t.Fatalf("anonymous private: %v", err)
	}
	login := &stacks.Auth{Username: "alice", Password: b1Secret}
	d, err := h.Digest(ctx, "alice/app", "1", login)
	if err != nil || d != b1D('a') {
		t.Fatalf("signed in: %q %v", d, err)
	}
	basic := 0
	for _, r := range fake.Requests() {
		if r.Auth == "basic" {
			basic++
			if r.Path != "/token" {
				t.Fatalf("basic auth sent to %s", r.Path)
			}
		}
	}
	if basic != 1 {
		t.Fatalf("basic auth requests %d", basic)
	}
	// A wrong password is refused by the token endpoint.
	_, err = h.Digest(ctx, "alice/app", "1", &stacks.Auth{Username: "alice", Password: "wrong-" + b1Secret})
	if !errors.Is(err, docker.ErrUnauthorized) {
		t.Fatalf("wrong password: %v", err)
	}
	if strings.Contains(err.Error(), b1Secret) || strings.Contains(logs.String(), b1Secret) {
		t.Fatal("password in an error or a log line")
	}
}

func TestHubTokenExpiry(t *testing.T) {
	fake := hubtest.New(t)
	fake.SetTokenExpiry(40) // cached for 10 s
	fake.SetManifest("library/nginx", "1", hubtest.Manifest{ManifestDigest: b1D('a')})
	h := b1Hub(t, fake, nil)
	now := time.Unix(1_800_000_000, 0)
	h.now = func() time.Time { return now }
	ctx := context.Background()
	if _, err := h.Digest(ctx, "library/nginx", "1", nil); err != nil {
		t.Fatal(err)
	}
	now = now.Add(9 * time.Second)
	if _, err := h.Digest(ctx, "library/nginx", "1", nil); err != nil {
		t.Fatal(err)
	}
	if n := fake.TokenRequests(); n != 1 {
		t.Fatalf("token requests %d before expiry", n)
	}
	now = now.Add(2 * time.Second)
	if _, err := h.Digest(ctx, "library/nginx", "1", nil); err != nil {
		t.Fatal(err)
	}
	if n := fake.TokenRequests(); n != 2 {
		t.Fatalf("token requests %d after expiry", n)
	}
	// A token for another repository is not reused.
	fake.SetManifest("library/redis", "1", hubtest.Manifest{ManifestDigest: b1D('b')})
	if _, err := h.Digest(ctx, "library/redis", "1", nil); err != nil {
		t.Fatal(err)
	}
	if n := fake.TokenRequests(); n != 3 {
		t.Fatalf("token requests %d for a second repo", n)
	}
}

func TestHubForeignRealmRefused(t *testing.T) {
	fake := hubtest.New(t)
	fake.AddUser("alice", b1Secret)
	fake.SetManifest("library/nginx", "1", hubtest.Manifest{ManifestDigest: b1D('a')})
	var evilHits atomic.Int32
	evil := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { evilHits.Add(1) }))
	t.Cleanup(evil.Close)
	var logs bytes.Buffer
	h := b1Hub(t, fake, &logs)
	fake.SetRealm(evil.URL + "/token")
	_, err := h.Digest(context.Background(), "library/nginx", "1", &stacks.Auth{Username: "alice", Password: b1Secret})
	if err == nil || !strings.Contains(err.Error(), "unexpected sign-in endpoint") {
		t.Fatalf("foreign realm: %v", err)
	}
	if evilHits.Load() != 0 || fake.TokenRequests() != 0 {
		t.Fatalf("a token was requested (evil %d, hub %d)", evilHits.Load(), fake.TokenRequests())
	}
	if strings.Contains(logs.String(), b1Secret) || strings.Contains(err.Error(), b1Secret) {
		t.Fatal("password leaked")
	}
}

func TestHubStatusMapping(t *testing.T) {
	fake := hubtest.New(t)
	fake.SetManifest("o/gone", "1", hubtest.Manifest{Status: 404})
	fake.SetManifest("o/limited", "1", hubtest.Manifest{Status: 429, RetryAfter: "120"})
	fake.SetManifest("o/broken", "1", hubtest.Manifest{Status: 500})
	fake.SetManifest("o/baddigest", "1", hubtest.Manifest{ManifestDigest: "sha256:XYZ"})
	h := b1Hub(t, fake, nil)
	ctx := context.Background()
	if _, err := h.Digest(ctx, "o/gone", "1", nil); !errors.Is(err, docker.ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	// An unknown tag (the fake answers 404 for unscripted ones) too.
	if _, err := h.Digest(ctx, "o/unknown", "1", nil); !errors.Is(err, docker.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	_, err := h.Digest(ctx, "o/limited", "1", nil)
	var re *RegistryError
	if !errors.Is(err, docker.ErrRateLimited) || !errors.As(err, &re) || re.RetryAfter != 120*time.Second {
		t.Fatalf("429: %v", err)
	}
	if _, err := h.Digest(ctx, "o/broken", "1", nil); err == nil || errors.As(err, &re) && re.Kind != nil {
		t.Fatalf("500: %v", err)
	}
	if _, err := h.Digest(ctx, "o/baddigest", "1", nil); err == nil || !strings.Contains(err.Error(), "valid digest") {
		t.Fatalf("bad digest: %v", err)
	}
	// Names that are not Docker Hub repositories are refused before any request.
	before := len(fake.Requests())
	for _, repo := range []string{"ghcr.io/o/a", "../x", "Upper/x", ""} {
		if _, err := h.Digest(ctx, repo, "1", nil); err == nil {
			t.Fatalf("repo %q accepted", repo)
		}
	}
	if _, err := h.Digest(ctx, "library/nginx", "bad tag", nil); err == nil {
		t.Fatal("bad tag accepted")
	}
	if len(fake.Requests()) != before {
		t.Fatal("a request was sent for an invalid name")
	}
}

func TestHubRedirectRefused(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetHits.Add(1) }))
	t.Cleanup(target.Close)
	redir := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redir.Close)
	h := newHub(HubConfig{}, redir.URL, redir.URL+"/token", redir.Client().Transport)
	_, err := h.Digest(context.Background(), "library/nginx", "1", nil)
	if err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect: %v", err)
	}
	if targetHits.Load() != 0 {
		t.Fatal("the redirect was followed")
	}
}

func TestHubConcurrencyCap(t *testing.T) {
	var cur, peak atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		<-release
		cur.Add(-1)
		w.Header().Set("Docker-Content-Digest", b1D('a'))
	}))
	t.Cleanup(srv.Close)
	h := newHub(HubConfig{}, srv.URL, srv.URL+"/token", srv.Client().Transport)
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for range 10 {
		wg.Go(func() {
			_, err := h.Digest(context.Background(), "library/nginx", "1", nil)
			errs <- err
		})
	}
	deadline := time.Now().Add(30 * time.Second)
	for cur.Load() < hubConcurrency && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if p := peak.Load(); p != hubConcurrency {
		t.Fatalf("peak %d in flight, want %d", p, hubConcurrency)
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if p := peak.Load(); p > hubConcurrency {
		t.Fatalf("peak %d", p)
	}
}

func TestRetryAfterAndAuthParams(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Duration{
		"": 0, "0": 0, "-5": 0, "120": 120 * time.Second, "999999": 86400 * time.Second, "soon": 0,
		now.Add(time.Hour).Format(http.TimeFormat): time.Hour,
	} {
		if got := parseRetryAfter(in, now); got != want {
			t.Errorf("parseRetryAfter(%q) = %s, want %s", in, got, want)
		}
	}
	p := parseAuthParams(`realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/nginx:pull"`)
	if p["realm"] != "https://auth.docker.io/token" || p["service"] != "registry.docker.io" || p["scope"] != "repository:library/nginx:pull" {
		t.Fatalf("params %v", p)
	}
	// A repeated realm keeps the first; an unterminated quote stops parsing.
	p = parseAuthParams(`realm="a",realm="b",service="x`)
	if p["realm"] != "a" || p["service"] != "" {
		t.Fatalf("params %v", p)
	}
}
