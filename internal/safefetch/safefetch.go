// Package safefetch is BoxShip's one guarded HTTP client for addresses
// that admins or templates name (app-template lists, compose files in Git
// repositories). It exists so the server cannot be turned into a proxy into
// its own networks (SSRF):
//
//   - https only, also after redirects (at most 3); no user info in URLs;
//   - no proxy from the environment, no cookies, no credentials sent;
//   - every IP address is checked when it is dialled, after DNS resolution,
//     so a name that resolves to a public address at one moment and to a
//     private one the next (DNS rebinding) is refused at connect time;
//   - loopback, link-local (incl. cloud metadata), unspecified, multicast,
//     broadcast, reserved, benchmarking and documentation ranges are always
//     refused; private networks (RFC 1918, ULA, CGNAT) only with
//     Options.AllowPrivate; IPv4-mapped, NAT64, 6to4 and similar IPv6 forms
//     are judged by the IPv4 address they carry;
//   - the answer is capped in size and the whole request in time.
package safefetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"syscall"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/version"
)

// Defaults for zero Options fields.
const (
	DefaultTimeout  = 15 * time.Second
	DefaultMaxBytes = 4 << 20
	// MaxRedirects is how many redirects one fetch follows.
	MaxRedirects = 3
)

// Options limit one fetch.
type Options struct {
	// AllowPrivate allows RFC 1918, ULA (fc00::/7) and CGNAT (100.64.0.0/10)
	// addresses. Loopback, link-local, metadata and unspecified addresses
	// stay refused.
	AllowPrivate bool
	// MaxBytes caps the body (0 = DefaultMaxBytes).
	MaxBytes int64
	// Timeout bounds the whole fetch incl. the body (0 = DefaultTimeout).
	Timeout time.Duration
}

// ErrBlocked is wrapped by every refusal of an address.
var ErrBlocked = errors.New("address not allowed")

// ErrTooLarge is returned when the body is over Options.MaxBytes.
var ErrTooLarge = errors.New("answer is too large")

// StatusError is a final answer other than 200 OK.
type StatusError struct {
	Status int
}

func (e *StatusError) Error() string {
	return "the server answered " + strconv.Itoa(e.Status) + " " + http.StatusText(e.Status)
}

// Get fetches rawURL and returns the body of a 200 answer (at most
// o.MaxBytes) and its headers. Any other final status is a *StatusError.
func Get(ctx context.Context, rawURL string, o Options) ([]byte, http.Header, error) {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = DefaultMaxBytes
	}
	if err := checkURL(rawURL); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()

	cfg := currentTestConfig()
	g := &guard{allowPrivate: o.AllowPrivate, test: cfg}
	tr := &http.Transport{
		Proxy:                  nil,
		DialContext:            g.dial,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: cfg.roots()},
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    o.Timeout,
		ResponseHeaderTimeout:  o.Timeout,
		MaxResponseHeaderBytes: 64 << 10,
		DisableKeepAlives:      true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > MaxRedirects {
				return fmt.Errorf("more than %d redirects", MaxRedirects)
			}
			if err := checkURL(req.URL.String()); err != nil {
				return fmt.Errorf("redirect refused: %w", err)
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "boxship/"+version.Version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, cleanErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.Header, &StatusError{Status: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, o.MaxBytes+1))
	if err != nil {
		return nil, nil, cleanErr(err)
	}
	if int64(len(body)) > o.MaxBytes {
		return nil, nil, fmt.Errorf("%w (limit %d KiB)", ErrTooLarge, o.MaxBytes>>10)
	}
	return body, resp.Header, nil
}

// cleanErr removes the *url.Error wrapper (method and URL) so messages stay
// short; the cause is kept for errors.Is.
func cleanErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return errors.New("timed out")
		}
		return ue.Err
	}
	return err
}

// checkURL: https, a host, no user info.
func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("invalid URL")
	}
	if u.Scheme != "https" {
		return errors.New("only https:// addresses are allowed")
	}
	if u.User != nil {
		return errors.New("addresses with a user name or password are not allowed")
	}
	if u.Hostname() == "" {
		return errors.New("address has no host")
	}
	return nil
}

// guard resolves and dials with every address checked.
type guard struct {
	allowPrivate bool
	test         *testConfig
}

func (g *guard) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	pn, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("invalid port %q", port)
	}
	ips, err := g.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Control: g.control}
	var lastErr error
	for _, ip := range ips {
		ip = ip.Unmap()
		if err := g.check(ip); err != nil {
			lastErr = err
			continue
		}
		c, err := d.DialContext(ctx, network, netip.AddrPortFrom(ip, uint16(pn)).String())
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no address found for %s", host)
	}
	return nil, lastErr
}

func (g *guard) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	if g.test != nil && g.test.Lookup != nil {
		return g.test.Lookup(ctx, host)
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// control runs on the socket right before connect, with the address really
// dialled: the last word, whatever resolved it.
func (g *guard) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrBlocked, address)
	}
	return g.check(ap.Addr())
}

func (g *guard) check(ip netip.Addr) error {
	ip = ip.Unmap()
	if g.test != nil && g.test.AllowLoopback && ip.IsLoopback() {
		return nil
	}
	switch Classify(ip) {
	case Public:
		return nil
	case Private:
		if g.allowPrivate {
			return nil
		}
		return fmt.Errorf("%w: %s is on a private network (an administrator can allow private networks in Settings → Server)", ErrBlocked, ip)
	}
	return fmt.Errorf("%w: %s", ErrBlocked, ip)
}

// Class is what an address may be used for.
type Class int

// Address classes.
const (
	Blocked Class = iota // never
	Private              // only with Options.AllowPrivate
	Public
)

func (c Class) String() string {
	switch c {
	case Public:
		return "public"
	case Private:
		return "private"
	}
	return "blocked"
}

func prefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

var (
	blocked4 = prefixes(
		"0.0.0.0/8",          // this network, unspecified
		"127.0.0.0/8",        // loopback
		"169.254.0.0/16",     // link-local, incl. 169.254.169.254 metadata
		"192.0.0.0/24",       // IETF protocol assignments (incl. 192.0.0.192 metadata)
		"192.0.2.0/24",       // documentation
		"198.18.0.0/15",      // benchmarking
		"198.51.100.0/24",    // documentation
		"203.0.113.0/24",     // documentation
		"224.0.0.0/4",        // multicast
		"240.0.0.0/4",        // reserved, incl. 255.255.255.255 broadcast
		"100.100.100.200/32", // cloud metadata inside CGNAT
		"168.63.129.16/32",   // cloud platform host endpoint
	)
	private4 = prefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10")
	blocked6 = prefixes(
		"::/96",             // unspecified, loopback, IPv4-compatible
		"64:ff9b:1::/48",    // local-use NAT64
		"100::/64",          // discard
		"2001::/32",         // Teredo
		"2001:db8::/32",     // documentation
		"2001:2::/48",       // benchmarking
		"fe80::/10",         // link-local
		"fec0::/10",         // site-local (deprecated)
		"ff00::/8",          // multicast
		"fd00:ec2::254/128", // cloud metadata (IPv6)
	)
	private6  = prefixes("fc00::/7")
	nat64     = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour = netip.MustParsePrefix("2002::/16")
)

// Classify says whether ip is public, private or never allowed.
func Classify(ip netip.Addr) Class {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return Blocked
	}
	if ip.Is4() {
		for _, p := range blocked4 {
			if p.Contains(ip) {
				return Blocked
			}
		}
		for _, p := range private4 {
			if p.Contains(ip) {
				return Private
			}
		}
		return Public
	}
	// IPv6 forms that carry an IPv4 address are judged by that address.
	if nat64.Contains(ip) {
		b := ip.As16()
		return Classify(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}))
	}
	if sixToFour.Contains(ip) {
		b := ip.As16()
		return Classify(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}))
	}
	for _, p := range blocked6 {
		if p.Contains(ip) {
			return Blocked
		}
	}
	for _, p := range private6 {
		if p.Contains(ip) {
			return Private
		}
	}
	// Only global unicast (2000::/3) is public.
	if !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return Blocked
	}
	return Public
}
