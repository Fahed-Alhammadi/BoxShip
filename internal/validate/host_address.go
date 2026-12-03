package validate

import (
	"net/netip"
	"regexp"
	"strings"
)

var reDNSName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// HostAddress: the address a host's published ports are reached at,
// already trimmed: an IPv4 or IPv6 address, or a domain name of at most
// 253 characters. No scheme, port, path or user part: links are built as
// http(s)://address:port by the web UI.
func HostAddress(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Zone() == ""
	}
	return !strings.Contains(s, ":") && reDNSName.MatchString(s)
}
