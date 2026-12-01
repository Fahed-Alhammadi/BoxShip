package hubtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

const (
	index    = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	manifest = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
)

// recTB records Errorf instead of failing.
type recTB struct {
	testing.TB
	mu   sync.Mutex
	errs []string
}

func (r *recTB) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

func head(t *testing.T, h *Hub, repo, tag, token, accept string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodHead, h.URL()+"/v2/"+repo+"/manifests/"+tag, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := h.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func token(t *testing.T, h *Hub, scope, user, pass string) (string, int) {
	t.Helper()
	q := url.Values{"service": {ServiceName}, "scope": {scope}}
	req, _ := http.NewRequest(http.MethodGet, h.Realm()+"?"+q.Encode(), nil)
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := h.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return body.Token, resp.StatusCode
}

func TestTokenFlowAndDigests(t *testing.T) {
	h := New(t)
	h.SetManifest("library/nginx", "1.27", Manifest{IndexDigest: index, ManifestDigest: manifest})
	h.SetManifest("me/private", "1", Manifest{ManifestDigest: manifest, Private: true})
	h.SetManifest("library/busy", "1", Manifest{Status: 429, RetryAfter: "120"})
	h.AddUser("me", "pw")

	resp := head(t, h, "library/nginx", "1.27", "", "")
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `realm="`+h.Realm()+`"`) ||
		!strings.Contains(resp.Header.Get("WWW-Authenticate"), `scope="repository:library/nginx:pull"`) {
		t.Fatalf("challenge %d %v", resp.StatusCode, resp.Header)
	}
	tok, code := token(t, h, "repository:library/nginx:pull", "", "")
	if code != 200 || tok == "" {
		t.Fatalf("token %d", code)
	}
	resp = head(t, h, "library/nginx", "1.27", tok, MediaOCIIndex+", "+MediaDockerV2)
	if resp.StatusCode != 200 || resp.Header.Get("Docker-Content-Digest") != index {
		t.Fatalf("index %d %v", resp.StatusCode, resp.Header)
	}
	resp = head(t, h, "library/nginx", "1.27", tok, MediaDockerV2)
	if resp.Header.Get("Docker-Content-Digest") != manifest {
		t.Fatalf("manifest %v", resp.Header)
	}
	// A token is bound to its scope.
	if resp := head(t, h, "me/private", "1", tok, ""); resp.StatusCode != 401 {
		t.Fatalf("other scope %d", resp.StatusCode)
	}
	// Private repositories need a signed-in token.
	anon, _ := token(t, h, "repository:me/private:pull", "", "")
	if resp := head(t, h, "me/private", "1", anon, ""); resp.StatusCode != 401 {
		t.Fatalf("private anonymous %d", resp.StatusCode)
	}
	if _, code := token(t, h, "repository:me/private:pull", "me", "wrong"); code != 401 {
		t.Fatalf("bad password %d", code)
	}
	signed, _ := token(t, h, "repository:me/private:pull", "me", "pw")
	if resp := head(t, h, "me/private", "1", signed, ""); resp.StatusCode != 200 {
		t.Fatalf("private signed in %d", resp.StatusCode)
	}
	busy, _ := token(t, h, "repository:library/busy:pull", "", "")
	if resp := head(t, h, "library/busy", "1", busy, ""); resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "120" {
		t.Fatalf("rate limited %d %v", resp.StatusCode, resp.Header)
	}
	missing, _ := token(t, h, "repository:library/none:pull", "", "")
	if resp := head(t, h, "library/none", "1", missing, ""); resp.StatusCode != 404 {
		t.Fatalf("missing %d", resp.StatusCode)
	}
	if h.TokenRequests() != 6 {
		t.Fatalf("token requests %d", h.TokenRequests())
	}
	if m := h.Methods(); len(m) != 1 || m[0] != "HEAD" {
		t.Fatalf("methods %v", m)
	}
	h.SetRealm("https://evil.example/token")
	if resp := head(t, h, "library/nginx", "1.27", "", ""); !strings.Contains(resp.Header.Get("WWW-Authenticate"), "evil.example") {
		t.Fatalf("foreign realm %v", resp.Header)
	}
}

func TestManifestGetFailsTheTest(t *testing.T) {
	rec := &recTB{TB: t}
	h := New(rec)
	h.SetManifest("library/nginx", "1", Manifest{ManifestDigest: manifest})
	resp, err := h.Client().Get(h.URL() + "/v2/library/nginx/manifests/1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed || len(rec.errs) != 1 || !strings.Contains(rec.errs[0], "counts a manifest GET as a pull") {
		t.Fatalf("GET: %d %v", resp.StatusCode, rec.errs)
	}
}
