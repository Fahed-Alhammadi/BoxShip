package server

// The agent endpoint (Milestone 3): agents dial GET /api/agent/connect,
// prove their key (tunnel.AcceptAgent checks the hello, the dialled host
// name and the signature) and are then identified here: by a single-use
// join token the first time, by their pinned key after that. The host ID
// always comes from the server's own records, never from the agent.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
	"github.com/fahed-alhammadi/boxship/internal/version"
)

// Messages agents show in their log (and admins on the host card).
const (
	msgTokenRejected = "join token rejected: it is unknown, expired or already used. Re-pair the host in BoxShip and put the new token in the agent's .env"
	msgUnknownKey    = "this agent's key is not known to the server: add the host in BoxShip (or re-pair it) and set BOXSHIP_JOIN_TOKEN in the agent's .env"
	msgTooManyTokens = "too many rejected join tokens from this address: try again later"
	msgKeyInUse      = "this agent's key is already paired with another host: give each agent its own data folder"
)

// agentRoutes adds GET /agent/connect. It is in publicPaths: the session
// middleware skips it and the handler authenticates the agent itself.
func (s *server) agentRoutes(r chi.Router) {
	r.Get("/agent/connect", s.handleAgentConnect)
}

// agentHandshakeTimeout bounds an agent's whole handshake (hello and
// authentication); a variable so tests can shorten it.
var agentHandshakeTimeout = 5 * time.Second

// maxAgentPendingPerIP caps concurrent agent handshakes from one address
// (the tunnel's gate allows 32 in all).
const maxAgentPendingPerIP = 3

// agentPending counts handshakes in progress per client address. It is
// process-wide like the tunnel's handshake gate it protects.
var agentPending = &pendingByIP{n: map[string]int{}}

type pendingByIP struct {
	mu sync.Mutex
	n  map[string]int
}

func (p *pendingByIP) acquire(ip string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.n[ip] >= maxAgentPendingPerIP {
		return false
	}
	p.n[ip]++
	return true
}

func (p *pendingByIP) release(ip string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.n[ip] <= 1 {
		delete(p.n, ip)
		return
	}
	p.n[ip]--
}

// agentLimitKey keys an address's failed agent authentications in the
// login limiter, by limitGroup (an IPv6 agent by its /64).
// It can never equal another limiter key: each family starts with its own
// tag and "|" ("login|", "2fa|", "account|"), and no tag contains "|".
func agentLimitKey(ip string) string { return "#AGENT|" + limitGroup(ip) }

func (s *server) handleAgentConnect(w http.ResponseWriter, r *http.Request) {
	if s.Hub == nil {
		writeError(w, http.StatusServiceUnavailable, "agents are not supported by this server")
		return
	}
	ip := clientIP(r, s.Cfg.TrustedProxies) // full address: logs, hosts list
	group := limitGroup(ip)                 // rate limits
	// Checked before the shared handshake gate and the upgrade: one address
	// can hold only a few of the gate's slots, so silent sockets from one
	// place cannot lock every other agent out. Nothing before the hello
	// counts as a failed authentication (a plain GET or a silent socket
	// from behind the agent's NAT must not lock the agent out); join-token
	// guessing is limited in authenticateAgent.
	if !agentPending.acquire(group) {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "too many agent connections from this address, try again later")
		return
	}
	defer agentPending.release(group)

	var welcome tunnel.Welcome
	authenticate := func(ctx context.Context, h tunnel.Hello, remote string) (tunnel.Welcome, error) {
		wel, err := s.authenticateAgent(ctx, h, remote)
		welcome = wel
		return wel, err
	}
	sess, err := tunnel.AcceptAgent(w, r, authenticate, tunnel.ServerOptions{
		Version:      version.Version,
		ExpectedHost: s.agentExpectedHost,
		RemoteAddr:   func(*http.Request) string { return ip },
		Logger:       s.Logger,
		Tuning:       tunnel.Tuning{HandshakeTimeout: agentHandshakeTimeout},
	})
	if err != nil {
		var re *tunnel.RefusedError
		switch {
		case errors.As(err, &re):
			s.Logger.Info("agent refused", "remote", ip, "code", int(re.Code), "reason", re.Message)
		case errors.Is(err, tunnel.ErrHandshakeLimit):
			// Every handshake slot is taken (503 sent): worth a warning, as
			// agents everywhere are being turned away for now.
			s.Logger.Warn("agent handshake limit reached; agent told to retry", "remote", ip)
		default:
			s.Logger.Debug("agent handshake failed", "remote", ip, "err", err)
		}
		return
	}
	// The host ID is the one the authenticator found in the hosts table.
	s.Hub.Attach(welcome.HostID, sess, hosts.AgentInfo{Warning: welcome.Warning})
}

// authenticateAgent is the tunnel.Authenticator: the version rule, then the
// join-token or pinned-key lookup. Refusals use 4003 (version) or 4004.
func (s *server) authenticateAgent(ctx context.Context, h tunnel.Hello, remote string) (tunnel.Welcome, error) {
	if msg := s.dialledHostRefusal(ctx, h.DialedHost); msg != "" {
		return tunnel.Welcome{}, &tunnel.RefusedError{Code: tunnel.CloseAuthFailed, Message: msg}
	}
	now := s.now()
	var (
		known    store.HostRow
		knownErr error
		tokenSum [sha256.Size]byte
	)
	// Join tokens are what an attacker could guess: an address with too
	// many rejected tokens is refused before any DB work. A pinned key that
	// passed the signature check is never limited (unknown keys cannot be
	// guessed into anything).
	limitKey := agentLimitKey(remote)
	if h.JoinToken != "" {
		if s.Limiter != nil && !s.Limiter.Allowed(limitKey) {
			return tunnel.Welcome{}, &tunnel.RefusedError{Code: tunnel.CloseAuthFailed, Message: msgTooManyTokens}
		}
		tokenSum = sha256.Sum256([]byte(h.JoinToken))
		known, knownErr = s.Store.HostByJoinToken(ctx, tokenSum[:])
	} else {
		known, knownErr = s.Store.HostByAgentKey(ctx, h.PublicKey)
	}
	if knownErr != nil && !errors.Is(knownErr, store.ErrNotFound) {
		return tunnel.Welcome{}, knownErr
	}

	warning, err := tunnel.CheckCompat(version.Version, h.Version, h.Protocol)
	if err != nil {
		msg := strings.TrimPrefix(err.Error(), tunnel.ErrIncompatible.Error()+": ")
		if knownErr == nil {
			if rerr := s.Store.RecordAgentSeen(ctx, known.ID, now, msg); rerr != nil {
				s.Logger.Warn("record agent refusal", "host", known.ID, "err", rerr)
			}
			s.engines.poke() // the host shows as refused now
		}
		return tunnel.Welcome{}, &tunnel.RefusedError{Code: tunnel.CloseIncompatible, Message: msg}
	}

	row := known
	if h.JoinToken != "" {
		row, err = s.Store.EnrolAgent(ctx, tokenSum[:], h.PublicKey, now)
		switch {
		case errors.Is(err, store.ErrNotFound):
			if s.Limiter != nil {
				s.Limiter.Fail(limitKey)
			}
			return tunnel.Welcome{}, &tunnel.RefusedError{Code: tunnel.CloseAuthFailed, Message: msgTokenRejected}
		case errors.Is(err, store.ErrConflict):
			return tunnel.Welcome{}, &tunnel.RefusedError{Code: tunnel.CloseAuthFailed, Message: msgKeyInUse}
		case err != nil:
			return tunnel.Welcome{}, err
		}
		s.Logger.Info("agent enrolled", "host", row.ID, "fingerprint", hosts.Fingerprint(h.PublicKey), "remote", remote)
	} else if knownErr != nil {
		return tunnel.Welcome{}, &tunnel.RefusedError{Code: tunnel.CloseAuthFailed, Message: msgUnknownKey}
	}
	if err := s.Store.RecordAgentConnect(ctx, row.ID, h.Version, h.Hostname, remote, now); err != nil {
		s.Logger.Warn("record agent connect", "host", row.ID, "err", err)
	}
	return tunnel.Welcome{HostID: row.ID, HostName: row.Name, LogLevel: s.settings().LogLevel, Warning: warning}, nil
}

// dialledHostRefusal closes the handshake relay: an agent tricked into
// dialling a name an attacker controls signs that name, and the attacker can
// send the same name as Host when it relays the handshake here. When
// Settings → Email has a public address, the name an agent dialled must be
// that address's host name (any port), or an IP address: an attacker can
// relay only through a name the agent was pointed at, and an IP address the
// admin typed in is not one an attacker can take over. Without a public
// address nothing changes. The answer is the refusal shown to the agent, or
// "" when the name is fine.
func (s *server) dialledHostRefusal(ctx context.Context, dialled string) string {
	v, _ := s.emailSettings(ctx)
	if v.PublicURL == "" {
		return ""
	}
	u, err := url.Parse(v.PublicURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	name := dialled
	if h, _, err := net.SplitHostPort(dialled); err == nil {
		name = h
	}
	name = strings.TrimSuffix(strings.Trim(name, "[]"), ".")
	if _, err := netip.ParseAddr(name); err == nil {
		return ""
	}
	if strings.EqualFold(name, strings.TrimSuffix(u.Hostname(), ".")) {
		return ""
	}
	return fmt.Sprintf("the agent dialled %q, which is not this server's public address (Settings → Email): set BOXSHIP_SERVER_URL to that address or to an IP address of the server",
		dialled)
}

// agentExpectedHost is the host name an agent must have dialled: the
// request's Host, or X-Forwarded-Host when the peer is a trusted proxy.
func (s *server) agentExpectedHost(r *http.Request) string {
	values := r.Header.Values("X-Forwarded-Host")
	if len(values) == 0 {
		return r.Host
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if peer, err := netip.ParseAddr(host); err != nil || !isTrusted(peer, s.Cfg.TrustedProxies) {
		return r.Host
	}
	// A proxy that appends puts its own value last; anything before it
	// came from the client and is ignored.
	all := strings.Split(strings.Join(values, ","), ",")
	if last := strings.TrimSpace(all[len(all)-1]); last != "" {
		return last
	}
	return r.Host
}
