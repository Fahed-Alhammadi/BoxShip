package server

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// wsSessionRecheck is how often a long-lived socket (console, stats)
// checks the sign-in session it was opened with, so sign-out, session
// revocation or a password change also ends open sockets. The check does not
// count as use: a tab left open does not keep a session alive. Nanoseconds; an
// atomic so tests can shorten it while sockets from earlier tests run.
var wsSessionRecheck atomic.Int64

func init() { wsSessionRecheck.Store(int64(30 * time.Second)) }

// sessionToken is the session cookie of the request ("" without one).
func sessionToken(r *http.Request) string {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// Reasons watchSessionAndAccess passes to ended (shown to the user).
const (
	reasonSessionEnded = "your session ended; sign in again"
	reasonAccessEnded  = "you no longer have access to this host"
	reasonHostRemoved  = "this host was removed"
	reasonAdminEnded   = "only administrators can use a console in BoxShip's own containers"
)

// watchSessionAndAccess calls ended once, and returns, when the session
// behind token is no longer valid, its user may no longer use hostID, or
// the host is gone. Every long-lived socket on a host (logs, console,
// stats, events) runs it, so sign-out, a revoked session or a revoked grant
// also ends sockets that are already open (within wsSessionRecheck). It
// returns when ctx ends. Database errors are not treated as an end: the
// next tick tries again.
func (s *server) watchSessionAndAccess(ctx context.Context, token, hostID string, ended func(reason string)) {
	s.watchSocket(ctx, token, hostID, false, ended)
}

// watchSocket is watchSessionAndAccess; with adminOnly it also ends the
// socket once the user is no longer an admin (a console in a protected
// BoxShip container, which only admins may open). A demotion through
// the API already ends the user's sessions; this also covers any other
// way the role changes.
func (s *server) watchSocket(ctx context.Context, token, hostID string, adminOnly bool, ended func(reason string)) {
	t := time.NewTicker(time.Duration(wsSessionRecheck.Load()))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		user, err := s.Sessions.Check(ctx, token)
		if errors.Is(err, auth.ErrInvalidSession) {
			ended(reasonSessionEnded)
			return
		}
		if err != nil {
			continue
		}
		if adminOnly && !user.IsAdmin {
			ended(reasonAdminEnded)
			return
		}
		if ok, err := s.canUseHost(ctx, user, hostID); err == nil && !ok {
			ended(reasonAccessEnded)
			return
		}
		if _, _, err := s.Hosts.Get(ctx, hostID); errors.Is(err, hosts.ErrUnknownHost) {
			ended(reasonHostRemoved)
			return
		}
	}
}
