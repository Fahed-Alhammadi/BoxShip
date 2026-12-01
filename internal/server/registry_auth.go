package server

// Registry credentials in operations (Milestone 4, area B3): pulls, builds
// and stack deploys use saved registry logins, scoped to the host and the
// operation, and only those the acting user may use (admins: every saved
// registry; users: shared ones). Nothing here logs a user name or password.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// maxBuildRegistries caps the registries a tar or Git build may name.
const maxBuildRegistries = 16

// dockerHubAuthKey is the key the engine looks Docker Hub up by in a
// build's X-Registry-Config (and the server address docker's own CLI
// sends for Hub logins).
const dockerHubAuthKey = "https://index.docker.io/v1/"

// engineAuthKey maps a saved registry address to the key and server
// address the engine expects.
func engineAuthKey(address string) string {
	if address == validate.DockerHubAddress {
		return dockerHubAuthKey
	}
	return address
}

// registryState is the registry area's state on the server (zero value
// ready): the registries already logged as unusable, so a broken saved
// login is logged once, not on every pull.
type registryState struct {
	mu     sync.Mutex
	warned map[int64]bool
}

// warnOnce reports whether id has not been warned about yet, and marks it.
func (r *registryState) warnOnce(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.warned[id] {
		return false
	}
	if r.warned == nil {
		r.warned = map[int64]bool{}
	}
	r.warned[id] = true
	return true
}

// forget clears id's warning (after the registry changed or was removed).
func (r *registryState) forget(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.warned, id)
}

// imageRegistry returns the normalised registry address of an image
// reference ("docker.io" for Hub images), or false when ref does not parse.
func imageRegistry(ref string) (string, bool) {
	named, err := reference.ParseNormalizedNamed(strings.TrimSpace(ref))
	if err != nil {
		return "", false
	}
	d := strings.ToLower(reference.Domain(named))
	if d == "index.docker.io" || d == "registry-1.docker.io" || d == "registry.hub.docker.com" {
		d = validate.DockerHubAddress
	}
	return d, true
}

// usableLogin returns the saved login for address that u may use, or false
// (none saved, not shared with u, or its password does not open; the last
// case is logged once per registry, without content).
func (s *server) usableLogin(ctx context.Context, u store.User, address string) (stacks.Auth, bool, error) {
	row, err := s.Store.RegistryByAddress(ctx, address)
	if errors.Is(err, store.ErrNotFound) {
		return stacks.Auth{}, false, nil
	}
	if err != nil {
		return stacks.Auth{}, false, fmt.Errorf("registry lookup: %w", err)
	}
	return s.rowLogin(u, row)
}

// rowLogin opens row for u (see usableLogin).
func (s *server) rowLogin(u store.User, row store.RegistryRow) (stacks.Auth, bool, error) {
	if !u.IsAdmin && !row.Shared {
		return stacks.Auth{}, false, nil
	}
	pass, err := s.openRegistry(row)
	if err != nil {
		if s.registryState.warnOnce(row.ID) {
			s.Logger.Warn("registry credential unusable, pulling anonymously", "registry", row.ID, "address", row.Address, "err", err)
		}
		return stacks.Auth{}, false, nil
	}
	return stacks.Auth{Username: row.Username, Password: pass}, true, nil
}

// encodeRegistryAuth is the X-Registry-Auth header value for one login
// (base64url JSON, like docker's registry.EncodeAuthConfig).
func encodeRegistryAuth(address string, a stacks.Auth) (string, error) {
	b, err := json.Marshal(struct {
		Username      string `json:"username"`
		Password      string `json:"password"`
		ServerAddress string `json:"serveraddress"`
	}{a.Username, a.Password, engineAuthKey(address)})
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

// registryAuth returns the X-Registry-Auth value for pulling ref on hostID
// ("" = anonymous): the saved login of ref's registry, if the signed-in
// user in ctx may use it. Deps.RegistryAuth, when set, replaces the lookup
// (tests). Only the host doing the pull receives the value.
func (s *server) registryAuth(ctx context.Context, hostID, ref string) (string, error) {
	if s.RegistryAuth != nil {
		return s.RegistryAuth(ctx, hostID, ref)
	}
	u, ok := currentUser(ctx)
	if !ok || s.Store == nil {
		return "", nil
	}
	addr, ok := imageRegistry(ref)
	if !ok {
		return "", nil
	}
	login, ok, err := s.usableLogin(ctx, u, addr)
	if err != nil || !ok {
		return "", err
	}
	return encodeRegistryAuth(addr, login)
}

// credentialsFor returns the registry logins a stack deploy by u may use:
// only registries named by images (normalised references), and of those
// only the ones u may use (admins: all; users: shared). Keys are registry
// addresses ("docker.io", "ghcr.io", host[:port]). Images that do not
// parse (an unresolved variable, say) are skipped.
func (s *server) credentialsFor(ctx context.Context, u store.User, images []string) (stacks.Auths, error) {
	out := stacks.Auths{}
	seen := map[string]bool{}
	for _, img := range images {
		addr, ok := imageRegistry(img)
		if !ok || seen[addr] {
			continue
		}
		seen[addr] = true
		login, ok, err := s.usableLogin(ctx, u, addr)
		if err != nil {
			return nil, err
		}
		if ok {
			out[addr] = login
		}
	}
	return out, nil
}

// dockerfileImages returns the images a Dockerfile pulls: FROM lines and
// COPY/ADD --from=<image> (stage names declared with "AS" and "scratch"
// are not images). Names built from build arguments ("$BASE") cannot be
// known here; they are returned in skipped.
func dockerfileImages(content []byte) (images, skipped []string) {
	stages := map[string]bool{}
	add := func(ref string) {
		ref = strings.Trim(ref, `"'`)
		low := strings.ToLower(ref)
		switch {
		case ref == "" || low == "scratch" || stages[low]:
		case strings.Contains(ref, "$"):
			skipped = append(skipped, ref)
		case !slices.Contains(images, ref):
			images = append(images, ref)
		}
	}
	for _, line := range dockerfileLines(content) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch strings.ToUpper(fields[0]) {
		case "FROM":
			args := fields[1:]
			for len(args) > 0 && strings.HasPrefix(args[0], "--") {
				args = args[1:]
			}
			if len(args) == 0 {
				continue
			}
			add(args[0])
			if len(args) >= 3 && strings.EqualFold(args[1], "AS") {
				stages[strings.ToLower(args[2])] = true
			}
		case "COPY", "ADD":
			for _, f := range fields[1:] {
				if !strings.HasPrefix(f, "--") {
					break
				}
				if v, ok := strings.CutPrefix(f, "--from="); ok && !isStageIndex(v) {
					add(v)
				}
			}
		}
	}
	return images, skipped
}

// isStageIndex reports whether s is a numeric stage reference (--from=0).
func isStageIndex(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// reDirective is a parser directive line ("# escape=`", "# syntax=…").
var reDirective = regexp.MustCompile(`^#\s*([A-Za-z][A-Za-z0-9]*)\s*=\s*(\S+)\s*$`)

// dockerfileLines returns the instructions of a Dockerfile with
// continuation lines joined and comments dropped. It honours the escape
// parser directive (backslash or backtick) and skips here-document bodies
// of RUN, COPY and ADD (several per instruction, "<<-" and quoted words),
// so text inside them is never read as an instruction.
func dockerfileLines(content []byte) []string {
	var raw []string
	sc := bufio.NewScanner(bytes.NewReader(content))
	sc.Buffer(make([]byte, 64<<10), maxDockerfile+1)
	for sc.Scan() {
		raw = append(raw, strings.TrimSuffix(sc.Text(), "\r"))
	}
	escape := `\`
	i := 0
	// Parser directives come first; the first other line ends them.
	for ; i < len(raw); i++ {
		m := reDirective.FindStringSubmatch(strings.TrimSpace(raw[i]))
		if m == nil {
			break
		}
		if strings.EqualFold(m[1], "escape") && (m[2] == "`" || m[2] == `\`) {
			escape = m[2]
		}
	}
	var out []string
	var cur strings.Builder
	for ; i < len(raw); i++ {
		line := strings.TrimSpace(raw[i])
		if strings.HasPrefix(line, "#") || (line == "" && cur.Len() == 0) {
			continue // comments are dropped inside continuations too
		}
		if l, ok := strings.CutSuffix(line, escape); ok {
			cur.WriteString(l)
			cur.WriteByte(' ')
			continue
		}
		cur.WriteString(line)
		instr := cur.String()
		cur.Reset()
		out = append(out, instr)
		// Skip the bodies of the instruction's here-documents, in order.
		for _, h := range heredocs(instr) {
			for i+1 < len(raw) {
				i++
				body := raw[i]
				if h.strip {
					body = strings.TrimLeft(body, "\t")
				}
				if body == h.word {
					break
				}
			}
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// heredoc is one here-document opened by an instruction.
type heredoc struct {
	word  string
	strip bool // "<<-": leading tabs are removed before the end word
}

// reHeredoc matches "<<WORD", "<<-WORD", `<<"WORD"` and "<<'WORD'".
var reHeredoc = regexp.MustCompile(`<<(-?)(?:"([A-Za-z0-9_.-]+)"|'([A-Za-z0-9_.-]+)'|([A-Za-z0-9_.-]+))`)

// heredocs returns the here-documents a RUN, COPY or ADD instruction
// opens (other instructions have none). "<<<" (a shell here-string) is not
// one.
func heredocs(instr string) []heredoc {
	kw, _, _ := strings.Cut(instr, " ")
	switch strings.ToUpper(kw) {
	case "RUN", "COPY", "ADD":
	default:
		return nil
	}
	var out []heredoc
	for _, m := range reHeredoc.FindAllStringSubmatchIndex(instr, -1) {
		if m[0] > 0 && instr[m[0]-1] == '<' {
			continue
		}
		word := ""
		for g := 2; g <= 4; g++ {
			if s, e := m[2*g], m[2*g+1]; s >= 0 {
				word = instr[s:e]
			}
		}
		out = append(out, heredoc{word: word, strip: m[3] > m[2]})
	}
	return out
}

// toAuthConfigs turns logins into a build's X-Registry-Config map, keyed
// the way the engine looks them up.
func toAuthConfigs(auths stacks.Auths) map[string]docker.AuthConfig {
	if len(auths) == 0 {
		return nil
	}
	out := make(map[string]docker.AuthConfig, len(auths))
	for addr, a := range auths {
		key := engineAuthKey(addr)
		out[key] = docker.AuthConfig{Username: a.Username, Password: a.Password, ServerAddress: key}
	}
	return out
}

// dockerfileAuths returns the logins a Dockerfile-mode build by u sends:
// the usable registries named by its FROM (and COPY --from) images.
func (s *server) dockerfileAuths(ctx context.Context, u store.User, content []byte) (map[string]docker.AuthConfig, error) {
	images, skipped := dockerfileImages(content)
	if len(skipped) > 0 {
		s.Logger.Info("build: base images named by build arguments get no saved registry login", "images", skipped)
	}
	auths, err := s.credentialsFor(ctx, u, images)
	if err != nil {
		return nil, err
	}
	return toAuthConfigs(auths), nil
}

// buildAuthError is a refused registry choice of a build (400 on field
// "registries").
type buildAuthError struct{ msg string }

func (e *buildAuthError) Error() string { return e.msg }

// buildAuths returns the logins a tar or Git build by u sends: the
// registries picked in the form (ids), each of which must exist and be
// usable by u (a user's unshared registry is "unknown", like a missing
// one). No ids: no logins.
func (s *server) buildAuths(ctx context.Context, u store.User, ids []int64) (map[string]docker.AuthConfig, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > maxBuildRegistries {
		return nil, &buildAuthError{fmt.Sprintf("at most %d registries", maxBuildRegistries)}
	}
	auths := stacks.Auths{}
	for _, id := range ids {
		row, err := s.Store.RegistryByID(ctx, id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !u.IsAdmin && !row.Shared) {
			return nil, &buildAuthError{fmt.Sprintf("unknown registry %d", id)}
		}
		if err != nil {
			return nil, fmt.Errorf("registry lookup: %w", err)
		}
		login, ok, err := s.rowLogin(u, row)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, &buildAuthError{fmt.Sprintf("the saved password of registry %q can't be used; an administrator must enter it again", row.Name)}
		}
		auths[row.Address] = login
	}
	return toAuthConfigs(auths), nil
}
