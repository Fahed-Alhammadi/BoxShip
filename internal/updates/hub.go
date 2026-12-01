package updates

// The Docker Hub digest client (Milestone 6, spec §5.6). Docker Hub counts
// every manifest GET as a pull (100 per 6 h anonymous), but not a HEAD, so
// the server asks Hub itself with HEAD requests only, and never through an
// engine (whose distribution endpoint follows its HEAD with a GET).
//
// Credentials go only to the token endpoint Docker Hub is known by
// (auth.docker.io), never to a realm a response names; nothing here logs
// them or puts them in an error.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Docker Hub's endpoints and limits of the client.
const (
	hubRegistryURL  = "https://registry-1.docker.io"
	hubRealmURL     = "https://auth.docker.io/token"
	hubService      = "registry.docker.io"
	hubTimeout      = 15 * time.Second
	hubConcurrency  = 4
	maxTokenBody    = 8 << 10
	maxTokenExpiry  = 3600
	maxRetryAfter   = 86400 * time.Second
	maxHubTokens    = 4096
	tokenEarly      = 30 * time.Second
	defaultTokenTTL = 60
	hubUserAgent    = "boxship"
)

// hubAccept is what a manifest HEAD accepts: the set docker pull sends, so
// the digest of a multi-arch tag is its index digest.
var hubAccept = []string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.docker.distribution.manifest.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
}

// RegistryError is a registry's refusal. Kind is docker.ErrNotFound,
// docker.ErrUnauthorized or docker.ErrRateLimited (errors.Is works), or
// nil for other failures. It never holds credentials.
type RegistryError struct {
	Kind       error
	RetryAfter time.Duration // with ErrRateLimited, when the registry sent Retry-After
	Msg        string
}

func (e *RegistryError) Error() string { return e.Msg }
func (e *RegistryError) Unwrap() error { return e.Kind }

// HubConfig configures the Docker Hub client.
type HubConfig struct {
	Logger *slog.Logger
}

// Hub asks Docker Hub for a tag's digest with HEAD requests only.
type Hub struct {
	cfg HubConfig
	// The endpoints are unexported so only tests (hubtest) can change them.
	registry string // base URL of the registry API
	realm    string // the only token endpoint credentials are sent to
	service  string
	client   *http.Client
	now      func() time.Time
	sem      chan struct{}

	mu     sync.Mutex
	tokens map[string]hubToken
}

type hubToken struct {
	value   string
	expires time.Time
}

// NewHub returns a Docker Hub client: proxy from the environment, no
// redirects, 15 s per request, four requests at a time.
func NewHub(c HubConfig) *Hub {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyFromEnvironment
	return newHub(c, hubRegistryURL, hubRealmURL, tr)
}

func newHub(c HubConfig, registry, realm string, tr http.RoundTripper) *Hub {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return &Hub{
		cfg: c, registry: registry, realm: realm, service: hubService,
		client: &http.Client{
			Transport: tr,
			Timeout:   hubTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now:    time.Now,
		sem:    make(chan struct{}, hubConcurrency),
		tokens: map[string]hubToken{},
	}
}

// Digest returns the digest repo:tag points to ("library/nginx", "1.27"),
// signed in with login when it is not nil.
func (h *Hub) Digest(ctx context.Context, repo, tag string, login *stacks.Auth) (string, error) {
	named, err := reference.ParseNormalizedNamed(repo + ":" + tag)
	if err != nil || reference.Domain(named) != validate.DockerHubAddress || reference.Path(named) != repo {
		return "", fmt.Errorf("not a Docker Hub repository: %q", repo)
	}
	select {
	case h.sem <- struct{}{}:
		defer func() { <-h.sem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	key := tokenKey(repo, login)
	tok := h.cachedToken(key)
	fresh := false
	for range 3 {
		resp, err := h.head(ctx, repo, tag, tok)
		if err != nil {
			return "", err
		}
		switch {
		case resp.StatusCode == http.StatusOK:
			d := resp.Header.Get("Docker-Content-Digest")
			if !validate.Digest(d) {
				return "", &RegistryError{Msg: "Docker Hub answered without a valid digest"}
			}
			return d, nil
		case resp.StatusCode == http.StatusUnauthorized:
			if fresh {
				return "", &RegistryError{Kind: docker.ErrUnauthorized,
					Msg: "sign-in needed: add the registry in Settings → Registries"}
			}
			h.dropToken(key)
			if err := h.checkChallenge(resp.Header.Get("WWW-Authenticate")); err != nil {
				return "", err
			}
			if tok, err = h.fetchToken(ctx, repo, login, key); err != nil {
				return "", err
			}
			fresh = true
		case resp.StatusCode == http.StatusNotFound:
			return "", &RegistryError{Kind: docker.ErrNotFound, Msg: "the tag does not exist in the registry"}
		case resp.StatusCode == http.StatusTooManyRequests:
			return "", &RegistryError{Kind: docker.ErrRateLimited, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), h.now()),
				Msg: "rate limited by Docker Hub"}
		case resp.StatusCode >= 300 && resp.StatusCode < 400:
			return "", &RegistryError{Msg: "Docker Hub answered with a redirect, which is refused"}
		default:
			return "", &RegistryError{Msg: fmt.Sprintf("Docker Hub answered %d", resp.StatusCode)}
		}
	}
	return "", &RegistryError{Kind: docker.ErrUnauthorized, Msg: "sign-in needed: add the registry in Settings → Registries"}
}

// head sends one manifest HEAD (the body is never read: there is none).
func (h *Hub) head(ctx context.Context, repo, tag, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, h.registry+"/v2/"+repo+"/manifests/"+tag, nil)
	if err != nil {
		return nil, err
	}
	for _, a := range hubAccept {
		req.Header.Add("Accept", a)
	}
	req.Header.Set("User-Agent", hubUserAgent)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, &RegistryError{Msg: "Docker Hub cannot be reached: " + shortNetError(err)}
	}
	_ = resp.Body.Close()
	return resp, nil
}

// checkChallenge accepts only Docker Hub's own token endpoint and service:
// a response naming another realm never receives a request, let alone a
// password.
func (h *Hub) checkChallenge(header string) error {
	scheme, params, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return &RegistryError{Msg: "Docker Hub asked for an unknown kind of sign-in"}
	}
	p := parseAuthParams(params)
	if p["realm"] != h.realm || p["service"] != h.service {
		h.cfg.Logger.Warn("update check: Docker Hub named an unexpected token endpoint; refused",
			"realm", boundText(p["realm"], 200), "service", boundText(p["service"], 100))
		return &RegistryError{Msg: "Docker Hub named an unexpected sign-in endpoint; refused"}
	}
	return nil
}

// parseAuthParams parses `key="value",key=value` (RFC 7235 auth-params).
func parseAuthParams(s string) map[string]string {
	out := map[string]string{}
	for len(s) > 0 && len(out) < 16 {
		s = strings.TrimLeft(s, " ,")
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		k = strings.ToLower(strings.TrimSpace(k))
		var v string
		if strings.HasPrefix(rest, `"`) {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				break
			}
			v, s = rest[1:1+end], rest[2+end:]
		} else {
			v, s, _ = strings.Cut(rest, ",")
		}
		if _, dup := out[k]; !dup {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

// fetchToken asks the token endpoint for a pull token of repo (basic auth
// with login when given) and caches it.
func (h *Hub) fetchToken(ctx context.Context, repo string, login *stacks.Auth, key string) (string, error) {
	q := url.Values{"service": {h.service}, "scope": {"repository:" + repo + ":pull"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.realm+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", hubUserAgent)
	if login != nil && login.Username != "" {
		req.SetBasicAuth(login.Username, login.Password)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return "", &RegistryError{Msg: "Docker Hub sign-in cannot be reached: " + shortNetError(err)}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", &RegistryError{Kind: docker.ErrUnauthorized,
			Msg: "Docker Hub refused the saved login: check it in Settings → Registries"}
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", &RegistryError{Kind: docker.ErrRateLimited, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), h.now()),
			Msg: "rate limited by Docker Hub"}
	default:
		return "", &RegistryError{Msg: fmt.Sprintf("Docker Hub sign-in answered %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenBody+1))
	if err != nil {
		return "", &RegistryError{Msg: "Docker Hub sign-in answer could not be read"}
	}
	if len(body) > maxTokenBody {
		return "", &RegistryError{Msg: "Docker Hub sign-in answer too large"}
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &t); err != nil {
		return "", &RegistryError{Msg: "Docker Hub sign-in answer is not valid"}
	}
	tok := t.Token
	if tok == "" {
		tok = t.AccessToken
	}
	if tok == "" || !tokenChars(tok) {
		return "", &RegistryError{Msg: "Docker Hub sign-in answer has no usable token"}
	}
	exp := t.ExpiresIn
	if exp <= 0 {
		exp = defaultTokenTTL
	}
	exp = min(exp, maxTokenExpiry)
	if ttl := time.Duration(exp)*time.Second - tokenEarly; ttl > 0 {
		h.storeToken(key, hubToken{value: tok, expires: h.now().Add(ttl)})
	}
	return tok, nil
}

// tokenChars reports whether a token is printable ASCII without spaces
// (it goes into a header).
func tokenChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// tokenKey identifies a cached token: the repository and who signed in (a
// hash, so the password is not kept as a map key).
func tokenKey(repo string, login *stacks.Auth) string {
	if login == nil || login.Username == "" {
		return repo + "\x00"
	}
	sum := sha256.Sum256([]byte(login.Username + "\x00" + login.Password))
	return repo + "\x00" + hex.EncodeToString(sum[:])
}

func (h *Hub) cachedToken(key string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.tokens[key]
	if !ok || !h.now().Before(t.expires) {
		delete(h.tokens, key)
		return ""
	}
	return t.value
}

func (h *Hub) storeToken(key string, t hubToken) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.tokens) >= maxHubTokens {
		now := h.now()
		for k, v := range h.tokens {
			if !now.Before(v.expires) {
				delete(h.tokens, k)
			}
		}
		if len(h.tokens) >= maxHubTokens {
			clear(h.tokens)
		}
	}
	h.tokens[key] = t
}

func (h *Hub) dropToken(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.tokens, key)
}

// parseRetryAfter parses a Retry-After header (seconds or an HTTP date),
// bounded to 0–86400 s; 0 when absent or not valid.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n < 0 {
			return 0
		}
		return min(time.Duration(n)*time.Second, maxRetryAfter)
	}
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d < 0 {
			return 0
		}
		return min(d, maxRetryAfter)
	}
	return 0
}

// shortNetError is a transport error without the URL (which holds no
// secret, but is noise in the UI), capped.
func shortNetError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	return boundText(err.Error(), 200)
}

// boundText makes s safe to show: control characters replaced, at most n
// bytes.
func boundText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }
