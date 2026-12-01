package validate

// Milestone 3 rules: hosts, users, teams, agents and two-factor sign-in
// (plan "Input validation additions").

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MinPasswordLength is the shortest password accepted for an account.
const MinPasswordLength = 12

// MaxPasswordBytes bounds a password (argon2 input).
const MaxPasswordBytes = 1024

// PlaceholderPassword is the BOXSHIP_ADMIN_PASSWORD value shipped in .env.example;
// it is never accepted as a password.
const PlaceholderPassword = "change-me-to-a-long-password"

// MaxIDList is the longest hostIds / userIds list a request may carry.
const MaxIDList = 1000

// LocalHostID is the id of the host the server itself runs on.
const LocalHostID = "local"

var (
	reHostID       = regexp.MustCompile(`^[a-z2-7]{12}$`)
	reName         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,63}$`)
	reUsername     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,63}$`)
	reJoinToken    = regexp.MustCompile(`^bsj_[A-Za-z0-9_-]{43}$`)
	reTOTPCode     = regexp.MustCompile(`^[0-9]{6}$`)
	reRecoveryCode = regexp.MustCompile(`^[a-z2-7]{4}-?[a-z2-7]{4}-?[a-z2-7]{2}$`)
	reAgentVersion = regexp.MustCompile(`^(dev|v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]{1,32})?)$`)
)

// HostID: "local" or 12 random base32 characters (lowercase a-z, 2-7).
func HostID(s string) bool { return s == LocalHostID || reHostID.MatchString(s) }

// HostName: a host's display name, already trimmed: 1-64 characters,
// letters, digits, space, "_", "." and "-", starting with a letter or digit
// and not ending in a space. Uniqueness (case-insensitive) is the store's job.
func HostName(s string) bool { return reName.MatchString(s) && s == strings.TrimSpace(s) }

// TeamName: the same rule as HostName.
func TeamName(s string) bool { return HostName(s) }

// Username: 1-64 characters, letters, digits, "_", ".", "@" and "-",
// starting with a letter or digit.
func Username(s string) bool { return reUsername.MatchString(s) }

// Password checks a new password: at least MinPasswordLength characters, at
// most MaxPasswordBytes bytes, not the .env.example placeholder.
func Password(pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}
	if len(pw) > MaxPasswordBytes {
		return fmt.Errorf("password must be at most %d bytes", MaxPasswordBytes)
	}
	if pw == PlaceholderPassword {
		return errors.New("choose your own password, not the example value")
	}
	return nil
}

// JoinToken: "bsj_" followed by 32 random bytes in unpadded base64url.
func JoinToken(s string) bool { return reJoinToken.MatchString(s) }

// TOTPCode: six digits.
func TOTPCode(s string) bool { return reTOTPCode.MatchString(s) }

// RecoveryCode: ten base32 characters as "abcd-efgh-ij", case-insensitive,
// dashes optional.
func RecoveryCode(s string) bool { return reRecoveryCode.MatchString(strings.ToLower(s)) }

// NormalizeRecoveryCode lowercases a recovery code and removes its dashes
// (the form that is hashed). Check RecoveryCode first.
func NormalizeRecoveryCode(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "-", "")
}

// AgentVersion: "dev" or a semantic version with an optional "v" and an
// optional pre-release suffix, at most 64 characters.
func AgentVersion(s string) bool { return len(s) <= 64 && reAgentVersion.MatchString(s) }

// AgentHostname: the agent machine's host name, 1-253 printable ASCII
// characters without spaces.
func AgentHostname(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// SelfContainerID: empty, or a full 64-character lowercase hex container ID.
func SelfContainerID(s string) bool {
	if s == "" {
		return true
	}
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// DialedHost: the host[:port] an agent dialled, 1-255 bytes of printable
// ASCII without spaces.
func DialedHost(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// ServerURL parses an agent's BOXSHIP_SERVER_URL: https://host[:port] (http only
// when allowInsecure), no user info, path empty or "/", no query or
// fragment. The result has an empty path.
func ServerURL(s string, allowInsecure bool) (*url.URL, error) {
	if s == "" {
		return nil, errors.New("BOXSHIP_SERVER_URL is not set")
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, errors.New("BOXSHIP_SERVER_URL is not a valid URL")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowInsecure {
			return nil, errors.New("BOXSHIP_SERVER_URL must start with https:// (set BOXSHIP_ALLOW_INSECURE_AGENT=true to allow http:// on a trusted LAN)")
		}
	default:
		return nil, errors.New("BOXSHIP_SERVER_URL must start with https://")
	}
	if u.User != nil {
		return nil, errors.New("BOXSHIP_SERVER_URL must not contain a user name or password")
	}
	if u.Hostname() == "" {
		return nil, errors.New("BOXSHIP_SERVER_URL has no host")
	}
	if u.Path != "" && u.Path != "/" {
		return nil, errors.New("BOXSHIP_SERVER_URL must not have a path")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("BOXSHIP_SERVER_URL must not have a query or fragment")
	}
	u.Path = ""
	return u, nil
}
