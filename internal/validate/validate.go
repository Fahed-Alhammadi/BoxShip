// Package validate holds the input rules of the M2 plan's "Input validation"
// table as plain functions, so that the server (path parameters, request
// bodies) and the docker package (ContainerSpec.Validate) share one copy.
// Nothing here talks HTTP; internal/server/validate.go wraps these for
// handlers.
package validate

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/distribution/reference"
)

var (
	reContainerRef  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	reContainerName = regexp.MustCompile(`^/?[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	reImageID       = regexp.MustCompile(`^(sha256:)?[a-f0-9]{12,64}$`)
	reNetworkRef    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	reVolumeName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
	reVolumeDriver  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:-]{0,127}$`)
	reExecUser      = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}(:[A-Za-z0-9_.-]{1,64})?$`)
	reBuildArgKey   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	reUnsafeFile    = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// Limits from the validation table and the security rules.
const (
	MaxImageRef      = 512
	MaxEnvEntries    = 1000
	MaxEnvEntryBytes = 32 << 10
	MaxLabelKey      = 256
	MaxLabelValue    = 4 << 10
	MaxExecArgs      = 16
	MaxExecArgBytes  = 256
	MaxGitURL        = 2048
	MaxBrowsePath    = 4096
)

// ContainerRef: a container ID (full or short) or name in a URL path.
func ContainerRef(s string) bool { return reContainerRef.MatchString(s) }

// ContainerName: a container name in a request body (Docker's rule; a
// leading "/" is allowed).
func ContainerName(s string) bool { return reContainerName.MatchString(s) }

// ImageID: an image ID in a URL path, 12-64 lowercase hex with an optional
// "sha256:" prefix.
func ImageID(s string) bool { return reImageID.MatchString(s) }

// NetworkRef: a network ID or name in a URL path.
func NetworkRef(s string) bool { return reNetworkRef.MatchString(s) }

// VolumeName: a volume name in a URL path or body.
func VolumeName(s string) bool { return reVolumeName.MatchString(s) }

// VolumeDriver: a volume driver name ("local", "org/plugin:tag").
func VolumeDriver(s string) bool { return reVolumeDriver.MatchString(s) }

// ExecUser: the optional console user, "name", "uid" or "user:group".
func ExecUser(s string) bool { return reExecUser.MatchString(s) }

// BuildArgKey: a build argument name.
func BuildArgKey(s string) bool { return reBuildArgKey.MatchString(s) }

// ImageRef parses an image reference from a body or query ("nginx",
// "ghcr.io/o/app:1.2", "busybox@sha256:…") into its normalized form.
func ImageRef(s string) (reference.Named, error) {
	if s == "" || len(s) > MaxImageRef {
		return nil, fmt.Errorf("image reference must be 1-%d characters", MaxImageRef)
	}
	ref, err := reference.ParseNormalizedNamed(s)
	if err != nil {
		return nil, fmt.Errorf("invalid image reference: %w", err)
	}
	// The parser reads an upper-case first component ("UPPER/case") as a
	// registry host. Accept only hosts that look like one.
	if d := reference.Domain(ref); !strings.ContainsAny(d, ".:") && d != "localhost" {
		return nil, errors.New("invalid image reference: repository name must be lowercase")
	}
	return ref, nil
}

// TagRef parses a reference used as a tag (tag, build tags, untag): it must
// not carry a digest. A missing tag becomes "latest".
func TagRef(s string) (reference.NamedTagged, error) {
	ref, err := ImageRef(s)
	if err != nil {
		return nil, err
	}
	if _, ok := ref.(reference.Digested); ok {
		return nil, errors.New("a tag must not contain a digest")
	}
	tagged, ok := reference.TagNameOnly(ref).(reference.NamedTagged)
	if !ok {
		return nil, errors.New("invalid tag")
	}
	return tagged, nil
}

// Prefix parses a subnet in CIDR notation ("10.0.0.0/24"). The address must
// be the network address (no host bits set).
func Prefix(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("invalid subnet %q", s)
	}
	if p != p.Masked() {
		return netip.Prefix{}, fmt.Errorf("subnet %q has host bits set (use %s)", s, p.Masked())
	}
	return p, nil
}

// Addr parses an IPv4 or IPv6 address (no zone).
func Addr(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, fmt.Errorf("invalid IP address %q", s)
	}
	return a, nil
}

// AddrIn reports whether a lies inside p.
func AddrIn(a netip.Addr, p netip.Prefix) bool { return p.Contains(a.Unmap()) }

// PrefixWithin reports whether inner (e.g. an IP range) lies inside outer.
func PrefixWithin(inner, outer netip.Prefix) bool {
	return inner.Bits() >= outer.Bits() && outer.Contains(inner.Addr())
}

// Port: a TCP/UDP/SCTP port number, 1-65535.
func Port(n int) bool { return n >= 1 && n <= 65535 }

// Protocol: "tcp", "udp" or "sctp".
func Protocol(s string) bool { return s == "tcp" || s == "udp" || s == "sctp" }

// HostIP: a publish address, empty (all interfaces) or a valid IP.
func HostIP(s string) bool {
	if s == "" {
		return true
	}
	_, err := Addr(s)
	return err == nil
}

// EnvEntry checks one "KEY=value" entry.
func EnvEntry(s string) error {
	if len(s) > MaxEnvEntryBytes {
		return fmt.Errorf("must be at most %d KiB", MaxEnvEntryBytes>>10)
	}
	if strings.IndexByte(s, 0) >= 0 {
		return errors.New("must not contain NUL")
	}
	k, _, ok := strings.Cut(s, "=")
	if !ok {
		return errors.New("must be KEY=value")
	}
	if k == "" {
		return errors.New("name must not be empty")
	}
	return nil
}

// EnvList checks a whole environment; the error names the failing index.
func EnvList(env []string) (index int, err error) {
	if len(env) > MaxEnvEntries {
		return -1, fmt.Errorf("at most %d variables", MaxEnvEntries)
	}
	for i, e := range env {
		if err := EnvEntry(e); err != nil {
			return i, err
		}
	}
	return -1, nil
}

// LabelKey: a label or driver option key, 1-256 bytes, no NUL or "=".
func LabelKey(s string) bool {
	return s != "" && len(s) <= MaxLabelKey && !strings.ContainsAny(s, "=\x00")
}

// LabelValue: a label or driver option value, at most 4 KiB, no NUL.
func LabelValue(s string) bool {
	return len(s) <= MaxLabelValue && strings.IndexByte(s, 0) < 0
}

// Labels checks a label or driver option map; the error names the bad key.
func Labels(m map[string]string) (key string, err error) {
	for k, v := range m {
		if !LabelKey(k) {
			return k, fmt.Errorf("invalid key %q", k)
		}
		if !LabelValue(v) {
			return k, fmt.Errorf("value of %q is too long or contains NUL", k)
		}
	}
	return "", nil
}

// capabilities are the Linux capability names the engine accepts.
var capabilities = map[string]bool{}

func init() {
	for _, c := range strings.Fields(`AUDIT_CONTROL AUDIT_READ AUDIT_WRITE BLOCK_SUSPEND BPF
		CHECKPOINT_RESTORE CHOWN DAC_OVERRIDE DAC_READ_SEARCH FOWNER FSETID IPC_LOCK IPC_OWNER
		KILL LEASE LINUX_IMMUTABLE MAC_ADMIN MAC_OVERRIDE MKNOD NET_ADMIN NET_BIND_SERVICE
		NET_BROADCAST NET_RAW PERFMON SETFCAP SETGID SETPCAP SETUID SYS_ADMIN SYS_BOOT
		SYS_CHROOT SYS_MODULE SYS_NICE SYS_PACCT SYS_PTRACE SYS_RAWIO SYS_RESOURCE SYS_TIME
		SYS_TTY_CONFIG SYSLOG WAKE_ALARM`) {
		capabilities[c] = true
	}
}

// Capability: a Linux capability name, with or without "CAP_", any case,
// or "ALL".
func Capability(s string) bool {
	u := strings.ToUpper(s)
	if u == "ALL" {
		return true
	}
	return capabilities[strings.TrimPrefix(u, "CAP_")]
}

// AbsPath: an absolute, already-clean path ("/srv/data"; not "srv",
// "/a/../b", "/a/").
func AbsPath(s string) bool {
	return strings.HasPrefix(s, "/") && path.Clean(s) == s && strings.IndexByte(s, 0) < 0
}

// DevicePath: a host device path under /dev/.
func DevicePath(s string) bool { return AbsPath(s) && strings.HasPrefix(s, "/dev/") }

// DevicePerms: cgroup device permissions, a non-empty subset of "rwm"
// without repeats.
func DevicePerms(s string) bool {
	if s == "" || len(s) > 3 {
		return false
	}
	seen := map[rune]bool{}
	for _, r := range s {
		if !strings.ContainsRune("rwm", r) || seen[r] {
			return false
		}
		seen[r] = true
	}
	return true
}

// ExecCmd checks a console command: 1-16 arguments, each 1-256 bytes, no NUL.
func ExecCmd(argv []string) error {
	if len(argv) == 0 || len(argv) > MaxExecArgs {
		return fmt.Errorf("command must have 1-%d arguments", MaxExecArgs)
	}
	for _, a := range argv {
		if a == "" || len(a) > MaxExecArgBytes || strings.IndexByte(a, 0) >= 0 {
			return fmt.Errorf("each argument must be 1-%d bytes without NUL", MaxExecArgBytes)
		}
	}
	return nil
}

// GitURL checks a build context URL: https only (optionally "#ref[:subdir]"),
// at most 2048 characters, no userinfo, no whitespace or control characters.
func GitURL(s string) error {
	if s == "" || len(s) > MaxGitURL {
		return fmt.Errorf("Git URL must be 1-%d characters", MaxGitURL)
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return errors.New("Git URL must not contain spaces or control characters")
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return errors.New("invalid Git URL")
	}
	if u.Scheme != "https" {
		return errors.New("Git URL must start with https://")
	}
	if u.User != nil {
		return errors.New("Git URL must not contain a user name or password")
	}
	if u.Host == "" {
		return errors.New("Git URL has no host")
	}
	return nil
}

// RelPath checks a path inside an uploaded context (e.g. the Dockerfile
// path): relative, clean, no "..", no NUL.
func RelPath(s string) bool {
	return s != "" && !strings.HasPrefix(s, "/") && strings.IndexByte(s, 0) < 0 &&
		path.Clean(s) == s && s != ".." && !strings.HasPrefix(s, "../")
}

// BrowsePath checks a volume-browser path: "" is the volume root, otherwise
// a clean relative path ("a/b.txt"), UTF-8, at most 4096 bytes, no NUL, no
// "..", "//", "./" or trailing slash.
func BrowsePath(s string) bool {
	if s == "" {
		return true
	}
	if len(s) > MaxBrowsePath || !utf8.ValidString(s) || strings.IndexByte(s, 0) >= 0 {
		return false
	}
	return path.Clean("/"+s) == "/"+s
}

// Filename reduces a name to [A-Za-z0-9._-] for Content-Disposition, never
// returning "", "." or "..".
func Filename(s, fallback string) string {
	out := strings.Trim(reUnsafeFile.ReplaceAllString(s, "_"), "._")
	if out == "" {
		return fallback
	}
	if len(out) > 128 {
		out = out[:128]
	}
	return out
}
