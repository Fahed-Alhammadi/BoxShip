package server

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/config"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestProxyWarningOncePerPeer(t *testing.T) {
	var logs syncBuffer
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	h := newTestHandler(t, func(d *Deps) {
		d.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		d.Cfg = config.Config{TrustedProxies: prefixes("10.0.0.0/8")}
		d.Now = func() time.Time { return now }
	})
	count := func() int { return strings.Count(logs.String(), "X-Forwarded-For") }
	req := func(remote, xff string) {
		hdr := map[string]string{}
		if xff != "" {
			hdr["X-Forwarded-For"] = xff
		}
		r := do(h, "GET", "/api/health", "", hdr)
		_ = r
		_ = remote
	}
	// do() always uses 192.0.2.1 as the peer.
	req("192.0.2.1", "203.0.113.9")
	req("192.0.2.1", "203.0.113.10")
	if n := count(); n != 1 {
		t.Fatalf("warnings %d, want 1:\n%s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "BOXSHIP_TRUSTED_PROXIES") || !strings.Contains(logs.String(), "192.0.2.1") {
		t.Fatalf("log %s", logs.String())
	}
	// No header, no warning.
	req("192.0.2.1", "")
	// An hour later the same peer is reported again.
	now = now.Add(61 * time.Minute)
	req("192.0.2.1", "203.0.113.9")
	if n := count(); n != 2 {
		t.Fatalf("warnings after an hour %d, want 2", n)
	}
}

func TestProxyWarningSkipsTrustedPeer(t *testing.T) {
	var logs syncBuffer
	var p proxyWarner
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	r := reqFrom("10.1.2.3:443", "203.0.113.9")
	p.check(r, prefixes("10.0.0.0/8"), logger, time.Now())
	if logs.String() != "" {
		t.Fatalf("warned for a trusted proxy: %s", logs.String())
	}
	r = reqFrom("198.51.100.1:443", "203.0.113.9")
	p.check(r, prefixes("10.0.0.0/8"), logger, time.Now())
	if !strings.Contains(logs.String(), "198.51.100.1") {
		t.Fatalf("no warning: %s", logs.String())
	}
}
