package docker

import (
	"context"
	"errors"
	"strings"
)

// Updates is what image updates and self-update (Milestone 6) need from an
// engine beyond the other areas: the registry's current digest of a tag as
// the engine sees it, an image's identity and labels, and a short command
// run in a container for its exit code.
type Updates interface {
	// DistributionInspect is GET /distribution/{ref}/json with
	// o.RegistryAuth (X-Registry-Auth): the digest the tag points to in its
	// registry, asked by the engine (its CAs, insecure registries and proxy
	// apply). ref must be a tagged, normalized reference. Errors map to
	// ErrUnauthorized (401/403 or "unauthorized"/"denied"), ErrNotFound,
	// ErrRateLimited (429 or "toomanyrequests"), and others as they are.
	// The answer is read through a bounded decoder (at most 1 MiB).
	//
	// Never use it for Docker Hub by default: the engine follows its HEAD
	// with a GET of the manifest, which Docker Hub counts as a pull.
	DistributionInspect(ctx context.Context, ref string, o PullOptions) (DistributionInfo, error)
	// ImageMeta inspects an image by ID or reference (ErrNotFound when
	// absent). Labels are bounded (MaxImageMetaLabels, MaxImageMetaLabelValue).
	ImageMeta(ctx context.Context, ref string) (ImageMeta, error)
	// ImageManifests lists an image's manifests (image inspect with
	// manifests; at most MaxImageManifests). It is empty, without an
	// error, when the engine does not report them (classic image store,
	// engine API before 1.48).
	ImageManifests(ctx context.Context, ref string) ([]ImageManifest, error)
	// ExecRun runs cmd (an argv, never a shell line; validate.ExecCmd) in
	// the running container id without a TTY or stdin, waits for it to end
	// (until ctx ends) and returns its exit code. Its output is discarded.
	// Used for the self-update health check (`boxship healthcheck`).
	ExecRun(ctx context.Context, id string, cmd []string) (int, error)
}

// DistributionInfo is the engine's answer for a tag in its registry.
type DistributionInfo struct {
	Digest    string   // descriptor digest: the index (manifest list) digest for a multi-arch image
	MediaType string   // descriptor media type
	Platforms []string // "linux/amd64", "linux/arm64/v8"… (at most MaxDistributionPlatforms), informational
}

// ImageMeta is the identity of a local image.
type ImageMeta struct {
	ID          string
	RepoTags    []string
	RepoDigests []string          // "repo@sha256:…"
	Labels      map[string]string // bounded, see MaxImageMetaLabels
	OS, Arch    string
}

// Bounds on what an engine's image and distribution answers may add (the
// engine may sit behind an untrusted agent).
const (
	MaxDistributionPlatforms = 64
	MaxDistributionAnswer    = 1 << 20
	MaxImageMetaLabels       = 256
	MaxImageMetaLabelValue   = 4 << 10
	MaxImageMetaRefs         = 256
)

// Error kinds of registry answers (Milestone 6). Test with errors.Is.
var (
	// ErrUnauthorized: the registry refused the (missing) credentials.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrRateLimited: the registry answered 429 / "toomanyrequests".
	ErrRateLimited = errors.New("rate limited")
)

func (u unavailable) DistributionInspect(context.Context, string, PullOptions) (DistributionInfo, error) {
	return DistributionInfo{}, u.err
}

func (u unavailable) ImageMeta(context.Context, string) (ImageMeta, error) { return ImageMeta{}, u.err }

func (u unavailable) ImageManifests(context.Context, string) ([]ImageManifest, error) {
	return nil, u.err
}

func (u unavailable) ExecRun(context.Context, string, []string) (int, error) { return 0, u.err }

// boundImageMeta applies the bounds to an image's identity.
func boundImageMeta(m ImageMeta) ImageMeta {
	if len(m.RepoTags) > MaxImageMetaRefs {
		m.RepoTags = m.RepoTags[:MaxImageMetaRefs]
	}
	if len(m.RepoDigests) > MaxImageMetaRefs {
		m.RepoDigests = m.RepoDigests[:MaxImageMetaRefs]
	}
	if len(m.Labels) > 0 {
		out := make(map[string]string, min(len(m.Labels), MaxImageMetaLabels))
		// The OCI labels (title, source, version) are kept first.
		for _, oci := range []bool{true, false} {
			for k, v := range m.Labels {
				if len(out) >= MaxImageMetaLabels {
					break
				}
				if strings.HasPrefix(k, "org.opencontainers.") == oci &&
					len(k) <= MaxImageMetaLabelValue && len(v) <= MaxImageMetaLabelValue {
					out[k] = v
				}
			}
		}
		m.Labels = out
	}
	return m
}
