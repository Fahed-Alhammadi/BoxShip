package updates

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Not-checkable reasons (Check.Reason), shown to users.
const (
	ReasonPinned      = "pinned by digest"
	ReasonImageID     = "started from an image ID"
	ReasonLocal       = "built or loaded on this host"
	ReasonUnparseable = "the image reference cannot be read"
)

// maxRefKey caps the stored form of a reference that does not parse.
const maxRefKey = 255

// hubDomains are the names Docker Hub's registry goes by.
var hubDomains = map[string]bool{
	"docker.io": true, "index.docker.io": true, "registry-1.docker.io": true, "registry.hub.docker.com": true,
}

var reHexID = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

// Local is what a host knows about one (image reference, image ID) that
// containers run.
type Local struct {
	Ref     string           // as the containers were created from it (Config.Image)
	ImageID string           // the image the containers run (sha256:…)
	Meta    docker.ImageMeta // of ImageID
	// Tag is the image Ref points to on the host now, nil when it points to
	// none (or Ref is not a tag).
	Tag *docker.ImageMeta
}

// Plan is how (and whether) a reference is checked.
type Plan struct {
	Ref       string // normalised key ("docker.io/library/nginx:1.27"); for not-checkable refs the closest stable form
	Checkable bool
	Reason    string // not-checkable reason
	Registry  string // "docker.io", "ghcr.io", host[:port] (lower case)
	Repo      string // full repository name ("docker.io/library/nginx")
	Path      string // repository path in its registry ("library/nginx")
	Tag       string
	// Local are the digests of the running image for Repo; TagLocal those
	// of the image the tag points to on the host (TagImageID).
	Local      []string
	TagImageID string
	TagLocal   []string
}

// refKind is what a container's image reference is.
type refKind int

const (
	refBad refKind = iota
	refID
	refPinned
	refTagged
)

// NormalizeRef returns the key a reference is stored and looked up by:
// "nginx" → "docker.io/library/nginx:latest", "GHCR.io/o/a:1" →
// "ghcr.io/o/a:1". A reference that does not parse is returned trimmed and
// capped.
func NormalizeRef(ref string) string {
	key, _, _ := parseRef(ref, "")
	return key
}

// parseRef normalises ref. imageID (may be "") tells a short image ID from
// a repository name made of hex digits.
func parseRef(raw, imageID string) (string, reference.Named, refKind) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > validate.MaxUpdateRef || strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r)
	}) || !utf8.ValidString(s) {
		return capKey(s), nil, refBad
	}
	if strings.HasPrefix(s, "sha256:") {
		return s, nil, refID
	}
	if reHexID.MatchString(s) && (len(s) == 64 || (imageID != "" && strings.HasPrefix(strings.TrimPrefix(imageID, "sha256:"), s))) {
		return s, nil, refID
	}
	named, err := reference.ParseNormalizedNamed(s)
	if err != nil {
		return capKey(s), nil, refBad
	}
	// As validate.ImageRef: an upper-case first component is not a host.
	if d := reference.Domain(named); !strings.ContainsAny(d, ".:") && d != "localhost" {
		return capKey(s), nil, refBad
	}
	if _, ok := named.(reference.Digested); ok {
		return named.String(), named, refPinned
	}
	named = reference.TagNameOnly(named)
	return named.String(), named, refTagged
}

// canonRepo returns the registry (lower case; Docker Hub's other names
// become "docker.io") and the repository path ("library/nginx") of a
// parsed reference. The stored key keeps the reference as
// validate.UpdateRef writes it; this form is for comparing repositories,
// routing and logins.
func canonRepo(named reference.Named) (registry, path string) {
	registry = strings.ToLower(reference.Domain(named))
	path = reference.Path(named)
	// "registry-1.docker.io:443" is Docker Hub too: it must take the HEAD
	// path, never the engine's (whose GET counts as a pull).
	if hubDomains[strings.TrimSuffix(registry, ":443")] {
		registry = validate.DockerHubAddress
		if !strings.Contains(path, "/") {
			path = "library/" + path
		}
	}
	return registry, path
}

// capKey bounds a reference that does not parse (valid UTF-8, ≤ 255 bytes).
func capKey(s string) string {
	s = strings.ToValidUTF8(s, "?")
	for len(s) > maxRefKey {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// Classify decides whether l can be checked and against which repository.
func Classify(l Local) Plan {
	key, named, kind := parseRef(l.Ref, l.ImageID)
	p := Plan{Ref: key}
	switch kind {
	case refBad:
		p.Reason = ReasonUnparseable
		return p
	case refID:
		p.Reason = ReasonImageID
		return p
	case refPinned:
		p.Reason = ReasonPinned
		return p
	}
	p.Registry, p.Path = canonRepo(named)
	p.Repo = p.Registry + "/" + p.Path
	if t, ok := named.(reference.Tagged); ok {
		p.Tag = t.Tag()
	}
	if p.Registry == "localhost" || (p.Registry == validate.DockerHubAddress && p.Path == "library/"+validate.RollbackRepo) {
		p.Reason = ReasonLocal
		return p
	}
	if l.Meta.ID != "" && l.Meta.ID == l.ImageID {
		p.Local = repoDigests(l.Meta, p.Repo)
	}
	if len(p.Local) == 0 {
		p.Reason = ReasonLocal
		return p
	}
	if l.Tag != nil && validate.FullImageID(l.Tag.ID) {
		p.TagImageID = l.Tag.ID
		p.TagLocal = repoDigests(*l.Tag, p.Repo)
	}
	p.Checkable = true
	return p
}

// repoDigests returns the digests of m's repo digests that belong to repo
// (another repository the same image is tagged in does not count).
func repoDigests(m docker.ImageMeta, repo string) []string {
	var out []string
	for _, rd := range m.RepoDigests {
		_, named, kind := parseRef(rd, "")
		if kind != refPinned {
			continue
		}
		if reg, path := canonRepo(named); reg+"/"+path != repo {
			continue
		}
		d := named.(reference.Digested).Digest().String()
		if validate.Digest(d) && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// Compare returns the status of a checkable plan against the registry's
// digest for its tag, and the local digest to show: current when the
// running image has that digest; pulled when the image the tag points to
// on the host (another one) has it; available otherwise. Ignoring is
// applied by the caller.
func Compare(p Plan, remote string) (Status, string) {
	if slices.Contains(p.Local, remote) {
		return StatusCurrent, remote
	}
	local := ""
	if len(p.Local) > 0 {
		local = p.Local[0]
	}
	if p.TagImageID != "" && slices.Contains(p.TagLocal, remote) {
		return StatusPulled, local
	}
	return StatusAvailable, local
}
