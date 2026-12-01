package safefetch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		ip   string
		want Class
	}{
		{"8.8.8.8", Public},
		{"1.1.1.1", Public},
		{"140.82.112.3", Public},
		{"2606:4700:4700::1111", Public},
		{"10.1.2.3", Private},
		{"172.16.0.1", Private},
		{"172.31.255.255", Private},
		{"172.32.0.1", Public},
		{"192.168.1.10", Private},
		{"100.64.0.1", Private},
		{"100.127.255.255", Private},
		{"fd12:3456::1", Private},
		{"fc00::1", Private},
		{"127.0.0.1", Blocked},
		{"127.255.255.254", Blocked},
		{"0.0.0.0", Blocked},
		{"0.1.2.3", Blocked},
		{"169.254.169.254", Blocked},
		{"169.254.1.1", Blocked},
		{"100.100.100.200", Blocked},
		{"192.0.0.192", Blocked},
		{"168.63.129.16", Blocked},
		{"224.0.0.1", Blocked},
		{"239.255.255.250", Blocked},
		{"255.255.255.255", Blocked},
		{"240.0.0.1", Blocked},
		{"198.18.0.1", Blocked},
		{"198.19.255.255", Blocked},
		{"192.0.2.1", Blocked},
		{"198.51.100.1", Blocked},
		{"203.0.113.9", Blocked},
		{"::", Blocked},
		{"::1", Blocked},
		{"::127.0.0.1", Blocked},
		{"fe80::1", Blocked},
		{"fec0::1", Blocked},
		{"ff02::1", Blocked},
		{"2001:db8::1", Blocked},
		{"2001::1", Blocked},
		{"fd00:ec2::254", Blocked},
		{"100::1", Blocked},
		// IPv6 forms that carry IPv4 are judged by the IPv4 address.
		{"::ffff:127.0.0.1", Blocked},
		{"::ffff:169.254.169.254", Blocked},
		{"::ffff:10.0.0.1", Private},
		{"::ffff:8.8.8.8", Public},
		{"64:ff9b::7f00:1", Blocked},    // NAT64 127.0.0.1
		{"64:ff9b::a9fe:a9fe", Blocked}, // NAT64 169.254.169.254
		{"64:ff9b::a00:1", Private},     // NAT64 10.0.0.1
		{"64:ff9b::808:808", Public},    // NAT64 8.8.8.8
		{"64:ff9b:1::1", Blocked},       // local-use NAT64
		{"2002:7f00:1::1", Blocked},     // 6to4 127.0.0.1
		{"2002:c0a8:101::1", Private},   // 6to4 192.168.1.1
		{"2002:808:808::1", Public},     // 6to4 8.8.8.8
		{"3fff::1", Public},             // global unicast
		{"4000::1", Blocked},            // not global unicast
	}
	for _, c := range cases {
		if got := Classify(netip.MustParseAddr(c.ip)); got != c.want {
			t.Errorf("Classify(%s) = %v, want %v", c.ip, got, c.want)
		}
	}
}

func TestAllowPrivateRules(t *testing.T) {
	for _, c := range []struct {
		ip           string
		allowPrivate bool
		ok           bool
	}{
		{"10.0.0.1", false, false},
		{"10.0.0.1", true, true},
		{"fd00::1", true, true},
		{"100.64.1.1", true, true},
		{"127.0.0.1", true, false},
		{"169.254.169.254", true, false},
		{"0.0.0.0", true, false},
		{"::1", true, false},
		{"fe80::1", true, false},
		{"fd00:ec2::254", true, false},
		{"8.8.8.8", false, true},
	} {
		g := &guard{allowPrivate: c.allowPrivate}
		err := g.check(netip.MustParseAddr(c.ip))
		if (err == nil) != c.ok {
			t.Errorf("%s allowPrivate=%v: %v", c.ip, c.allowPrivate, err)
		}
		if err != nil && !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: error does not wrap ErrBlocked: %v", c.ip, err)
		}
		// The socket-level check (what the dialler really connects to)
		// follows the same rules.
		if err := g.control("tcp", netip.AddrPortFrom(netip.MustParseAddr(c.ip), 443).String(), nil); (err == nil) != c.ok {
			t.Errorf("control %s allowPrivate=%v: %v", c.ip, c.allowPrivate, err)
		}
	}
}

// tlsServer starts an httptest TLS server and points fetches at it: its
// certificate is trusted, loopback allowed, and "example.com" (a name in
// the test certificate) resolves to it.
func tlsServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	restore := SetTestConfig(TestConfig{
		Roots:         srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
		AllowLoopback: true,
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
	})
	t.Cleanup(restore)
	return srv
}

func port(srv *httptest.Server) string {
	return srv.URL[strings.LastIndex(srv.URL, ":")+1:]
}

func TestGetFetchesBody(t *testing.T) {
	var ua, cookie, auth atomic.Value
	srv := tlsServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua.Store(r.UserAgent())
		cookie.Store(r.Header.Get("Cookie"))
		auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	body, hdr, err := Get(context.Background(), "https://example.com:"+port(srv)+"/list.json", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != `{"ok":true}` || hdr.Get("Content-Type") != "application/json" {
		t.Fatalf("body %q header %v", body, hdr)
	}
	if !strings.HasPrefix(ua.Load().(string), "boxship/") || cookie.Load().(string) != "" || auth.Load().(string) != "" {
		t.Fatalf("ua %q cookie %q auth %q", ua.Load(), cookie.Load(), auth.Load())
	}
}

func TestGetRefusesURLs(t *testing.T) {
	for _, u := range []string{
		"http://example.com/x",
		"ftp://example.com/x",
		"https://user:pw@example.com/x",
		"https://user@example.com/x",
		"https:///x",
		"file:///etc/passwd",
		"://bad",
	} {
		if _, _, err := Get(context.Background(), u, Options{}); err == nil {
			t.Errorf("%s: fetched", u)
		}
	}
}

// Without the test hook, loopback is refused at dial time even when the
// URL names it directly.
func TestGetRefusesLoopbackAndMetadata(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer srv.Close()
	for _, u := range []string{
		srv.URL + "/",
		"https://[::1]:" + port(srv) + "/",
		"https://169.254.169.254/latest/meta-data/",
		"https://0.0.0.0:" + port(srv) + "/",
	} {
		_, _, err := Get(context.Background(), u, Options{AllowPrivate: true, Timeout: 2 * time.Second})
		if !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: %v, want ErrBlocked", u, err)
		}
	}
}

// A name that resolves to a private address (as a rebinding DNS server
// would answer at connect time) is refused when dialled, whatever the name
// looks like.
func TestDNSRebindingRefusedAtDial(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("secret")) }))
	defer srv.Close()
	var calls atomic.Int32
	restore := SetTestConfig(TestConfig{
		Roots: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			// First answer public (what a check before connecting would
			// have seen), every later answer the loopback address.
			if calls.Add(1) == 1 {
				return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
	})
	defer restore()
	// Consume the "public" answer so the dial gets the rebinding one.
	_, _ = currentTestConfig().Lookup(context.Background(), "example.com")
	_, _, err := Get(context.Background(), "https://example.com:"+port(srv)+"/", Options{AllowPrivate: true, Timeout: 2 * time.Second})
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("got %v, want ErrBlocked", err)
	}
	// A private (RFC 1918) answer is refused without AllowPrivate.
	restore2 := SetTestConfig(TestConfig{Lookup: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
	}})
	defer restore2()
	_, _, err = Get(context.Background(), "https://example.com/", Options{Timeout: 2 * time.Second})
	if !errors.Is(err, ErrBlocked) || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("private: %v", err)
	}
}

func TestRedirects(t *testing.T) {
	var srv *httptest.Server
	srv = tlsServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-http":
			http.Redirect(w, r, "http://example.com:"+port(srv)+"/final", http.StatusFound)
		case "/to-metadata":
			http.Redirect(w, r, "https://169.254.169.254/latest/", http.StatusFound)
		case "/to-userinfo":
			http.Redirect(w, r, "https://u:p@example.com:"+port(srv)+"/final", http.StatusFound)
		case "/one":
			http.Redirect(w, r, "/final", http.StatusMovedPermanently)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/final":
			_, _ = w.Write([]byte("final"))
		}
	}))
	base := "https://example.com:" + port(srv)
	if body, _, err := Get(context.Background(), base+"/one", Options{}); err != nil || string(body) != "final" {
		t.Fatalf("same-host redirect: %q %v", body, err)
	}
	for _, p := range []string{"/to-http", "/to-userinfo", "/loop"} {
		if _, _, err := Get(context.Background(), base+p, Options{}); err == nil {
			t.Errorf("%s: followed", p)
		}
	}
	if _, _, err := Get(context.Background(), base+"/to-metadata", Options{AllowPrivate: true, Timeout: 2 * time.Second}); !errors.Is(err, ErrBlocked) {
		t.Errorf("redirect to metadata: %v", err)
	}
}

func TestSizeCapStatusAndTimeout(t *testing.T) {
	srv := tlsServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("a", 2048)))
		case "/exact":
			_, _ = w.Write([]byte(strings.Repeat("a", 1024)))
		case "/missing":
			http.NotFound(w, r)
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}
	}))
	base := "https://example.com:" + port(srv)
	if _, _, err := Get(context.Background(), base+"/big", Options{MaxBytes: 1024}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big: %v", err)
	}
	if body, _, err := Get(context.Background(), base+"/exact", Options{MaxBytes: 1024}); err != nil || len(body) != 1024 {
		t.Errorf("exact: %d %v", len(body), err)
	}
	var se *StatusError
	if _, _, err := Get(context.Background(), base+"/missing", Options{}); !errors.As(err, &se) || se.Status != 404 {
		t.Errorf("missing: %v", err)
	}
	start := time.Now()
	_, _, err := Get(context.Background(), base+"/slow", Options{Timeout: 200 * time.Millisecond})
	if err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("slow: %v after %v", err, time.Since(start))
	}
}

// Proxy settings in the environment are ignored: the guard dials itself.
func TestIgnoresProxyEnv(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	srv := tlsServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("direct")) }))
	if body, _, err := Get(context.Background(), "https://example.com:"+port(srv)+"/", Options{}); err != nil || string(body) != "direct" {
		t.Fatalf("%q %v", body, err)
	}
}
