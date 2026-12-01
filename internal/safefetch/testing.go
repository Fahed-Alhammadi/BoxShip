package safefetch

// Test support shared with other packages' tests (templates, server, e2e).
// Nothing in the server uses it; it does not import "testing".

import (
	"context"
	"crypto/x509"
	"net/netip"
	"sync/atomic"
)

// TestConfig changes how fetches dial, for tests with local TLS servers.
type TestConfig struct {
	// Roots replaces the system root certificates (e.g. an httptest
	// server's certificate).
	Roots *x509.CertPool
	// AllowLoopback allows 127.0.0.0/8 and ::1, where httptest servers
	// listen. Every other rule stays.
	AllowLoopback bool
	// Lookup replaces DNS for host names (not for IP literals).
	Lookup func(ctx context.Context, host string) ([]netip.Addr, error)
}

type testConfig = TestConfig

var testHook atomic.Pointer[TestConfig]

// SetTestConfig applies c to every fetch until the returned restore func
// runs. For tests only; tests using it must not run in parallel with each
// other.
func SetTestConfig(c TestConfig) (restore func()) {
	old := testHook.Swap(&c)
	return func() { testHook.Store(old) }
}

func currentTestConfig() *TestConfig { return testHook.Load() }

func (c *TestConfig) roots() *x509.CertPool {
	if c == nil {
		return nil
	}
	return c.Roots
}
