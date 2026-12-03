package validate

import (
	"strings"
	"testing"
)

func TestHostAddress(t *testing.T) {
	for _, ok := range []string{"192.168.1.10", "nas", "nas.local", "apps.example.com", "2001:db8::1", "::1", "a-b.example"} {
		if !HostAddress(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "http://nas", "nas:8080", "nas/path", "user@nas", "nas .local", "-nas", "nas-", "a..b",
		"fe80::1%eth0", "[::1]", "nas?x=1", "javascript:alert(1)", strings.Repeat("a", 254)} {
		if HostAddress(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
