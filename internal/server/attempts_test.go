package server

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
)

func TestAttemptLimiterBurstAndRefill(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newAttemptLimiter(3, time.Second, 100)
	l.now = func() time.Time { return now }
	for i := range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("attempt %d refused", i)
		}
	}
	ok, after := l.Allow("a")
	if ok || after <= 0 || after > time.Second {
		t.Fatalf("4th attempt: ok %v after %v", ok, after)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("another key is limited too")
	}
	now = now.Add(time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("no attempt after one interval")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("refilled more than one attempt")
	}
	now = now.Add(time.Hour)
	for i := range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("after an hour, attempt %d refused (burst cap)", i)
		}
	}
}

func TestAttemptLimiterBoundedKeys(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newAttemptLimiter(2, time.Second, 10)
	l.now = func() time.Time { return now }
	for i := range 100 {
		now = now.Add(time.Millisecond)
		l.Allow(fmt.Sprint("k", i))
		if len(l.buckets) > 10 {
			t.Fatalf("%d buckets after %d keys", len(l.buckets), i+1)
		}
	}
	if _, kept := l.buckets["k99"]; !kept {
		t.Fatal("the newest key was evicted")
	}
}

// A client that changes the username (or sends malformed ones) on every
// request is limited by address before it reaches an argon2 slot; another
// client still signs in.
func TestLoginFloodLimitedPerClient(t *testing.T) {
	s := &server{
		Deps:          Deps{Limiter: &auth.LoginLimiter{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		verifySem:     make(chan struct{}, 1),
		loginAttempts: newAttemptLimiter(loginAttemptBurst, loginAttemptInterval, loginAttemptClients),
	}
	s.verifySem <- struct{}{} // slots busy: a request that gets past the limiter waits and gives 503
	old := verifyWait
	verifyWait = time.Millisecond
	t.Cleanup(func() { verifyWait = old })
	post := func(addr, user string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/auth/login",
			strings.NewReader(`{"username":"`+user+`","password":"x"}`))
		req.RemoteAddr = addr
		req.Header.Set("X-Requested-With", "boxship")
		rec := httptest.NewRecorder()
		s.handleLogin(rec, req)
		return rec
	}
	for i := range loginAttemptBurst {
		names := []string{"!bad", fmt.Sprint("user", i)}
		if rec := post("203.0.113.9:1000", names[i%2]); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	for _, name := range []string{"!bad", "fresh-name"} {
		rec := post("203.0.113.9:1001", name)
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("flooding client with %q: %d, Retry-After %q", name, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	if rec := post("198.51.100.4:2000", "admin"); rec.Code == http.StatusTooManyRequests {
		t.Fatal("another client is limited too")
	}
}

// Signed-in account checks use their own slots: a full sign-in pool does
// not block them.
func TestAccountSlotsSeparateFromLogin(t *testing.T) {
	s := &server{
		verifySem:  make(chan struct{}, 1),
		accountSem: make(chan struct{}, maxConcurrentAccountChecks),
	}
	s.verifySem <- struct{}{}
	rec := httptest.NewRecorder()
	release := s.acquireVerifySlot(rec, httptest.NewRequest("POST", "/api/account/password", nil))
	if release == nil {
		t.Fatalf("account slot refused while only sign-in slots are busy: %d", rec.Code)
	}
	release()
}

func TestUserConsoleCount(t *testing.T) {
	s := &server{}
	for i := range maxConsolesPerUser {
		if !s.takeUserConsole(7) {
			t.Fatalf("console %d refused", i)
		}
	}
	if s.takeUserConsole(7) {
		t.Fatal("over the per-user cap")
	}
	if !s.takeUserConsole(8) {
		t.Fatal("another user is capped too")
	}
	s.releaseUserConsole(7)
	if !s.takeUserConsole(7) {
		t.Fatal("a released console was not given back")
	}
	for range maxConsolesPerUser {
		s.releaseUserConsole(7)
	}
	s.releaseUserConsole(8)
	if len(s.consolesByUser) != 0 {
		t.Fatalf("entries left: %v", s.consolesByUser)
	}
}

func TestHSTSOnlyOverTLS(t *testing.T) {
	h := securityHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "http://x/", nil))
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("HSTS over plain HTTP")
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "https://x/", nil))
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatal("no HSTS over TLS")
	}
}
