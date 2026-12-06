package docker

import (
	"context"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// ComposeImageLabel is the label docker compose compares with the image a
// service's tag names to decide whether a container is outdated. A
// container BoxShip recreates on another image must carry the value
// compose would write for that image, or the next `docker compose up -d`
// recreates it once more.
const ComposeImageLabel = "com.docker.compose.image"

// Platform is an image platform ("linux", "arm64", "v8").
type Platform struct {
	OS, Arch, Variant string
}

// ImageManifest is one manifest of a local image as an engine with the
// containerd image store reports it (image inspect with manifests).
type ImageManifest struct {
	Digest    string // "sha256:<hex>"
	Image     bool   // an image manifest (not an attestation)
	Available bool   // its content is on the engine
	Platform  Platform
}

// MaxImageManifests bounds an engine's manifest list (the engine may sit
// behind an untrusted agent).
const MaxImageManifests = 256

// ComposeImageValue returns the ComposeImageLabel value for a container of
// image imageID that replaces old, in the form old's value has:
//
//   - old carries the image ID (docker compose before v5, or an engine with
//     the classic image store): imageID;
//   - otherwise docker compose v5 on an engine with the containerd image
//     store recorded the digest of the platform's own manifest: the digest
//     of imageID's manifest for old's platform, chosen like compose does.
//
// It falls back to imageID when the engine reports no manifests.
func ComposeImageValue(ctx context.Context, api API, old ContainerDetails, imageID string) string {
	cur := old.Summary.Labels[ComposeImageLabel]
	if cur == "" || cur == old.Summary.ImageID {
		return imageID
	}
	ms, err := api.ImageManifests(ctx, imageID)
	if err != nil || len(ms) == 0 {
		return imageID
	}
	p := old.ManifestPlatform
	if p.OS == "" || p.Arch == "" {
		if m, err := api.ImageMeta(ctx, imageID); err == nil {
			p = Platform{OS: m.OS, Arch: m.Arch}
		}
	}
	return contentDigest(ms, imageID, p)
}

// contentDigest picks, like docker compose, the digest identifying the
// runnable content of an image for platform p: the available image
// manifest of that platform; else a lone available image manifest; else
// the image ID.
func contentDigest(ms []ImageManifest, imageID string, p Platform) string {
	var avail []ImageManifest
	for _, m := range ms {
		if m.Image && m.Available && validate.ImageID(m.Digest) && strings.HasPrefix(m.Digest, "sha256:") {
			avail = append(avail, m)
		}
	}
	for _, m := range avail {
		if m.Platform.matches(p) {
			return m.Digest
		}
	}
	if len(avail) == 1 {
		return avail[0].Digest
	}
	return imageID
}

// matches reports whether q is platform p (an empty variant matches any;
// arm64's default variant is v8).
func (q Platform) matches(p Platform) bool {
	if p.OS == "" || p.Arch == "" || q.OS != p.OS || q.Arch != p.Arch {
		return false
	}
	a, b := normVariant(q.Arch, q.Variant), normVariant(p.Arch, p.Variant)
	return a == "" || b == "" || a == b
}

func normVariant(arch, variant string) string {
	if arch == "arm64" && variant == "v8" {
		return ""
	}
	return variant
}
