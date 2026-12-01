package validate

import (
	"strings"
	"testing"
	"time"
)

func TestMetricsRange(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"": 24 * time.Hour, "1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour,
		"72h": 72 * time.Hour, "168h": 168 * time.Hour,
	} {
		if d, ok := MetricsRange(in); !ok || d != want {
			t.Errorf("MetricsRange(%q) = %v %v, want %v", in, d, ok, want)
		}
	}
	for _, in := range []string{"2h", "1d", "7d", "60m", "24H", " 24h", "-1h", "0h", "1h0m0s", "8760h"} {
		if _, ok := MetricsRange(in); ok {
			t.Errorf("MetricsRange(%q) accepted", in)
		}
	}
}

func TestDockerDataRoot(t *testing.T) {
	for _, s := range []string{"/var/lib/docker", "/mnt/data/docker", "/data", "/procfs/x", "/system"} {
		if !DockerDataRoot(s) {
			t.Errorf("DockerDataRoot(%q) = false", s)
		}
	}
	for _, s := range []string{"", "/", "var/lib/docker", "/var/lib/docker/", "/var/../etc", "/proc", "/proc/1/root",
		"/sys/fs", "/dev", "/dev/sda", "/a\x00b", "/" + strings.Repeat("a", 4096)} {
		if DockerDataRoot(s) {
			t.Errorf("DockerDataRoot(%q) = true", s)
		}
	}
}
