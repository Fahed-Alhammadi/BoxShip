package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

const (
	sessionCookieName = "boxship_session"
	csrfHeader        = "X-CSRF-Token"

	contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; connect-src 'self'"
)

type ctxKey int

const (
	userKey ctxKey = iota
	sessionKey
)

// currentUser returns the signed-in user set by requireSession.
func currentUser(ctx context.Context) (store.User, bool) {
	u, ok := ctx.Value(userKey).(store.User)
	return u, ok
}

func currentSession(ctx context.Context) (store.Session, bool) {
	s, ok := ctx.Value(sessionKey).(store.Session)
	return s, ok
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		if r.TLS != nil {
			// Served over BoxShip's own TLS (BOXSHIP_TLS_CERT): browsers keep
			// using HTTPS. Behind a proxy that terminates TLS, the proxy sets it.
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// noStoreAnswers keeps every /api answer out of browser and proxy caches:
// some hold secrets (a stack's .env, a container's environment), and none is
// worth caching. A handler may still set its own Cache-Control.
func noStoreAnswers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		noStore(w)
		next.ServeHTTP(w, r)
	})
}

// requireSession authenticates the session cookie and, for state-changing
// methods, checks the CSRF token against the session's.
func (s *server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookieName)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "not signed in")
			return
		}
		sess, user, slid, err := s.Sessions.ValidateSlide(r.Context(), c.Value)
		if errors.Is(err, auth.ErrInvalidSession) {
			writeError(w, http.StatusUnauthorized, "not signed in")
			return
		}
		if err != nil {
			s.Logger.Error("validate session", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if slid {
			// The expiry moved forward: renew the cookie to match, or the
			// browser drops it one session length after sign-in however
			// active the user is.
			s.setSessionCookie(w, r, c.Value, max(1, int(s.Sessions.Remaining(sess).Seconds())))
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			got := []byte(r.Header.Get(csrfHeader))
			if subtle.ConstantTimeCompare(got, []byte(sess.CSRFToken)) != 1 {
				writeError(w, http.StatusForbidden, "invalid csrf token")
				return
			}
		}
		if user.MustChangePassword && !mustChangeAllowed(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "password change required", "code": "password_change_required",
			})
			return
		}
		ctx := context.WithValue(r.Context(), userKey, user)
		ctx = context.WithValue(ctx, sessionKey, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// mustChangeAllowed lists what a session may do while its user must change
// the password an admin set: read who they are, sign out, change the
// password, or delete the account.
func mustChangeAllowed(r *http.Request) bool {
	switch r.Method + " " + routePath(r) {
	case "GET /api/auth/me", "POST /api/auth/logout", "POST /api/account/password", "DELETE /api/account":
		return true
	}
	return false
}

// proxyWarnInterval is how often the same peer may trigger the warning.
const proxyWarnInterval = time.Hour

// proxyWarner logs, at most once per peer per hour, that a request carried
// X-Forwarded-For from a peer outside BOXSHIP_TRUSTED_PROXIES. The header is
// ignored then (clientIP), which is right for a client that forges it but
// means every client behind a real, unconfigured proxy shares one login
// limit. It never changes behaviour.
type proxyWarner struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// maxProxyWarnPeers bounds the memory of warned peers.
const maxProxyWarnPeers = 1024

func (p *proxyWarner) check(r *http.Request, trusted []netip.Prefix, logger *slog.Logger, now time.Time) {
	if r.Header.Get("X-Forwarded-For") == "" {
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if a, err := netip.ParseAddr(host); err == nil && isTrusted(a, trusted) {
		return
	}
	p.mu.Lock()
	if p.seen == nil {
		p.seen = map[string]time.Time{}
	}
	if last, ok := p.seen[host]; ok && now.Sub(last) < proxyWarnInterval {
		p.mu.Unlock()
		return
	}
	if len(p.seen) >= maxProxyWarnPeers {
		for k, t := range p.seen {
			if now.Sub(t) >= proxyWarnInterval {
				delete(p.seen, k)
			}
		}
		if len(p.seen) >= maxProxyWarnPeers {
			p.mu.Unlock()
			return
		}
	}
	p.seen[host] = now
	p.mu.Unlock()
	logger.Warn("request with X-Forwarded-For from a peer that is not a trusted proxy; the header is ignored. Set BOXSHIP_TRUSTED_PROXIES if this is your reverse proxy",
		"peer", host)
}

// warnUntrustedProxy runs proxyWarner.check for every /api request.
func (s *server) warnUntrustedProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.proxyWarn.check(r, s.Cfg.TrustedProxies, s.Logger, s.now())
		next.ServeHTTP(w, r)
	})
}

// routePath is the path chi routes the request on: the raw (still
// %-encoded) path when the request carries one, else the decoded path.
// Path checks in front of the router must compare this one, so that a
// %-encoded spelling can never pass a check as one path (say a public
// one) and then be routed as another. A path that is exempt only in its
// plain spelling simply gets the default (stricter) treatment when it
// arrives encoded.
func routePath(r *http.Request) string {
	if r.URL.RawPath != "" {
		return r.URL.RawPath
	}
	return r.URL.Path
}

// requireSessionExcept is requireSession, skipped for the exact public paths
// (any method) and, for GET and HEAD only, the exact publicRead paths.
func (s *server) requireSessionExcept(public, publicRead []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		authed := s.requireSession(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := routePath(r)
			if slices.Contains(public, p) ||
				((r.Method == http.MethodGet || r.Method == http.MethodHead) && slices.Contains(publicRead, p)) {
				next.ServeHTTP(w, r)
				return
			}
			authed.ServeHTTP(w, r)
		})
	}
}

// secureCookie decides the Secure attribute of the session cookie.
func (s *server) secureCookie(r *http.Request) bool {
	switch s.Cfg.SecureCookies {
	case config.SecureAlways:
		return true
	case config.SecureNever:
		return false
	}
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// clientIP is the client's address (logs, display; the rate limiters key
// by limitIP). It is the peer
// address, unless the peer is a trusted proxy: then it is the rightmost
// X-Forwarded-For entry that is not itself a trusted proxy. Entries left of
// that are client-supplied and ignored, so they cannot dodge the limit.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !isTrusted(peer, trusted) {
		return host
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return host // a malformed hop: don't guess past it
		}
		if !isTrusted(a, trusted) {
			return a.Unmap().String()
		}
	}
	return host
}

// limitIP is clientIP as a rate-limit key: limitGroup of the client.
// Logs and the UI keep using clientIP (the full address).
func limitIP(r *http.Request, trusted []netip.Prefix) string {
	return limitGroup(clientIP(r, trusted))
}

// limitGroup groups an address for the rate limiters: an IPv6 client by its
// /64 (one subscriber or host usually owns the whole /64 and can use any
// address in it, so per-address keys would let it spread guesses over
// 2^64 keys), an IPv4 address (also IPv4-mapped IPv6) as itself. Text that
// is not an address is returned unchanged.
func limitGroup(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.Is4() {
		return a.String()
	}
	p, err := a.WithZone("").Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// sessionMaxAge is the session cookie Max-Age in seconds: the current
// session length setting.
func (s *server) sessionMaxAge() int {
	return int(min(s.Sessions.CurrentTTL(), s.Sessions.CurrentMaxAge()).Seconds())
}
