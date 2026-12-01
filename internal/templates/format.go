package templates

// Parsing of the v2/v3 app-template JSON format:
//
//	{"version": "2" | "3", "templates": [ … ]}
//
// Type 1 is a container, type 2 a Swarm stack (skipped: BoxShip does
// not manage Swarm), type 3 a compose stack. Lists found in the wild are
// loose (numbers as strings, missing fields, HTML in notes), so every value
// is read leniently; a template that still does not make sense is skipped
// and counted, never failing the whole list.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Limits of a template list.
const (
	MaxListBytes   = 4 << 20
	MaxTemplates   = 1000
	maxTitle       = 128
	maxDescription = 2048
	maxNote        = 4096
	maxCategories  = 16
	maxCategory    = 64
	maxPlatform    = 32
	maxEnv         = 64
	maxEnvLabel    = 256
	maxEnvDesc     = 1024
	maxSelect      = 64
	maxPorts       = 64
	maxPortRange   = 100
	maxVolumes     = 64
	maxLabels      = 64
)

// rawList is the list document.
type rawList struct {
	Version   json.RawMessage   `json:"version"`
	Templates []json.RawMessage `json:"templates"`
}

// rawTemplate is one entry as found in lists; loose fields are RawMessage.
type rawTemplate struct {
	ID                json.RawMessage   `json:"id"`
	Type              json.RawMessage   `json:"type"`
	Title             string            `json:"title"`
	Description       string            `json:"description"`
	Note              string            `json:"note"`
	Categories        json.RawMessage   `json:"categories"`
	Platform          string            `json:"platform"`
	AdministratorOnly json.RawMessage   `json:"administrator_only"`
	Name              string            `json:"name"`
	Image             string            `json:"image"`
	Command           string            `json:"command"`
	Env               []rawEnv          `json:"env"`
	Ports             []json.RawMessage `json:"ports"`
	Volumes           []rawVolume       `json:"volumes"`
	Labels            []rawLabel        `json:"labels"`
	RestartPolicy     string            `json:"restart_policy"`
	Privileged        json.RawMessage   `json:"privileged"`
	Interactive       json.RawMessage   `json:"interactive"`
	Hostname          string            `json:"hostname"`
	Network           string            `json:"network"`
	Repository        *rawRepo          `json:"repository"`
}

type rawEnv struct {
	Name        string          `json:"name"`
	Label       string          `json:"label"`
	Description string          `json:"description"`
	Default     json.RawMessage `json:"default"`
	Preset      json.RawMessage `json:"preset"`
	Set         json.RawMessage `json:"set"` // older lists: a fixed value
	Select      []rawOption     `json:"select"`
}

type rawOption struct {
	Text    string          `json:"text"`
	Value   json.RawMessage `json:"value"`
	Default json.RawMessage `json:"default"`
}

type rawVolume struct {
	Container string          `json:"container"`
	Bind      string          `json:"bind"`
	ReadOnly  json.RawMessage `json:"readonly"`
}

type rawLabel struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
}

type rawRepo struct {
	URL       string `json:"url"`
	Stackfile string `json:"stackfile"`
}

// Parse reads a v2/v3 app-template list. source names the list (its URL,
// or "builtin") and is part of each template's ID. Templates that are
// invalid or Swarm-only are skipped and counted. err is set only when the
// document itself is unusable.
func Parse(data []byte, source string) (ts []Template, skipped int, err error) {
	if len(data) > MaxListBytes {
		return nil, 0, fmt.Errorf("template list is larger than %d MiB", MaxListBytes>>20)
	}
	var doc rawList
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, 0, fmt.Errorf("template list is not valid JSON: %v", err)
	}
	v := looseString(doc.Version)
	if v != "2" && v != "3" {
		return nil, 0, errors.New(`template list must have "version" "2" or "3"`)
	}
	if len(doc.Templates) > MaxTemplates {
		return nil, 0, fmt.Errorf("template list has more than %d templates", MaxTemplates)
	}
	seen := map[string]bool{}
	for i, raw := range doc.Templates {
		t, ok := parseOne(raw, source, i)
		if !ok || seen[t.ID] {
			skipped++
			continue
		}
		seen[t.ID] = true
		ts = append(ts, t)
	}
	return ts, skipped, nil
}

func parseOne(raw json.RawMessage, source string, index int) (Template, bool) {
	var r rawTemplate
	if err := json.Unmarshal(raw, &r); err != nil {
		return Template{}, false
	}
	typ, ok := looseInt(r.Type)
	if !ok {
		return Template{}, false
	}
	t := Template{
		Title:             cleanLine(r.Title, maxTitle),
		Description:       cleanText(r.Description, maxDescription),
		Note:              cleanText(r.Note, maxNote),
		Platform:          cleanLine(r.Platform, maxPlatform),
		AdministratorOnly: looseBool(r.AdministratorOnly),
		Categories:        categories(r.Categories),
	}
	if t.Title == "" {
		return Template{}, false
	}
	env, ok := parseEnv(r.Env)
	if !ok {
		return Template{}, false
	}
	t.Env = env
	key := looseString(r.ID)
	if key == "" {
		key = "#" + strconv.Itoa(index)
	}
	switch typ {
	case 1:
		t.Type = TypeContainer
		spec, ok := containerSpec(&r, env)
		if !ok {
			return Template{}, false
		}
		t.ContainerSpec = spec
		t.ID = makeID(source, key, t.Title, spec.Image)
	case 3:
		t.Type = TypeStack
		if r.Repository == nil {
			// Inline stacks (compose text in the list) are not part of the
			// format BoxShip fetches; without a repository there is
			// nothing to fetch.
			return Template{}, false
		}
		repo, ok := parseRepo(*r.Repository)
		if !ok {
			return Template{}, false
		}
		t.Repository = &repo
		t.ID = makeID(source, key, t.Title, repo.URL+"|"+repo.Stackfile)
	default:
		// 2 (Swarm) and unknown types.
		return Template{}, false
	}
	return t, true
}

// makeID: 12 hex characters of SHA-256 over the list, the template's key
// (its v3 id, else its position), title and image/repository. Stable while
// the list does not change; unique across lists.
func makeID(source, key, title, what string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + key + "\x00" + title + "\x00" + what))
	return hex.EncodeToString(sum[:6])
}

var reID = regexp.MustCompile(`^[0-9a-f]{12}$`)

// ValidID reports whether s has the form of a template ID.
func ValidID(s string) bool { return reID.MatchString(s) }

func parseRepo(r rawRepo) (Repo, bool) {
	u, ref, _ := strings.Cut(strings.TrimSpace(r.URL), "#")
	rr, err := validate.TemplateRepo(strings.TrimSpace(r.URL), strings.TrimPrefix(strings.TrimSpace(r.Stackfile), "/"))
	if err != nil {
		return Repo{}, false
	}
	return Repo{URL: strings.TrimSuffix(strings.TrimSuffix(u, "/"), ".git"), Ref: ref, Stackfile: rr.File}, true
}

func parseEnv(in []rawEnv) ([]EnvField, bool) {
	if len(in) > maxEnv {
		return nil, false
	}
	out := make([]EnvField, 0, len(in))
	names := map[string]bool{}
	for _, e := range in {
		name := strings.TrimSpace(e.Name)
		if !validate.EnvName(name) || names[name] {
			return nil, false
		}
		names[name] = true
		f := EnvField{
			Name:        name,
			Label:       cleanLine(e.Label, maxEnvLabel),
			Description: cleanText(e.Description, maxEnvDesc),
			Default:     looseString(e.Default),
			Preset:      looseBool(e.Preset),
		}
		if f.Label == "" {
			f.Label = name
		}
		if set := looseString(e.Set); len(e.Set) > 0 && string(e.Set) != "null" {
			f.Default, f.Preset = set, true
		}
		if len(e.Select) > maxSelect {
			return nil, false
		}
		for _, o := range e.Select {
			opt := EnvOption{Text: cleanLine(o.Text, maxEnvLabel), Value: looseString(o.Value), Default: looseBool(o.Default)}
			if !validate.TemplateEnvValue(opt.Value) {
				return nil, false
			}
			if opt.Text == "" {
				opt.Text = opt.Value
			}
			if opt.Default {
				f.Default = opt.Value
			}
			f.Select = append(f.Select, opt)
		}
		if len(f.Select) > 0 && !f.hasOption(f.Default) {
			f.Default = f.Select[0].Value
		}
		if !validate.TemplateEnvValue(f.Default) {
			return nil, false
		}
		out = append(out, f)
	}
	return out, true
}

var restartPolicies = map[string]bool{"no": true, "always": true, "unless-stopped": true, "on-failure": true}

// containerSpec maps a type-1 template onto the container form's spec, with
// each variable at its default. The result passes ContainerSpec.Validate.
func containerSpec(r *rawTemplate, env []EnvField) (*docker.ContainerSpec, bool) {
	image := strings.TrimSpace(r.Image)
	if _, err := validate.ImageRef(image); err != nil {
		return nil, false
	}
	s := &docker.ContainerSpec{Image: image, Labels: map[string]string{}}
	if n := strings.TrimSpace(r.Name); validate.ContainerName(n) {
		s.Name = n
	}
	if c := strings.TrimSpace(r.Command); c != "" {
		args, ok := splitCommand(c)
		if !ok {
			return nil, false
		}
		s.Cmd = args
	}
	for _, e := range env {
		s.Env = append(s.Env, e.Name+"="+e.Default)
	}
	if len(r.Ports) > maxPorts {
		return nil, false
	}
	for _, p := range r.Ports {
		ps, ok := parsePort(looseString(p))
		if !ok {
			return nil, false
		}
		s.Ports = append(s.Ports, ps...)
	}
	if len(r.Volumes) > maxVolumes {
		return nil, false
	}
	for _, v := range r.Volumes {
		m := docker.MountSpec{Type: docker.MountVolume, Target: strings.TrimSpace(v.Container), ReadOnly: looseBool(v.ReadOnly)}
		if b := strings.TrimSpace(v.Bind); b != "" {
			m.Type, m.Source = docker.MountBind, b
		} else if s.Name != "" {
			// A named volume keeps the data when the container is
			// recreated or removed ("<name>-<path>"); without a container
			// name it stays anonymous. The user can change it in the form.
			if n := volumeName(s.Name, m.Target); validate.VolumeName(n) {
				m.Source = n
			}
		}
		s.Mounts = append(s.Mounts, m)
	}
	if len(r.Labels) > maxLabels {
		return nil, false
	}
	for _, l := range r.Labels {
		name := strings.TrimSpace(l.Name)
		if strings.HasPrefix(name, "com.docker.compose.") {
			// Compose's own labels would attach the container to a
			// compose project (and BoxShip's protections key on
			// them); a template never sets them.
			continue
		}
		s.Labels[name] = looseString(l.Value)
	}
	if p := strings.TrimSpace(r.RestartPolicy); p != "" {
		if !restartPolicies[p] {
			return nil, false
		}
		s.Restart.Name = p
	}
	s.Privileged = looseBool(r.Privileged)
	if looseBool(r.Interactive) {
		s.OpenStdin, s.TTY = true, true
	}
	s.Hostname = strings.TrimSpace(r.Hostname)
	s.Network = strings.TrimSpace(r.Network)
	if len(s.Validate()) > 0 {
		return nil, false
	}
	return s, true
}

var reNotVolumeChar = regexp.MustCompile(`[^a-z0-9_.-]+`)

// volumeName: "uptime-kuma" and "/app/data" → "uptime-kuma-app-data".
func volumeName(container, target string) string {
	slug := strings.Trim(reNotVolumeChar.ReplaceAllString(strings.ToLower(target), "-"), "-.")
	if slug == "" {
		return container + "-data"
	}
	return truncate(container+"-"+slug, 128)
}

// parsePort reads "[ip:][host:]container[/proto]", where host and container
// may be equal-length ranges ("8000-8002:8000-8002"). A missing host part
// means a random host port.
func parsePort(s string) ([]docker.PortBinding, bool) {
	s = strings.TrimSpace(s)
	proto := "tcp"
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		proto = strings.ToLower(s[i+1:])
		s = s[:i]
	}
	if !validate.Protocol(proto) {
		return nil, false
	}
	parts := strings.Split(s, ":")
	var ip, host, cont string
	switch len(parts) {
	case 1:
		cont = parts[0]
	case 2:
		host, cont = parts[0], parts[1]
	case 3:
		ip, host, cont = parts[0], parts[1], parts[2]
	default:
		return nil, false
	}
	if !validate.HostIP(ip) {
		return nil, false
	}
	c0, c1, ok := portRange(cont)
	if !ok {
		return nil, false
	}
	h0, h1 := 0, -1
	if host != "" {
		if h0, h1, ok = portRange(host); !ok || h1-h0 != c1-c0 {
			return nil, false
		}
	}
	var out []docker.PortBinding
	for i := 0; i <= c1-c0; i++ {
		b := docker.PortBinding{HostIP: ip, ContainerPort: uint16(c0 + i), Protocol: proto}
		if h1 >= 0 {
			b.HostPort = uint16(h0 + i)
		}
		out = append(out, b)
	}
	return out, true
}

func portRange(s string) (int, int, bool) {
	a, b, isRange := strings.Cut(s, "-")
	lo, err := strconv.Atoi(a)
	if err != nil || !validate.Port(lo) {
		return 0, 0, false
	}
	hi := lo
	if isRange {
		if hi, err = strconv.Atoi(b); err != nil || !validate.Port(hi) || hi < lo || hi-lo >= maxPortRange {
			return 0, 0, false
		}
	}
	return lo, hi, true
}

// splitCommand splits a command line into arguments: whitespace separates,
// single and double quotes group, a backslash escapes the next character
// (outside single quotes). No variables or globbing.
func splitCommand(s string) ([]string, bool) {
	var args []string
	var cur strings.Builder
	inArg := false
	var quote rune
	escaped := false
	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, inArg = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inArg = r, true
		case unicode.IsSpace(r):
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if quote != 0 || escaped {
		return nil, false
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args, true
}

func categories(raw json.RawMessage) []string {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		if c := cleanLine(looseString(raw), maxCategory); c != "" {
			return []string{c}
		}
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, v := range list {
		c := cleanLine(looseString(v), maxCategory)
		if c == "" || seen[strings.ToLower(c)] {
			continue
		}
		seen[strings.ToLower(c)] = true
		out = append(out, c)
		if len(out) == maxCategories {
			break
		}
	}
	return out
}

// looseString reads a JSON string, number or bool as text ("" otherwise).
func looseString(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return strconv.FormatBool(b)
	}
	return ""
}

func looseInt(raw json.RawMessage) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(looseString(raw)))
	return n, err == nil
}

func looseBool(raw json.RawMessage) bool {
	switch strings.ToLower(strings.TrimSpace(looseString(raw))) {
	case "true", "1", "yes":
		return true
	}
	return false
}

var (
	reBreak = regexp.MustCompile(`(?i)<\s*(br\s*/?|/p|/div|/li|/h[1-6])\s*>`)
	reTag   = regexp.MustCompile(`<[^>]*>`)
	reSpace = regexp.MustCompile(`[ \t]+`)
	reLines = regexp.MustCompile(`\n{3,}`)
)

// cleanText makes plain text of a description or note: tags removed (line
// breaks kept for <br>, </p> and similar), entities decoded, control
// characters dropped, length capped. The UI shows it as text, never HTML.
func cleanText(s string, max int) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = reBreak.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	// A decoded "&lt;b&gt;" is text, which is fine: it is never rendered.
	s = strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if r == '\t' {
			return ' '
		}
		// Format characters (bidi overrides, zero-width marks) could make
		// the text read differently from what it is.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(reSpace.ReplaceAllString(l, " "))
	}
	s = reLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	return truncate(strings.TrimSpace(s), max)
}

// cleanLine is cleanText on one line.
func cleanLine(s string, max int) string {
	return truncate(strings.Join(strings.Fields(cleanText(s, max*2)), " "), max)
}

// truncate cuts s to at most max bytes on a rune boundary.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
