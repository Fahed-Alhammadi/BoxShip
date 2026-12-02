package validate

// Milestone 3 rules: hosts, users, teams, agents and two-factor sign-in
// (plan "Input validation additions").

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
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

// MaxPersonName is the longest first or last name, in characters.
const MaxPersonName = 64

// MaxEmail is the longest email address (RFC 5321 path limit).
const MaxEmail = 254

// PersonName: a first or last name, already trimmed: plain text of at most
// MaxPersonName characters without control characters. "" (not set) is valid.
func PersonName(s string) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > MaxPersonName || s != strings.TrimSpace(s) {
		return false
	}
	return !hasControl(s)
}

// MaxPasskeyName is the longest name of a passkey, in characters.
const MaxPasskeyName = 64

// PasskeyName: the name a user gives a passkey, already trimmed: plain text
// of 1 to MaxPasskeyName characters without control characters.
func PasskeyName(s string) bool {
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > MaxPasskeyName || s != strings.TrimSpace(s) {
		return false
	}
	return !hasControl(s)
}

// Email: "" (not set) or an address of at most MaxEmail bytes with exactly
// one "@", something on both sides of it, and no spaces or control
// characters (so it can never break out of a mail header). It is the reset
// and notification channel, not an identity: nothing checks that it exists.
func Email(s string) bool {
	if s == "" {
		return true
	}
	if !utf8.ValidString(s) || len(s) > MaxEmail || strings.Count(s, "@") != 1 {
		return false
	}
	at := strings.IndexByte(s, '@')
	if at == 0 || at == len(s)-1 {
		return false
	}
	for _, r := range s {
		// Angle brackets, commas and quotes would change how a mail header
		// reads the address.
		if unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(`<>,;:"()[]\`, r) {
			return false
		}
	}
	return true
}

// hasControl reports control characters (CR, LF, tab, DEL, …) and the
// Unicode line and paragraph separators.
func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return true
		}
	}
	return false
}

// PublicURL checks the address people open BoxShip at (links in emails):
// "" or http(s)://host[:port], no user info, path, query or fragment. It
// returns the address without a trailing slash.
func PublicURL(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if len(s) > 255 || hasControl(s) || strings.ContainsAny(s, " \\") {
		return "", errors.New("enter an address like https://boxship.example.com")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
		return "", errors.New("the address must start with http:// or https://")
	}
	if u.User != nil {
		return "", errors.New("the address must not contain a user name or password")
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(s, "#") {
		return "", errors.New("the address must not have a path, query or fragment")
	}
	return u.Scheme + "://" + u.Host, nil
}

// MailHost: an SMTP relay's host name or IP address: 1-253 characters of
// letters, digits, ".", "-" and ":" (IPv6), nothing else.
func MailHost(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == ':'
		if !ok {
			return false
		}
	}
	return true
}

// MailText: a mail user name, password or sender name: at most max bytes of
// valid text without control characters.
func MailText(s string, max int) bool {
	return utf8.ValidString(s) && len(s) <= max && !hasControl(s)
}

// ResetToken: 32 random bytes in unpadded base64url.
func ResetToken(s string) bool { return reResetToken.MatchString(s) }

var reResetToken = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
