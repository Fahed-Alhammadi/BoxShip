package validate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/distribution/reference"
)

// Milestone 6 (image updates and self-update) input rules.

var (
	reDigest         = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	reJobID          = regexp.MustCompile(`^[0-9a-f]{16}$`)
	reRollbackPart   = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)
	reVersionLabel   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]{1,32})?$`)
	reComposeService = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	reRollbackUnsafe = regexp.MustCompile(`[^a-zA-Z0-9_.-]`)
)

// Limits of the Milestone 6 rules.
const (
	// MaxUpdateRef caps an image reference that an update targets.
	MaxUpdateRef = 255
	// RollbackRepo is the local repository that pins the previous image of
	// an update ("boxship-rollback:<target>"). It is never pushed.
	RollbackRepo = "boxship-rollback"
	// UnknownVersion is what VersionLabel returns for a label that is not a
	// version.
	UnknownVersion = "unknown"
	// MaxStackUpdateServices caps the services of one stack update body.
	MaxStackUpdateServices = 64
)

// Digest: a content digest "sha256:" + 64 lowercase hex (a registry
// manifest or index digest).
func Digest(s string) bool { return reDigest.MatchString(s) }

// FullImageID: a full image ID ("sha256:" + 64 lowercase hex), never a
// prefix. (ImageID accepts the short forms used in URL paths.)
func FullImageID(s string) bool { return reDigest.MatchString(s) }

// JobID: an update job ID, 16 lowercase hex.
func JobID(s string) bool { return reJobID.MatchString(s) }

// ComposeServiceName: a compose service name in an update body.
func ComposeServiceName(s string) bool { return reComposeService.MatchString(s) }

// UpdateRef parses the image reference an update targets: at most 255
// bytes, no control or format characters, tagged (a missing tag becomes
// "latest") and never digested or an image ID. The result is normalized
// ("nginx" → "docker.io/library/nginx:latest").
func UpdateRef(s string) (reference.NamedTagged, error) {
	if s == "" || len(s) > MaxUpdateRef {
		return nil, errors.New("image reference must be 1-255 characters")
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			return nil, errors.New("image reference contains control, space or format characters")
		}
	}
	if strings.HasPrefix(s, "sha256:") {
		return nil, errors.New("an image ID is not an updatable reference")
	}
	ref, err := ImageRef(s)
	if err != nil {
		return nil, err
	}
	if _, ok := ref.(reference.Digested); ok {
		return nil, errors.New("a reference pinned by digest cannot be updated")
	}
	tagged, ok := reference.TagNameOnly(ref).(reference.NamedTagged)
	if !ok {
		return nil, errors.New("invalid tag")
	}
	return tagged, nil
}

// RollbackTag is the local tag that pins the previous image of an update:
// RollbackRepo + ":" + "c.<container>" (kind "container"), "s.<stack>.<service>"
// (kind "stack"), "server" or "agent". The result is always a valid tag:
// characters a tag cannot hold are replaced, and a tag part longer than 128
// bytes (or one that had to be changed) becomes its first 100 bytes, "." and
// 8 hex of the SHA-256 of the original, so different targets keep different
// tags.
func RollbackTag(kind, target, service string) string {
	var part string
	switch kind {
	case "container":
		part = "c." + strings.TrimPrefix(target, "/")
	case "stack":
		part = "s." + target + "." + service
	case "server", "agent":
		part = kind
	default:
		part = "x." + kind + "." + target + "." + service
	}
	if reRollbackPart.MatchString(part) {
		return RollbackRepo + ":" + part
	}
	sum := sha256.Sum256([]byte(part))
	clean := reRollbackUnsafe.ReplaceAllString(part, "_")
	if len(clean) > 100 {
		clean = clean[:100]
	}
	if clean == "" || clean[0] == '.' || clean[0] == '-' {
		clean = "_" + clean
		if len(clean) > 100 {
			clean = clean[:100]
		}
	}
	// "h." marks the hashed form: the direct form always starts with "c.",
	// "s.", "x.", "server" or "agent", so a crafted name can never produce a
	// tag that is another target's hashed tag.
	return RollbackRepo + ":h." + clean + "." + hex.EncodeToString(sum[:4])
}

// VersionLabel checks an image's org.opencontainers.image.version label:
// "X.Y.Z" or "X.Y.Z-pre" (pre-release up to 32 characters). Anything else
// is "unknown" (the UI then shows the digest only).
func VersionLabel(s string) (string, bool) {
	if reVersionLabel.MatchString(s) {
		return s, true
	}
	return UnknownVersion, false
}

// CompareVersions orders two version labels by semantic versioning,
// pre-releases included ("1.0.0-rc.1" < "1.0.0"): -1, 0 or 1. ok is false
// when either is not a version (VersionLabel).
func CompareVersions(a, b string) (int, bool) {
	if _, ok := VersionLabel(a); !ok {
		return 0, false
	}
	if _, ok := VersionLabel(b); !ok {
		return 0, false
	}
	ac, apre, _ := strings.Cut(a, "-")
	bc, bpre, _ := strings.Cut(b, "-")
	an, bn := strings.Split(ac, "."), strings.Split(bc, ".")
	for i := range 3 {
		if c := compareNumeric(an[i], bn[i]); c != 0 {
			return c, true
		}
	}
	switch {
	case apre == "" && bpre == "":
		return 0, true
	case apre == "":
		return 1, true
	case bpre == "":
		return -1, true
	}
	ai, bi := strings.Split(apre, "."), strings.Split(bpre, ".")
	for i := 0; i < len(ai) && i < len(bi); i++ {
		if c := comparePre(ai[i], bi[i]); c != 0 {
			return c, true
		}
	}
	switch {
	case len(ai) < len(bi):
		return -1, true
	case len(ai) > len(bi):
		return 1, true
	}
	return 0, true
}

// compareNumeric compares two decimal strings of any length.
func compareNumeric(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

// comparePre compares two pre-release identifiers: numeric ones
// numerically and below alphanumeric ones, which compare as text.
func comparePre(a, b string) int {
	an, bn := isDecimal(a), isDecimal(b)
	switch {
	case an && bn:
		return compareNumeric(a, b)
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}

func isDecimal(s string) bool {
	if s == "" {
		return false
	}
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil || strings.Trim(s, "0123456789") == ""
}
