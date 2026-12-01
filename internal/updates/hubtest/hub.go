// Package hubtest is a fake Docker Hub for tests (Milestone 6): the token
// endpoint (auth.docker.io/token) and the registry's manifest endpoint
// (registry-1.docker.io/v2/<repo>/manifests/<tag>) on one TLS test server.
// It answers HEAD only and fails the test on any GET of a manifest, since
// Docker Hub counts a manifest GET as a pull.
package hubtest

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Media types a manifest HEAD may accept.
const (
	MediaOCIIndex      = "application/vnd.oci.image.index.v1+json"
	MediaDockerList    = "application/vnd.docker.distribution.manifest.list.v2+json"
	MediaDockerV2      = "application/vnd.docker.distribution.manifest.v2+json"
	MediaOCIManifest   = "application/vnd.oci.image.manifest.v1+json"
	ServiceName        = "registry.docker.io"
	defaultTokenExpiry = 300
)

// Manifest scripts one repository tag ("library/nginx:1.27").
type Manifest struct {
	// IndexDigest is answered when the Accept header lists an index or
	// manifest list type; ManifestDigest otherwise (and when IndexDigest is
	// empty, for single-platform images).
	IndexDigest    string
	ManifestDigest string
	// Status, when set, is answered instead (404, 429, 500…); RetryAfter is
	// sent with it (seconds) when non-empty.
	Status     int
	RetryAfter string
	// Private requires a token obtained with basic auth (a saved login).
	Private bool
}

// Request is one request the fake received.
type Request struct {
	Method string
	Path   string
	Auth   string // "none", "basic", "bearer"
	Accept string
}

// Hub is the fake Docker Hub.
type Hub struct {
	t   testing.TB
	srv *httptest.Server

	mu        sync.Mutex
	manifests map[string]Manifest   // "repo:tag"
	users     map[string]string     // user → password for basic auth on /token
	tokens    map[string]tokenGrant // issued tokens
	requests  []Request
	tokenHits int
	// realm overrides the realm in WWW-Authenticate (a foreign realm test).
	realm string
	// ExpiresIn is the expires_in of issued tokens (0 → 300).
	expiresIn int
}

type tokenGrant struct {
	scope string
	user  string // "" = anonymous
}

// New starts a fake Hub; it stops at test cleanup.
func New(t testing.TB) *Hub {
	t.Helper()
	h := &Hub{t: t, manifests: map[string]Manifest{}, users: map[string]string{}, tokens: map[string]tokenGrant{}}
	h.srv = httptest.NewTLSServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.srv.Close)
	return h
}

// URL is the base URL of both endpoints ("https://127.0.0.1:port").
func (h *Hub) URL() string { return h.srv.URL }

// Realm is the token endpoint the fake names in WWW-Authenticate.
func (h *Hub) Realm() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.realm != "" {
		return h.realm
	}
	return h.srv.URL + "/token"
}

// Client is an HTTP client that trusts the fake's certificate.
func (h *Hub) Client() *http.Client { return h.srv.Client() }

// Server is the underlying test server (its TLS config, certificate…).
func (h *Hub) Server() *httptest.Server { return h.srv }

// SetManifest scripts repo:tag ("library/nginx", "1.27").
func (h *Hub) SetManifest(repo, tag string, m Manifest) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.manifests[repo+":"+tag] = m
}

// AddUser accepts user/password as basic auth on /token.
func (h *Hub) AddUser(user, password string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.users[user] = password
}

// SetRealm makes WWW-Authenticate name another realm (to test that the
// client refuses it); "" restores the fake's own.
func (h *Hub) SetRealm(realm string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.realm = realm
}

// SetTokenExpiry sets expires_in of issued tokens (seconds).
func (h *Hub) SetTokenExpiry(seconds int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expiresIn = seconds
}

// Requests returns every request so far.
func (h *Hub) Requests() []Request {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.requests)
}

// TokenRequests is how many token requests were made.
func (h *Hub) TokenRequests() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.tokenHits
}

// Methods returns the set of methods used on manifest paths ("HEAD", and
// "GET" when a client misbehaved).
func (h *Hub) Methods() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, r := range h.requests {
		if strings.Contains(r.Path, "/manifests/") && !slices.Contains(out, r.Method) {
			out = append(out, r.Method)
		}
	}
	slices.Sort(out)
	return out
}

func (h *Hub) serve(w http.ResponseWriter, r *http.Request) {
	auth := "none"
	switch a := r.Header.Get("Authorization"); {
	case strings.HasPrefix(a, "Basic "):
		auth = "basic"
	case strings.HasPrefix(a, "Bearer "):
		auth = "bearer"
	}
	h.mu.Lock()
	h.requests = append(h.requests, Request{Method: r.Method, Path: r.URL.Path, Auth: auth, Accept: r.Header.Get("Accept")})
	h.mu.Unlock()

	switch {
	case r.URL.Path == "/token":
		h.token(w, r)
	case strings.HasPrefix(r.URL.Path, "/v2/") && strings.Contains(r.URL.Path, "/manifests/"):
		h.manifest(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h *Hub) token(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.tokenHits++
	expires := h.expiresIn
	h.mu.Unlock()
	if expires == 0 {
		expires = defaultTokenExpiry
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	if q.Get("service") != ServiceName {
		http.Error(w, "bad service", http.StatusBadRequest)
		return
	}
	user := ""
	if u, p, ok := r.BasicAuth(); ok {
		h.mu.Lock()
		want, known := h.users[u]
		h.mu.Unlock()
		if !known || want != p {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"details":"incorrect username or password"}`))
			return
		}
		user = u
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	h.mu.Lock()
	h.tokens[tok] = tokenGrant{scope: q.Get("scope"), user: user}
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"token": tok, "access_token": tok, "expires_in": expires})
}

// manifest answers HEAD /v2/<repo>/manifests/<tag>.
func (h *Hub) manifest(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v2/")
	repo, tag, _ := strings.Cut(path, "/manifests/")
	if r.Method != http.MethodHead {
		h.t.Errorf("hubtest: %s %s: Docker Hub counts a manifest GET as a pull; only HEAD is allowed", r.Method, r.URL.Path)
		http.Error(w, "only HEAD", http.StatusMethodNotAllowed)
		return
	}
	scope := "repository:" + repo + ":pull"
	h.mu.Lock()
	m, known := h.manifests[repo+":"+tag]
	grant, granted := h.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	realm := h.realm
	h.mu.Unlock()
	if realm == "" {
		realm = h.srv.URL + "/token"
	}
	if !granted || grant.scope != scope || (m.Private && grant.user == "") {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service=%q,scope=%q`, realm, ServiceName, scope))
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !known {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if m.Status != 0 {
		if m.RetryAfter != "" {
			w.Header().Set("Retry-After", m.RetryAfter)
		}
		w.WriteHeader(m.Status)
		return
	}
	digest := m.ManifestDigest
	accept := strings.Join(r.Header.Values("Accept"), ",")
	if m.IndexDigest != "" && (strings.Contains(accept, MediaOCIIndex) || strings.Contains(accept, MediaDockerList)) {
		digest = m.IndexDigest
		w.Header().Set("Content-Type", MediaOCIIndex)
	} else {
		w.Header().Set("Content-Type", MediaDockerV2)
	}
	w.Header().Set("Docker-Content-Digest", digest)
	w.Header().Set("Content-Length", strconv.Itoa(1234))
	w.Header().Set("Ratelimit-Limit", "100;w=21600")
	w.WriteHeader(http.StatusOK)
}
