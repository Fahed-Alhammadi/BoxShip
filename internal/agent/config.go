// Package agent is agent mode ("boxship agent"): it connects out to a
// BoxShip server over the tunnel (internal/tunnel), pipes the server's
// docker streams to the local Docker socket and serves a small HTTP API on
// agent streams (/agent/v1/info and the stacks API /agent/v1/stacks/…).
// It needs no inbound port.
package agent

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Defaults, the same as the server's (the Dockerfile bakes them in too).
const (
	DefaultDataDir    = "/data"
	DefaultDockerHost = "unix:///var/run/docker.sock"
)

// Config is the agent's environment. Only what is needed before the agent
// can reach the server comes from env (global rule §10); the log level
// comes from the server.
type Config struct {
	ServerURL     *url.URL // BOXSHIP_SERVER_URL: https://host[:port]
	JoinToken     string   // BOXSHIP_JOIN_TOKEN or BOXSHIP_JOIN_TOKEN_FILE: "" once enrolled
	AllowInsecure bool     // BOXSHIP_ALLOW_INSECURE_AGENT: allow http://
	CAFile        string   // BOXSHIP_SERVER_CA: PEM file of the server's CA
	DataDir       string   // BOXSHIP_DATA_DIR: key and enrolment state
	DockerHost    string   // BOXSHIP_DOCKER_HOST: unix:///path or tcp://host:port
	StacksDir     string   // BOXSHIP_STACKS_DIR: stacks folder, mounted at the same path on the host
}

// LoadConfig reads and validates the agent's environment.
func LoadConfig(getenv func(string) string) (Config, error) {
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	var c Config
	if v := get("BOXSHIP_ALLOW_INSECURE_AGENT", ""); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("BOXSHIP_ALLOW_INSECURE_AGENT must be true or false, got %q", v)
		}
		c.AllowInsecure = b
	}
	u, err := validate.ServerURL(get("BOXSHIP_SERVER_URL", ""), c.AllowInsecure)
	if err != nil {
		return Config{}, err
	}
	c.ServerURL = u
	token, err := config.Secret(getenv, "BOXSHIP_JOIN_TOKEN")
	if err != nil {
		return Config{}, err
	}
	c.JoinToken = strings.TrimSpace(token)
	if c.JoinToken != "" && !validate.JoinToken(c.JoinToken) {
		// The value is never echoed: it is a secret, even when mistyped.
		return Config{}, errors.New("BOXSHIP_JOIN_TOKEN is not a valid join token (it starts with bsj_; copy it again from Hosts → Add host)")
	}
	c.CAFile = get("BOXSHIP_SERVER_CA", "")
	c.DataDir = get("BOXSHIP_DATA_DIR", DefaultDataDir)
	c.DockerHost = get("BOXSHIP_DOCKER_HOST", DefaultDockerHost)
	if _, _, err := DockerAddr(c.DockerHost); err != nil {
		return Config{}, err
	}
	if c.StacksDir, err = config.StacksDir(getenv("BOXSHIP_STACKS_DIR")); err != nil {
		return Config{}, err
	}
	return c, nil
}

// DockerAddr splits BOXSHIP_DOCKER_HOST into a network and address for net.Dial.
func DockerAddr(host string) (network, addr string, err error) {
	switch {
	case strings.HasPrefix(host, "unix://") && len(host) > len("unix://"):
		return "unix", strings.TrimPrefix(host, "unix://"), nil
	case strings.HasPrefix(host, "tcp://") && len(host) > len("tcp://"):
		a := strings.TrimSuffix(strings.TrimPrefix(host, "tcp://"), "/")
		if _, _, err := splitHostPort(a); err != nil {
			return "", "", fmt.Errorf("BOXSHIP_DOCKER_HOST %q: %v", host, err)
		}
		return "tcp", a, nil
	}
	return "", "", fmt.Errorf("BOXSHIP_DOCKER_HOST must be unix:///path or tcp://host:port, got %q", host)
}

func splitHostPort(a string) (string, int, error) {
	u, err := url.Parse("tcp://" + a)
	if err != nil || u.Hostname() == "" || u.Port() == "" || u.Path != "" {
		return "", 0, errors.New("want host:port")
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil || !validate.Port(p) {
		return "", 0, errors.New("invalid port")
	}
	return u.Hostname(), p, nil
}

// NewHTTPClient is the client that dials the server's WebSocket: system
// roots plus BOXSHIP_SERVER_CA when set, TLS 1.2 or newer. HTTPS_PROXY is
// honoured (hosts behind an outbound proxy).
func (c Config) NewHTTPClient() (*http.Client, error) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.CAFile != "" {
		pem, err := os.ReadFile(c.CAFile)
		if err != nil {
			return nil, fmt.Errorf("BOXSHIP_SERVER_CA: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("BOXSHIP_SERVER_CA: %s holds no PEM certificate", c.CAFile)
		}
		tlsCfg.RootCAs = pool
	}
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		TLSClientConfig:     tlsCfg,
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   false, // WebSocket upgrades need HTTP/1.1
	}
	return &http.Client{Transport: tr, CheckRedirect: noRedirects}, nil
}

// noRedirects stops the WebSocket dial at the first redirect. Following one
// would send the join token and a signature for the original host name to
// wherever the redirect points (even plain http), and accept a session
// from it. The dial then fails with the 3xx status (see redirectHint).
func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// redirectStatus matches the dial error of a refused redirect
// (tunnel.DialAgent: "server answered 302 Found").
var redirectStatus = regexp.MustCompile(`server answered 3\d\d\b`)

// redirectHint explains a refused redirect.
func redirectHint(err error) error {
	if err != nil && redirectStatus.MatchString(err.Error()) {
		return fmt.Errorf("%w; the agent does not follow redirects: set BOXSHIP_SERVER_URL to the final address", err)
	}
	return err
}
