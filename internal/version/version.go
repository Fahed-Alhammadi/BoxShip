// Package version exposes the build version, overridable via -ldflags.
package version

// Version is set at build time with
// -ldflags "-X github.com/fahed-alhammadi/boxship/internal/version.Version=...".
var Version = "dev"
