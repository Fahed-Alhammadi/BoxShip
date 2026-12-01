package validate

import (
	"strings"
	"time"
)

// MetricsRanges are the accepted history ranges, shortest first.
var MetricsRanges = []string{"1h", "6h", "24h", "72h", "168h"}

// DefaultMetricsRange is used when the query has no range.
const DefaultMetricsRange = "24h"

// MaxDataRoot caps the Docker data root path reported by an engine.
const MaxDataRoot = 4096

// MetricsRange parses a history range from a query ("" means the default,
// 24h). Only the values in MetricsRanges are accepted.
func MetricsRange(s string) (time.Duration, bool) {
	if s == "" {
		s = DefaultMetricsRange
	}
	for _, r := range MetricsRanges {
		if s == r {
			d, err := time.ParseDuration(s)
			return d, err == nil
		}
	}
	return 0, false
}

// DockerDataRoot: the data root from an engine's "docker info", used as a
// bind source for the disk helper. It must be an absolute clean path of at
// most MaxDataRoot bytes and not under /proc, /sys or /dev.
func DockerDataRoot(s string) bool {
	if len(s) > MaxDataRoot || !AbsPath(s) || s == "/" {
		return false
	}
	for _, p := range []string{"/proc", "/sys", "/dev"} {
		if s == p || strings.HasPrefix(s, p+"/") {
			return false
		}
	}
	return true
}
