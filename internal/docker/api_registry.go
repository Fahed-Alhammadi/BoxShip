package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
)

// Registry is registry sign-in on a host's engine (Milestone 4): the
// Registries page's Test button. Saved logins reach pulls, builds and
// stack deploys through PullOptions.RegistryAuth, BuildOptions.AuthConfigs
// and the stack runner, never through this call.
type Registry interface {
	// RegistryLogin asks the engine to sign in to a.ServerAddress (POST
	// /auth) and returns the engine's status text ("Login Succeeded"). A
	// refused login is an error with the engine's message.
	RegistryLogin(ctx context.Context, a AuthConfig) (status string, err error)
}

// AuthConfig is one registry login for the engine. It never prints: fmt
// (every verb) and slog show only the server address.
type AuthConfig struct {
	Username      string
	Password      string
	ServerAddress string // "docker.io", "ghcr.io", host[:port]
}

// Format implements fmt.Formatter: no verb prints the user name or password.
func (a AuthConfig) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "AuthConfig{"+a.ServerAddress+" [redacted]}")
}

// MarshalJSON keeps the login out of JSON (logs, debug dumps); the SDK
// sends it to the engine with its own type.
func (a AuthConfig) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"serverAddress": a.ServerAddress, "login": "[redacted]"})
}

// LogValue implements slog.LogValuer.
func (a AuthConfig) LogValue() slog.Value { return slog.StringValue(a.ServerAddress + " [redacted]") }

func (u unavailable) RegistryLogin(context.Context, AuthConfig) (string, error) { return "", u.err }
