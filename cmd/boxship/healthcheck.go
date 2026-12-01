package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/agent"
)

// healthcheckURL derives the loopback health URL from BOXSHIP_LISTEN. With
// BOXSHIP_TLS_CERT set the server speaks HTTPS, so the URL uses that scheme.
func healthcheckURL(getenv func(string) string) string {
	port := "8080"
	if listen := getenv("BOXSHIP_LISTEN"); listen != "" {
		if _, p, err := net.SplitHostPort(listen); err == nil && p != "" {
			port = p
		}
	}
	scheme := "http"
	if getenv("BOXSHIP_TLS_CERT") != "" {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort("127.0.0.1", port) + "/api/health"
}

// runHealthcheck is `boxship healthcheck [--connected]`: the image
// HEALTHCHECK (no flag) and the updater helper's health check of a new
// BoxShip container (exec'd in it; agents with --connected). The flag
// is read from the process arguments, as main passes none.
func runHealthcheck(url string) int {
	return runHealthcheckArgs(healthcheckArgsOf(os.Args), url)
}

// healthcheckArgsOf returns the arguments after "healthcheck" in osArgs,
// or nil when the process is not `boxship healthcheck`.
func healthcheckArgsOf(osArgs []string) []string {
	if len(osArgs) < 2 || osArgs[1] != "healthcheck" {
		return nil
	}
	return append([]string{}, osArgs[2:]...)
}

// runHealthcheckArgs is the health check in both modes. In agent mode the
// agent keeps a status file (agentStatusPath): healthy while it is fresh
// and its process lives, so an agent whose server is unreachable is still
// healthy (its loop runs; the server's "online" badge shows the link).
// With --connected (STABILITY PROMISE: kept across 1.x, the updater helper
// of an older version runs it) an agent is healthy only while it is also
// connected to the server. Without that file it is the server check (the
// flag is accepted and ignored): GET url, 0 on HTTP 200, otherwise 1. It
// only ever talks to the loopback address, so TLS certificate verification
// is skipped: the built-in TLS certificate is rarely issued for 127.0.0.1.
// Any other argument is a usage error (2).
func runHealthcheckArgs(args []string, url string) int {
	connected := false
	switch {
	case len(args) == 0:
	case len(args) == 1 && args[0] == "--connected":
		connected = true
	default:
		fmt.Fprintln(os.Stderr, "usage: boxship healthcheck [--connected]")
		return 2
	}
	check := agent.CheckStatus
	if connected {
		check = agent.CheckStatusConnected
	}
	if healthy, found := check(agentStatusPath, time.Now()); found {
		if healthy {
			return 0
		}
		return 1
	}
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // loopback only
		},
	}
	resp, err := client.Get(url)
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
