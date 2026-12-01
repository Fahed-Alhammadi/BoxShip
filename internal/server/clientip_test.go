package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
)

func prefixes(s ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, v := range s {
		out = append(out, netip.MustParsePrefix(v))
	}
	return out
}

func reqFrom(remote string, xff ...string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = remote
	for _, v := range xff {
		r.Header.Add("X-Forwarded-For", v)
	}
	return r
}

func TestClientIPIgnoresXFFFromUntrustedPeer(t *testing.T) {
	trusted := prefixes("10.0.0.0/8")
	if got := clientIP(reqFrom("192.0.2.1:5555", "1.1.1.1"), trusted); got != "192.0.2.1" {
		t.Fatalf("got %q", got)
	}
	if got := clientIP(reqFrom("192.0.2.1:5555", "1.1.1.1"), nil); got != "192.0.2.1" {
		t.Fatalf("no trust: got %q", got)
	}
}

func TestClientIPUsesRightmostUntrustedXFF(t *testing.T) {
	cases := []struct {
		name    string
		trusted []netip.Prefix
		xff     []string
		want    string
	}{
		{"rightmost", prefixes("127.0.0.1/32"), []string{"1.1.1.1, 2.2.2.2"}, "2.2.2.2"},
		{"skips trusted hops", prefixes("127.0.0.1/32", "10.0.0.0/8"), []string{"1.1.1.1, 10.0.0.5"}, "1.1.1.1"},
		{"multiple header values", prefixes("127.0.0.1/32"), []string{"1.1.1.1", "3.3.3.3"}, "3.3.3.3"},
		{"all trusted -> peer", prefixes("127.0.0.0/8"), []string{"127.0.0.2"}, "127.0.0.1"},
		{"absent -> peer", prefixes("127.0.0.1/32"), nil, "127.0.0.1"},
		{"unparseable -> peer", prefixes("127.0.0.1/32"), []string{"garbage"}, "127.0.0.1"},
	}
	for _, c := range cases {
		if got := clientIP(reqFrom("127.0.0.1:4000", c.xff...), c.trusted); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func loginVia(h http.Handler, remote, xff, pw string) int {
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"admin","password":"`+pw+`"}`))
	req.RemoteAddr = remote
	req.Header.Set("X-Requested-With", "boxship")
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestRateLimitKeyedByClientBehindTrustedProxy(t *testing.T) {
	h := newTestHandler(t, func(d *Deps) { d.Cfg.TrustedProxies = prefixes("127.0.0.1/32") })
	for i := 0; i < 5; i++ {
		if code := loginVia(h, "127.0.0.1:4000", "203.0.113.1", "wrong password!!"); code != 401 {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	if code := loginVia(h, "127.0.0.1:4000", "203.0.113.1", "wrong password!!"); code != 429 {
		t.Fatalf("client A after 5 failures: %d, want 429", code)
	}
	if code := loginVia(h, "127.0.0.1:4000", "203.0.113.2", "wrong password!!"); code != 401 {
		t.Fatalf("client B: %d, want 401", code)
	}
}

func TestRateLimitIgnoresSpoofedXFFWithoutTrust(t *testing.T) {
	h := newTestHandler(t, nil)
	for i := 0; i < 5; i++ {
		if code := loginVia(h, "192.0.2.1:5555", "203.0.113."+string(rune('1'+i)), "wrong password!!"); code != 401 {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	if code := loginVia(h, "192.0.2.1:5555", "203.0.113.99", testPassword); code != 429 {
		t.Fatalf("spoofed XFF after 5 failures: %d, want 429", code)
	}
}

func TestBlockedAttemptDoesNotExtendBlock(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	h := newTestHandler(t, func(d *Deps) {
		d.Limiter = &auth.LoginLimiter{Max: 5, Window: 15 * time.Minute, Now: clock}
	})
	for i := 0; i < 5; i++ {
		if rec := login(h, "admin", "wrong password!!", nil); rec.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	// The 5th failure is at "now". Keep hammering while blocked.
	for i := 0; i < 10; i++ {
		advance(time.Minute)
		if rec := login(h, "admin", testPassword, nil); rec.Code != 429 {
			t.Fatalf("blocked attempt %d: %d", i, rec.Code)
		}
	}
	advance(5*time.Minute + time.Second) // 15m01s after the 5th failure
	if rec := login(h, "admin", testPassword, nil); rec.Code != 200 {
		t.Fatalf("after window: %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestLimitGroup(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"192.0.2.1", "192.0.2.1"},
		{"::ffff:192.0.2.1", "192.0.2.1"},
		{"2001:db8:1:2:aaaa::1", "2001:db8:1:2::/64"},
		{"2001:db8:1:2:ffff:ffff:ffff:ffff", "2001:db8:1:2::/64"},
		{"2001:db8:1:3::1", "2001:db8:1:3::/64"},
		{"fe80::1%eth0", "fe80::/64"},
		{"not-an-ip", "not-an-ip"},
	} {
		if got := limitGroup(c.in); got != c.want {
			t.Errorf("limitGroup(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// clientIP (logs, display) keeps the full address; only the limiter key
// groups an IPv6 client by its /64, also behind a trusted proxy.
func TestClientIPKeepsFullIPv6(t *testing.T) {
	direct := reqFrom("[2001:db8::1:2]:4000")
	if got := clientIP(direct, nil); got != "2001:db8::1:2" {
		t.Fatalf("clientIP direct %q", got)
	}
	if got := limitIP(direct, nil); got != "2001:db8::/64" {
		t.Fatalf("limitIP direct %q", got)
	}
	proxied := reqFrom("127.0.0.1:4000", "203.0.113.5, 2001:db8:5:6:7::8")
	trusted := prefixes("127.0.0.1/32")
	if got := clientIP(proxied, trusted); got != "2001:db8:5:6:7::8" {
		t.Fatalf("clientIP proxied %q", got)
	}
	if got := limitIP(proxied, trusted); got != "2001:db8:5:6::/64" {
		t.Fatalf("limitIP proxied %q", got)
	}
	// An untrusted peer's X-Forwarded-For is still ignored.
	if got := limitIP(reqFrom("[2001:db8:9::1]:4000", "2001:db8:5:6::1"), trusted); got != "2001:db8:9::/64" {
		t.Fatalf("limitIP untrusted %q", got)
	}
}

// A client that owns a /64 cannot spread password guesses over its
// addresses: they share one limiter key. Another /64 is not affected.
func TestRateLimitGroupsIPv6By64(t *testing.T) {
	for _, via := range []string{"direct", "proxy"} {
		h := newTestHandler(t, func(d *Deps) { d.Cfg.TrustedProxies = prefixes("127.0.0.1/32") })
		from := func(addr string) int {
			if via == "direct" {
				return loginVia(h, "["+addr+"]:4000", "", "wrong password!!")
			}
			return loginVia(h, "127.0.0.1:4000", addr, "wrong password!!")
		}
		for i := 1; i <= 5; i++ {
			if code := from("2001:db8:0:1::" + string(rune('0'+i))); code != 401 {
				t.Fatalf("%s attempt %d: %d", via, i, code)
			}
		}
		if code := from("2001:db8:0:1:ffff::99"); code != 429 {
			t.Fatalf("%s: same /64 after 5 failures: %d, want 429", via, code)
		}
		if code := from("2001:db8:0:2::1"); code != 401 {
			t.Fatalf("%s: other /64: %d, want 401", via, code)
		}
	}
}

// The sign-in limiter key is "login|" + lower-cased username + "|" + the
// client (group), so it cannot meet the agent, 2fa or account keys.
func TestLoginLimitKeyNamespaced(t *testing.T) {
	lim := &auth.LoginLimiter{Max: 5, Window: time.Hour}
	h := newTestHandler(t, func(d *Deps) { d.Limiter = lim })
	for i := 0; i < 5; i++ {
		login(h, "Admin", "wrong password!!", nil)
	}
	if lim.Allowed("login|admin|192.0.2.1") {
		t.Fatal(`failures not counted under "login|admin|192.0.2.1"`)
	}
	if got := loginLimitKey("Bob", "2001:db8::/64"); got != "login|bob|2001:db8::/64" {
		t.Fatalf("key %q", got)
	}
	// Every limiter key family starts with its own tag and "|"; tags hold
	// no "|", and usernames that reach a key are validated (no "|").
	for _, k := range []string{agentLimitKey("192.0.2.1"), secondFactorLimitKey(1), accountLimitKey(1)} {
		if strings.HasPrefix(k, "login|") {
			t.Fatalf("%q shares the login namespace", k)
		}
	}
}

// An invalid username never becomes a limiter key: the answer is the same
// 401 as for an unknown user, and repeated tries never turn into the
// per-username 429. (Each try still counts against the client's attempt
// budget, like any sign-in; the clock moves on so that budget refills.)
func TestLoginInvalidUsernameSame401NoLimiterKey(t *testing.T) {
	lim := &auth.LoginLimiter{Max: 2, Window: time.Hour}
	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h := newTestHandler(t, func(d *Deps) {
		d.Limiter = lim
		d.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); now = now.Add(loginAttemptInterval); return now }
	})
	unknown := login(h, "nobody", "wrong password!!", nil)
	for _, name := range []string{"", "bad name", "a|b", "#AGENT", "-x", strings.Repeat("a", 65), `x\u0000y`} {
		for i := 0; i < 4; i++ {
			rec := login(h, name, "wrong password!!", nil)
			if rec.Code != 401 || rec.Body.String() != unknown.Body.String() {
				t.Fatalf("%q attempt %d: %d %s", name, i, rec.Code, rec.Body)
			}
		}
	}
}

// The invalid-username path waits for an argon2 slot and spends the dummy
// verification like an unknown user, so its timing gives nothing away.
func TestLoginInvalidUsernameUsesVerifySlot(t *testing.T) {
	old := verifyWait
	verifyWait = 50 * time.Millisecond
	t.Cleanup(func() { verifyWait = old })
	s := &server{
		Deps:      Deps{Limiter: &auth.LoginLimiter{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		verifySem: make(chan struct{}, 1),
	}
	s.verifySem <- struct{}{} // every slot busy
	rec := do(http.HandlerFunc(s.handleLogin), "POST", "/api/auth/login",
		`{"username":"not valid!","password":"x"}`, xrw)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code %d, want 503 like a valid username", rec.Code)
	}
}
