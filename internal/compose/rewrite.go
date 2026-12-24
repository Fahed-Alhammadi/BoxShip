package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/compose-spec/compose-go/v2/override"
	"github.com/compose-spec/compose-go/v2/types"
	"go.yaml.in/yaml/v4"
)

// Adopt turns an external project's compose file into a stack. The stack
// runs from its own folder under the stacks dir, so every path that was
// relative to the project's working directory is made absolute first: the
// containers keep using the same host folders.

// CodeRelative marks a path Adopt could not rewrite (home folder, or a
// variable before the first "/"); CodeUnreadable one that compose reads
// itself, inside BoxShip's container, where only the stacks folder is
// mounted.
const (
	CodeRelative   = "relative-path"
	CodeUnreadable = "unreadable-path"
	CodeMerged     = "merged"
)

// RewriteRelative makes the relative host paths of compose absolute under
// workDir (an absolute, clean path): bind sources of service volumes (short
// and long syntax), env_file, label_file, build contexts (not Git, URLs or
// other services), the files of top-level configs and secrets, and the
// folder of bind-type volumes. As in compose, only the short volume syntax
// needs a leading "." for a path (a bare word is a volume's name there).
// env_file .env stays: it is the stack's own .env. It edits the YAML node tree, so
// comments and layout stay; nodes shared through anchors are rewritten
// once, where they are defined. "~" paths and values with a variable
// before the first "/" are left as they are, with a warning.
func RewriteRelative(compose, workDir string) (string, []Issue, error) {
	if !path.IsAbs(workDir) || path.Clean(workDir) != workDir {
		return "", nil, errors.New("the working directory must be an absolute, clean path")
	}
	if len(compose) > MaxInput {
		return "", nil, fmt.Errorf("the file is larger than %d KiB", MaxInput>>10)
	}
	t, perr := parseTree(context.Background(), compose)
	if perr != nil {
		return "", nil, fmt.Errorf("line %d: %s", perr.Line, perr.Message)
	}
	top := t.root()
	if top == nil {
		return "", nil, errors.New("the top level of the compose file is not a mapping")
	}
	rw := &rewriter{t: t, dir: workDir, done: map[*yaml.Node]bool{}}
	for _, section := range []string{"services", "jobs"} {
		_, sv := t.get(top, section)
		for _, sp := range t.pairs(sv) {
			svc := resolve(sp.value)
			rw.container(svc)
			if _, hooks := t.get(svc, "pre_start"); hooks != nil && hooks.Kind == yaml.SequenceNode {
				for _, h := range hooks.Content {
					rw.container(resolve(h))
				}
			}
			if _, b := t.get(svc, "build"); b != nil {
				rw.build(b)
			}
		}
	}
	for _, section := range []string{"configs", "secrets"} {
		_, sec := t.get(top, section)
		for _, p := range t.pairs(sec) {
			if _, f := t.get(p.value, "file"); f != nil && f.Kind == yaml.ScalarNode {
				rw.plain(f)
			}
		}
	}
	_, vols := t.get(top, "volumes")
	for _, p := range t.pairs(vols) {
		_, driver := t.get(p.value, "driver")
		_, opts := t.get(p.value, "driver_opts")
		_, o := t.get(opts, "o")
		_, dev := t.get(opts, "device")
		if driver != nil && driver.Value == "local" && o != nil && o.Value == "bind" && dev != nil {
			rw.plain(dev)
		}
	}
	if t.err != nil {
		return "", nil, t.err
	}
	out, err := encode(t.doc)
	if err != nil {
		return "", nil, err
	}
	return out, rw.issues, nil
}

type rewriter struct {
	t      *tree
	dir    string
	done   map[*yaml.Node]bool
	issues []Issue
}

// container rewrites the paths of a service, job or hook.
func (r *rewriter) container(c *yaml.Node) {
	if _, vols := r.t.get(c, "volumes"); vols != nil && vols.Kind == yaml.SequenceNode {
		for _, item := range vols.Content {
			r.volume(resolve(item))
		}
	}
	for _, key := range []string{"env_file", "label_file"} {
		if _, f := r.t.get(c, key); f != nil {
			r.files(f)
		}
	}
}

// build rewrites the contexts of a service's build.
func (r *rewriter) build(b *yaml.Node) {
	if b.Kind == yaml.ScalarNode {
		r.context(b, "")
		return
	}
	if _, c := r.t.get(b, "context"); c != nil {
		r.context(c, "")
	}
	_, more := r.t.get(b, "additional_contexts")
	switch {
	case more == nil:
	case more.Kind == yaml.SequenceNode:
		for _, item := range more.Content { // name=context
			item = resolve(item)
			if name, _, ok := strings.Cut(item.Value, "="); ok {
				r.context(item, name+"=")
			}
		}
	default:
		for _, p := range r.t.pairs(more) {
			r.context(resolve(p.value), "")
		}
	}
}

// relative reports whether a host path is relative to the project folder,
// and warns about the forms that cannot be rewritten. In the short volume
// syntax a path without a leading "." is a volume's name.
func (r *rewriter) relative(n *yaml.Node, p string, shortVolume bool) bool {
	first := p
	if i := strings.IndexByte(p, '/'); i >= 0 {
		first = p[:i]
	}
	switch {
	case p == "" || path.IsAbs(p):
		return false
	case strings.HasPrefix(p, "~"):
		r.warn(n, fmt.Sprintf("%s refers to a home folder, which BoxShip does not know: write the full path on the host (for example /home/you), or add HOME=/home/you to .env", p))
		return false
	case strings.Contains(first, "$"):
		r.warn(n, fmt.Sprintf("%s starts with a variable: if it is relative, make it absolute", p))
		return false
	}
	return !shortVolume || p == "." || p == ".." || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../")
}

func (r *rewriter) warn(n *yaml.Node, msg string) {
	r.issues = append(r.issues, Issue{Line: n.Line, Column: n.Column, Code: CodeRelative, Message: msg})
}

func (r *rewriter) abs(p string) string { return path.Join(r.dir, p) }

// plain rewrites a scalar that is a path.
func (r *rewriter) plain(n *yaml.Node) {
	if n.Kind != yaml.ScalarNode || r.done[n] {
		return
	}
	r.done[n] = true
	if r.relative(n, n.Value, false) {
		n.Value = r.abs(n.Value)
	}
}

// ownRead warns about a path that compose reads itself.
func (r *rewriter) ownRead(n *yaml.Node, what, p string) {
	if path.IsAbs(p) {
		r.issues = append(r.issues, Issue{Line: n.Line, Column: n.Column, Code: CodeUnreadable,
			Message: fmt.Sprintf("BoxShip reads the %s %s itself, but sees only its stacks folder: copy it into the stack's folder there and write its path from that folder, for example ./%s", what, p, path.Base(p))})
	}
}

// volume rewrites one item of a service's volumes.
func (r *rewriter) volume(n *yaml.Node) {
	if n == nil || r.done[n] {
		return
	}
	switch n.Kind {
	case yaml.ScalarNode:
		r.done[n] = true
		src, rest, ok := strings.Cut(n.Value, ":")
		if !ok {
			return // anonymous volume ("/data")
		}
		if r.relative(n, src, true) {
			n.Value = r.abs(src) + ":" + rest
		}
	case yaml.MappingNode:
		_, t := r.t.get(n, "type")
		if t == nil || t.Value != "bind" {
			return
		}
		if _, s := r.t.get(n, "source"); s != nil {
			r.plain(s)
		}
	}
}

// files rewrites env_file or label_file: a string, a list of strings, or a
// list of {path: …} mappings.
func (r *rewriter) files(n *yaml.Node) {
	switch n.Kind {
	case yaml.ScalarNode:
		if r.done[n] || path.Clean(n.Value) == ".env" {
			return
		}
		r.plain(n)
		r.ownRead(n, "file", n.Value)
	case yaml.SequenceNode:
		for _, item := range n.Content {
			item = resolve(item)
			if item.Kind == yaml.ScalarNode {
				r.files(item)
			} else if _, p := r.t.get(item, "path"); p != nil && p.Kind == yaml.ScalarNode {
				r.files(p)
			}
		}
	}
}

// context rewrites a build context (after prefix in the text) unless it is
// fetched remotely or is another service.
func (r *rewriter) context(n *yaml.Node, prefix string) {
	if n.Kind != yaml.ScalarNode || r.done[n] {
		return
	}
	c := strings.TrimPrefix(n.Value, prefix)
	if remoteContext(c) || strings.HasPrefix(c, types.ServicePrefix) {
		return
	}
	r.done[n] = true
	if r.relative(n, c, false) {
		c = r.abs(c)
		n.Value = prefix + c
	}
	r.ownRead(n, "build folder", c)
}

// encode writes a node tree back with two-space indentation.
func encode(doc *yaml.Node) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// Merge combines several compose files (contents, in the order compose
// applies them) into one, after making each file's relative paths absolute
// under workDir. It uses compose's own merge rules. Comments and anchors
// are lost; the result carries a warning saying so.
func Merge(files []string, workDir string) (string, []Issue, error) {
	if len(files) == 0 {
		return "", nil, errors.New("no compose file to merge")
	}
	var issues []Issue
	merged := map[string]any{}
	for i, f := range files {
		rewritten, is, err := RewriteRelative(f, workDir)
		if err != nil {
			return "", nil, fmt.Errorf("file %d: %w", i+1, err)
		}
		for _, x := range is {
			x.Message = fmt.Sprintf("file %d, line %d: %s", i+1, x.Line, x.Message)
			x.Line, x.Column = 0, 0
			issues = append(issues, x)
		}
		var m map[string]any
		if err := yaml.Unmarshal([]byte(rewritten), &m); err != nil {
			return "", nil, fmt.Errorf("file %d: %w", i+1, err)
		}
		if merged, err = override.Merge(merged, m); err != nil {
			return "", nil, fmt.Errorf("merge file %d: %w", i+1, err)
		}
	}
	out, err := yaml.Marshal(merged)
	if err != nil {
		return "", nil, err
	}
	issues = append([]Issue{{Code: CodeMerged, Message: fmt.Sprintf(
		"%d compose files were merged into one: comments and anchors of the originals are not kept", len(files))}}, issues...)
	return string(out), issues, nil
}
