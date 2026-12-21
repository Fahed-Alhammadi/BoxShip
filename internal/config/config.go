// Package config loads BoxShip settings from environment variables.
package config

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// SecureCookies controls the Secure attribute of the session cookie.
type SecureCookies int

const (
	// SecureAuto sets Secure only when the request arrived over HTTPS.
	SecureAuto SecureCookies = iota
	// SecureAlways always sets Secure.
	SecureAlways
	// SecureNever never sets Secure.
	SecureNever
)

// Config holds the server settings.
type Config struct {
	Listen          string        // BOXSHIP_LISTEN
	DataDir         string        // BOXSHIP_DATA_DIR
	AdminUsername   string        // BOXSHIP_ADMIN_USERNAME
	AdminPassword   string        // BOXSHIP_ADMIN_PASSWORD or BOXSHIP_ADMIN_PASSWORD_FILE
	DockerHost      string        // BOXSHIP_DOCKER_HOST
	SecureCookies   SecureCookies // BOXSHIP_SECURE_COOKIES
	TLSCert, TLSKey string        // BOXSHIP_TLS_CERT, BOXSHIP_TLS_KEY
	// TrustedProxies are the reverse proxies whose X-Forwarded-For is believed
	// (BOXSHIP_TRUSTED_PROXIES: comma-separated CIDRs or bare IPs).
	TrustedProxies []netip.Prefix
	// StacksDir is where stacks live on this host (BOXSHIP_STACKS_DIR), mounted
	// at the same path on the host and in the container.
	StacksDir string
}

// DefaultStacksDir is the stacks folder when BOXSHIP_STACKS_DIR is not set (the
// Dockerfile bakes it in too).
const DefaultStacksDir = "/opt/boxship/stacks"

// StacksDir checks BOXSHIP_STACKS_DIR: "" gives the default; otherwise an
// absolute, clean path other than "/". Server and agent share the rule.
func StacksDir(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return DefaultStacksDir, nil
	}
	if v == "/" || !validate.AbsPath(v) || len(v) > 1024 {
		return "", fmt.Errorf("BOXSHIP_STACKS_DIR must be an absolute, clean path such as /srv/stacks, got %q", v)
	}
	return v, nil
}

// Load reads settings through getenv, applying defaults and validating.
func Load(getenv func(string) string) (Config, error) {
	get := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	c := Config{
		Listen:     get("BOXSHIP_LISTEN", ":8080"),
		DataDir:    get("BOXSHIP_DATA_DIR", "/data"),
		DockerHost: get("BOXSHIP_DOCKER_HOST", "unix:///var/run/docker.sock"),
		TLSCert:    getenv("BOXSHIP_TLS_CERT"),
		TLSKey:     getenv("BOXSHIP_TLS_KEY"),
	}
	var err error
	if c.AdminUsername, err = Secret(getenv, "BOXSHIP_ADMIN_USERNAME"); err != nil {
		return Config{}, err
	}
	if c.AdminPassword, err = Secret(getenv, "BOXSHIP_ADMIN_PASSWORD"); err != nil {
		return Config{}, err
	}
	switch v := strings.ToLower(strings.TrimSpace(getenv("BOXSHIP_SECURE_COOKIES"))); v {
	case "", "auto":
		c.SecureCookies = SecureAuto
	case "true":
		c.SecureCookies = SecureAlways
	case "false":
		c.SecureCookies = SecureNever
	default:
		return Config{}, fmt.Errorf("BOXSHIP_SECURE_COOKIES must be auto, true or false, got %q", v)
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return Config{}, fmt.Errorf("BOXSHIP_TLS_CERT and BOXSHIP_TLS_KEY must be set together")
	}
	proxies, err := parsePrefixes(getenv("BOXSHIP_TRUSTED_PROXIES"))
	if err != nil {
		return Config{}, fmt.Errorf("BOXSHIP_TRUSTED_PROXIES: %w", err)
	}
	c.TrustedProxies = proxies
	if c.StacksDir, err = StacksDir(getenv("BOXSHIP_STACKS_DIR")); err != nil {
		return Config{}, err
	}
	return c, nil
}

// parsePrefixes parses comma-separated CIDRs or bare IPs (a bare IP is a
// single-address prefix). Empty entries are skipped.
func parsePrefixes(v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range strings.Split(v, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR %q", s)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("invalid IP %q", s)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}
