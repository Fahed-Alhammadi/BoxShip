package validate

// Milestone 4 rules (stacks, registries, app templates): the plan's "Input
// validation additions" table.

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits of the Milestone 4 rules.
const (
	MaxAdoptPath          = 4096
	MaxRegistryUsername   = 256
	MaxRegistryPassword   = 4096
	MaxTemplatesURL       = 2048
	MaxTemplateStackfile  = 512
	MaxTemplateEnvValue   = 4096
	MaxAdoptConfigFiles   = 8
	RegistryKindDockerHub = "dockerhub"
	RegistryKindGHCR      = "ghcr"
	RegistryKindV2        = "v2"
	// DockerHubAddress and GHCRAddress are the normalised addresses of the
	// two well-known registries.
	DockerHubAddress = "docker.io"
	GHCRAddress      = "ghcr.io"
)

var (
	reStackName   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	reEnvName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	reRepoRef     = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,128}$`)
	reRepoSegment = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	reHostLabel   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// dockerHubAliases are the addresses docker itself treats as Docker Hub.
var dockerHubAliases = map[string]bool{
	"docker.io": true, "index.docker.io": true, "registry-1.docker.io": true, "registry.hub.docker.com": true,
}

// StackName: a stack name, which is also its compose project name and the
// only path component the server ever sends to a host.
func StackName(s string) bool { return reStackName.MatchString(s) }

// StackText checks a compose.yaml or .env text: valid UTF-8, no NUL, at
// most max bytes.
func StackText(s string, max int64) error {
	if int64(len(s)) > max {
		return fmt.Errorf("must be at most %d KiB", max>>10)
	}
	if !utf8.ValidString(s) {
		return errors.New("must be UTF-8 text")
	}
	if strings.IndexByte(s, 0) >= 0 {
		return errors.New("must not contain NUL")
	}
	return nil
}

// AdoptPath: a path read from an external project's labels (working
// directory, config file, env file): absolute, clean, at most 4096 bytes,
// UTF-8, no NUL, not "/".
func AdoptPath(s string) bool {
	return s != "/" && len(s) <= MaxAdoptPath && utf8.ValidString(s) && AbsPath(s)
}

// RegistryName: a saved registry's display name (same rule as host names).
func RegistryName(s string) bool { return HostName(s) }

// RegistryAddress checks and normalises a registry address for kind
// ("dockerhub", "ghcr" or "v2"). Docker Hub is always "docker.io" and
// ghcr.io "ghcr.io"; a v2 address is host[:port], lower case, with an
// optional "https://" prefix and trailing "/" removed. Paths, user info and
// queries are refused.
func RegistryAddress(kind, s string) (string, error) {
	switch kind {
	case RegistryKindDockerHub:
		if s == "" {
			return DockerHubAddress, nil
		}
		a, err := registryHost(s, true)
		if err != nil {
			return "", err
		}
		if a != DockerHubAddress {
			return "", errors.New("a Docker Hub registry has the address docker.io")
		}
		return a, nil
	case RegistryKindGHCR:
		if s == "" {
			return GHCRAddress, nil
		}
		a, err := registryHost(s, false)
		if err != nil {
			return "", err
		}
		if a != GHCRAddress {
			return "", errors.New("a GitHub Container Registry has the address ghcr.io")
		}
		return a, nil
	case RegistryKindV2:
		if s == "" {
			return "", errors.New("enter the registry address (host or host:port)")
		}
		return registryHost(s, true)
	}
	return "", errors.New("kind must be dockerhub, ghcr or v2")
}

// registryHost normalises "[https://]host[:port][/]". hubPath allows the
// legacy Docker Hub form "https://index.docker.io/v1/".
func registryHost(s string, hubPath bool) (string, error) {
	if len(s) > 512 {
		return "", errors.New("registry address is too long")
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", errors.New("registry address must not contain spaces or control characters")
		}
	}
	rest := s
	if i := strings.Index(rest, "://"); i >= 0 {
		if !strings.EqualFold(rest[:i], "https") {
			return "", errors.New("registry address must be host[:port] (https:// is optional)")
		}
		rest = rest[i+3:]
	}
	host, p, hasPath := strings.Cut(rest, "/")
	if strings.ContainsAny(host, "@?#") || strings.ContainsAny(p, "?#@") {
		return "", errors.New("registry address must be host[:port] without user name, path or query")
	}
	host = strings.ToLower(host)
	if hasPath && p != "" {
		if !(hubPath && dockerHubAliases[host] && (p == "v1/" || p == "v1")) {
			return "", errors.New("registry address must be host[:port] without a path")
		}
	}
	name, port := host, ""
	if strings.HasPrefix(host, "[") {
		end := strings.Index(host, "]")
		if end < 0 {
			return "", errors.New("invalid registry address")
		}
		name, port = host[1:end], strings.TrimPrefix(host[end+1:], ":")
		if host[end+1:] != "" && !strings.HasPrefix(host[end+1:], ":") {
			return "", errors.New("invalid registry address")
		}
		if ip := net.ParseIP(name); ip == nil || ip.To4() != nil {
			return "", errors.New("invalid registry address")
		}
	} else if h, pt, ok := strings.Cut(host, ":"); ok {
		name, port = h, pt
	}
	if port != "" || strings.HasSuffix(host, ":") {
		n, err := strconv.Atoi(port)
		if err != nil || !Port(n) || strconv.Itoa(n) != port {
			return "", errors.New("registry port must be 1-65535")
		}
	}
	if !strings.HasPrefix(host, "[") && net.ParseIP(name) == nil {
		if name == "" || len(name) > 253 {
			return "", errors.New("invalid registry host name")
		}
		for _, l := range strings.Split(name, ".") {
			if !reHostLabel.MatchString(l) {
				return "", errors.New("invalid registry host name")
			}
		}
	}
	if dockerHubAliases[host] {
		return DockerHubAddress, nil
	}
	return host, nil
}

// RegistryCredential checks a registry user name (1-256 bytes) and password
// (1-4096 bytes): UTF-8, printable, no NUL.
func RegistryCredential(user, pass string) error {
	if user == "" || len(user) > MaxRegistryUsername || !printable(user) {
		return fmt.Errorf("user name must be 1-%d printable characters", MaxRegistryUsername)
	}
	if pass == "" || len(pass) > MaxRegistryPassword || !printable(pass) {
		return fmt.Errorf("password must be 1-%d printable characters", MaxRegistryPassword)
	}
	return nil
}

func printable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// TemplatesURL checks the app-template list URL setting: "" (built-in list
// only) or an https:// URL of at most 2048 characters, without user info or
// whitespace.
func TemplatesURL(s string) error {
	if s == "" {
		return nil
	}
	if len(s) > MaxTemplatesURL {
		return fmt.Errorf("must be at most %d characters", MaxTemplatesURL)
	}
	_, err := httpsURL(s)
	return err
}

// httpsURL parses an https URL with a host, without user info, spaces or
// control characters.
func httpsURL(s string) (*url.URL, error) {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return nil, errors.New("must not contain spaces or control characters")
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, errors.New("invalid URL")
	}
	if u.Scheme != "https" {
		return nil, errors.New("must start with https://")
	}
	if u.User != nil {
		return nil, errors.New("must not contain a user name or password")
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("has no host")
	}
	return u, nil
}

// RepoRef is a stack template's Git repository, split for the one-time raw
// fetch of its compose file.
type RepoRef struct {
	Host      string // host[:port], lower case
	Namespace string // owner or group path ("owner", "group/sub")
	Repo      string // repository name without ".git"
	Ref       string // branch, tag or commit; "" = default branch
	File      string // the compose file's path in the repository
}

// URL is the repository's address without ".git" or ref.
func (r RepoRef) URL() string { return "https://" + r.Host + "/" + r.Namespace + "/" + r.Repo }

// TemplateRepo checks a stack template's repository URL
// ("https://host/<namespace…>/<repo>[.git][#ref]") and stack file path.
func TemplateRepo(rawURL, stackfile string) (RepoRef, error) {
	if rawURL == "" || len(rawURL) > MaxGitURL {
		return RepoRef{}, fmt.Errorf("repository URL must be 1-%d characters", MaxGitURL)
	}
	u, err := httpsURL(rawURL)
	if err != nil {
		return RepoRef{}, fmt.Errorf("repository URL %v", err)
	}
	if u.RawQuery != "" || u.ForceQuery {
		return RepoRef{}, errors.New("repository URL must not have a query")
	}
	ref := u.Fragment
	if ref != "" && (!reRepoRef.MatchString(ref) || !gitRefShape(ref)) {
		return RepoRef{}, errors.New("invalid repository ref")
	}
	if u.RawPath != "" {
		return RepoRef{}, errors.New("repository path must not be escaped")
	}
	segs := strings.Split(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/"), "/")
	if len(segs) < 2 {
		return RepoRef{}, errors.New("repository URL must be https://host/<owner>/<repository>")
	}
	segs[len(segs)-1] = strings.TrimSuffix(segs[len(segs)-1], ".git")
	for _, s := range segs {
		if !reRepoSegment.MatchString(s) || s == "." || s == ".." {
			return RepoRef{}, errors.New("invalid repository path")
		}
	}
	if stackfile == "" || len(stackfile) > MaxTemplateStackfile || !utf8.ValidString(stackfile) || !RelPath(stackfile) ||
		path.Clean(stackfile) == "." || hasFormatChar(stackfile) {
		return RepoRef{}, fmt.Errorf("stack file must be a relative path inside the repository (at most %d characters)", MaxTemplateStackfile)
	}
	return RepoRef{
		Host:      strings.ToLower(u.Host),
		Namespace: strings.Join(segs[:len(segs)-1], "/"),
		Repo:      segs[len(segs)-1],
		Ref:       ref,
		File:      path.Clean(stackfile),
	}, nil
}

// gitRefShape applies the parts of git's ref-name rules that matter for
// building raw-file URLs: no "..", no leading "/" or "-", no "/." segment
// start, no empty segment, no trailing "/" or ".", no ".lock" suffix.
func gitRefShape(ref string) bool {
	if strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.Contains(ref, "/.") ||
		strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "-") || strings.HasPrefix(ref, ".") ||
		strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".") || strings.HasSuffix(ref, ".lock") {
		return false
	}
	return !hasFormatChar(ref)
}

// hasFormatChar reports Unicode format characters (category Cf, e.g. bidi
// overrides and zero-width marks), which can make text display differently
// from what it is.
func hasFormatChar(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// EnvName: a template variable name (also a .env name).
func EnvName(s string) bool { return reEnvName.MatchString(s) }

// TemplateEnvValue: a value for a template variable, at most 4096 bytes,
// UTF-8, no newline or NUL.
func TemplateEnvValue(s string) bool {
	return len(s) <= MaxTemplateEnvValue && utf8.ValidString(s) && !strings.ContainsAny(s, "\n\r\x00")
}
