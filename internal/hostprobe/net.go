package hostprobe

import (
	"strconv"
	"strings"
)

// virtualIfPrefixes are interfaces that carry no traffic of their own
// (loopback, container and bridge plumbing, overlay tunnels); counting
// them would count container traffic twice. WireGuard ("wg…") is kept: a
// VPN is real traffic.
var virtualIfPrefixes = []string{
	"veth", "docker", "br-", "virbr", "cni", "flannel", "cali", "vxlan", "tun", "tap",
}

// physicalIf reports whether the interface counts towards host traffic.
func physicalIf(name string) bool {
	if name == "lo" {
		return false
	}
	for _, p := range virtualIfPrefixes {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	return true
}

// parseNetDev reads /proc/<pid>/net/dev: the received and transmitted byte
// counters of the physical-looking interfaces (see physicalIf). Header
// lines, malformed lines, invalid names and repeated names are skipped; at
// most MaxNetIfs interfaces are returned (the rest are dropped). The result
// is never nil, so "no interfaces" is told apart from "unavailable".
func parseNetDev(b []byte) []NetIf {
	out := []NetIf{}
	seen := map[string]bool{}
	lines(b, func(line string) {
		if len(out) == MaxNetIfs {
			return
		}
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			return
		}
		name = strings.TrimSpace(name)
		if !ValidNetIfName(name) || !physicalIf(name) || seen[name] {
			return
		}
		f := strings.Fields(rest)
		// rx: bytes packets errs drop fifo frame compressed multicast;
		// tx: bytes …
		if len(f) < 16 {
			return
		}
		rx, err1 := strconv.ParseUint(f[0], 10, 64)
		tx, err2 := strconv.ParseUint(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			return
		}
		seen[name] = true
		out = append(out, NetIf{Name: name, Rx: rx, Tx: tx})
	})
	return out
}
