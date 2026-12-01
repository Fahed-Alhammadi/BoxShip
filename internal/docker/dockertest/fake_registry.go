package dockertest

import (
	"context"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// RegistryState is the fake's state for registry sign-in (Milestone 4). It
// is embedded in FakeAPI.
type RegistryState struct {
	// LoginStatus is RegistryLogin's answer ("" = "Login Succeeded").
	LoginStatus string
	// LoginErrs fails RegistryLogin for a server address (the engine's
	// "unauthorized" answer); Errs["RegistryLogin"] fails every login.
	LoginErrs map[string]error

	logins    []docker.AuthConfig
	pullAuths []string
}

// RegistryLogin implements docker.API: records "login <address>" (never
// the credentials) and keeps the login for Logins.
func (f *FakeAPI) RegistryLogin(_ context.Context, a docker.AuthConfig) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("login %s", a.ServerAddress)
	f.logins = append(f.logins, a)
	if err := f.fail("RegistryLogin"); err != nil {
		return "", err
	}
	if err := f.LoginErrs[a.ServerAddress]; err != nil {
		return "", err
	}
	if f.LoginStatus != "" {
		return f.LoginStatus, nil
	}
	return "Login Succeeded", nil
}

// Logins returns every RegistryLogin request, in order.
func (f *FakeAPI) Logins() []docker.AuthConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]docker.AuthConfig(nil), f.logins...)
}

// PullAuths returns the X-Registry-Auth value of every PullImage call, in
// order ("" = anonymous).
func (f *FakeAPI) PullAuths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.pullAuths...)
}
