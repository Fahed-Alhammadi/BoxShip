package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// The YAML node tree of a compose file: parsed once per call, used to find
// the line of an error or warning, to refuse what the server does not
// accept before compose-go sees it, and for comment-preserving edits
// (rewrite.go). The tree keeps aliases as alias nodes, so an alias bomb
// never expands here; every walk spends from one budget per document and
// checks the context, so no input can make a walk slow.

// Limits of a tree.
const (
	// maxTreeNodes is the most nodes (aliases included) a document may hold.
	maxTreeNodes = 200_000
	// maxVisits is the walk budget of one document: merged mapping entries
	// visited by pairs (each mapping's merged entries are built once and
	// cached).
	maxVisits = 100_000
	// maxMergeDepth is the longest chain of merge keys ("<<") followed.
	maxMergeDepth = 8
	// maxAliasRatio: a document may hold at most this many aliases per
	// other node (plus a small allowance), else it is an alias bomb.
	maxAliasRatio = 4
)

// errMultiDoc: a stack's compose.yaml is one YAML document.
var errMultiDoc = errors.New("a compose file must hold exactly one YAML document")

// errTooComplex: the document exceeds a walk budget.
var errTooComplex = errors.New("the compose file is too complex (too many nodes, aliases or merged keys)")

// tree is a parsed and checked compose document.
type tree struct {
	ctx    context.Context
	doc    *yaml.Node
	visits int
	err    error
	memo   map[*yaml.Node][]pair
}

// parseTree parses text into a checked tree. Refused (as an Issue at its
// line): YAML syntax errors, several documents, explicit tags on mapping
// keys other than !!str, !!merge and !!null, !!binary anywhere, merge chains
// deeper than maxMergeDepth, and documents that are too large or too
// alias-heavy.
func parseTree(ctx context.Context, text string) (*tree, *Issue) {
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, &Issue{Message: "the compose file is empty"}
		}
		return nil, yamlIssue(err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, yamlIssue(err)
		}
		return nil, &Issue{Line: extra.Line, Message: errMultiDoc.Error()}
	}
	t := &tree{ctx: ctx, doc: &doc, memo: map[*yaml.Node][]pair{}}
	if is := t.check(); is != nil {
		return nil, is
	}
	return t, nil
}

// keyTags are the explicit tags a mapping key may carry.
var keyTags = map[string]bool{"": true, "!!str": true, "!!merge": true, "!!null": true}

// explicitTag is the tag written in the text, "" when there is none.
func explicitTag(n *yaml.Node) string {
	if n.Style&yaml.TaggedStyle != 0 {
		return n.Tag
	}
	return ""
}

// check walks every node once (aliases are not followed): node count, alias
// ratio, tags, and the depth of merge chains (memoised per mapping).
func (t *tree) check() *Issue {
	nodes, aliases := 0, 0
	var walk func(n *yaml.Node, depth int) *Issue
	walk = func(n *yaml.Node, depth int) *Issue {
		if n == nil {
			return nil
		}
		nodes++
		if nodes > maxTreeNodes || depth > 512 {
			return &Issue{Line: n.Line, Column: n.Column, Message: errTooComplex.Error()}
		}
		if nodes%1024 == 0 && t.ctx.Err() != nil {
			return &Issue{Message: "validation cancelled: " + t.ctx.Err().Error()}
		}
		if n.Kind == yaml.AliasNode {
			aliases++
			return nil
		}
		if n.Tag == "!!binary" || explicitTag(n) == "!!binary" {
			return &Issue{Line: n.Line, Column: n.Column, Code: "yaml-tag", Message: "binary values (!!binary) are not supported in compose files"}
		}
		if n.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := n.Content[i]
				if tag := explicitTag(k); !keyTags[tag] || (k.Kind != yaml.ScalarNode) {
					return &Issue{Line: k.Line, Column: k.Column, Code: "yaml-tag",
						Message: fmt.Sprintf("mapping keys must be plain text (found %s)", keyDescription(k))}
				}
			}
		}
		for _, c := range n.Content {
			if is := walk(c, depth+1); is != nil {
				return is
			}
		}
		return nil
	}
	if is := walk(t.doc, 0); is != nil {
		return is
	}
	if aliases > maxAliasRatio*(nodes-aliases)+100 {
		return &Issue{Message: errTooComplex.Error()}
	}
	// Merge chains: depth of each mapping's merges, memoised.
	depths := map[*yaml.Node]int{}
	var mergeDepth func(m *yaml.Node, guard int) int
	mergeDepth = func(m *yaml.Node, guard int) int {
		m = resolve(m)
		if m == nil || m.Kind != yaml.MappingNode {
			return 0
		}
		if d, ok := depths[m]; ok {
			return d
		}
		if guard > maxMergeDepth+1 {
			return guard
		}
		depths[m] = maxMergeDepth + 1 // cycle guard while computing
		d := 0
		for _, src := range mergeSources(m) {
			if sd := 1 + mergeDepth(src, guard+1); sd > d {
				d = sd
			}
		}
		depths[m] = d
		return d
	}
	var issue *Issue
	var scan func(n *yaml.Node)
	scan = func(n *yaml.Node) {
		if n == nil || issue != nil || n.Kind == yaml.AliasNode {
			return
		}
		if n.Kind == yaml.MappingNode && mergeDepth(n, 0) > maxMergeDepth {
			issue = &Issue{Line: n.Line, Column: n.Column, Code: "merge-depth",
				Message: fmt.Sprintf("merge keys (<<) nest more than %d levels deep", maxMergeDepth)}
			return
		}
		for _, c := range n.Content {
			scan(c)
		}
	}
	scan(t.doc)
	return issue
}

func keyDescription(k *yaml.Node) string {
	switch {
	case k.Kind != yaml.ScalarNode:
		return "a complex key"
	case explicitTag(k) != "":
		return "a " + explicitTag(k) + " key"
	}
	return "a tagged key"
}

// isMergeKey reports whether k is a merge key ("<<" not quoted or tagged
// as a string).
func isMergeKey(k *yaml.Node) bool {
	return k.Kind == yaml.ScalarNode && k.Value == "<<" && k.Tag == "!!merge"
}

// mergeSources returns the distinct mappings merged into m by its merge
// keys, in order.
func mergeSources(m *yaml.Node) []*yaml.Node {
	var out []*yaml.Node
	seen := map[*yaml.Node]bool{}
	addSrc := func(n *yaml.Node) {
		n = resolve(n)
		if n != nil && n.Kind == yaml.MappingNode && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if !isMergeKey(m.Content[i]) {
			continue
		}
		v := resolve(m.Content[i+1])
		if v != nil && v.Kind == yaml.SequenceNode {
			for _, item := range v.Content {
				addSrc(item)
			}
			continue
		}
		addSrc(v)
	}
	return out
}

// spend pays n visits from the budget; false (and t.err set) when the
// budget is gone or the context ended.
func (t *tree) spend(n int) bool {
	if t.err != nil {
		return false
	}
	t.visits += n
	if t.visits > maxVisits {
		t.err = errTooComplex
		return false
	}
	if t.visits%1024 < n && t.ctx.Err() != nil {
		t.err = t.ctx.Err()
		return false
	}
	return true
}

// root returns the top-level mapping, or nil.
func (t *tree) root() *yaml.Node {
	doc := t.doc
	if doc == nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil
	}
	n := resolve(doc.Content[0])
	if n.Kind != yaml.MappingNode {
		return nil
	}
	return n
}

// resolve follows alias nodes (bounded, in case of a cycle).
func resolve(n *yaml.Node) *yaml.Node {
	for i := 0; n != nil && n.Kind == yaml.AliasNode && i < 16; i++ {
		n = n.Alias
	}
	return n
}

// pair is one key and value of a mapping.
type pair struct{ key, value *yaml.Node }

// pairs lists a mapping's entries, then the entries its merge keys bring in
// (own keys win; earlier merge sources win over later ones, as in YAML).
// Each merge source is visited once; the result is cached per mapping and
// every entry is paid from the document's budget (an exhausted budget
// returns what was gathered and sets t.err).
func (t *tree) pairs(m *yaml.Node) []pair {
	m = resolve(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	if p, ok := t.memo[m]; ok {
		return p
	}
	var out []pair
	seenKey := map[string]bool{}
	seenSrc := map[*yaml.Node]bool{m: true}
	var add func(n *yaml.Node, depth int)
	add = func(n *yaml.Node, depth int) {
		if depth > maxMergeDepth || t.err != nil {
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if isMergeKey(k) || seenKey[k.Value] {
				continue
			}
			if !t.spend(1) {
				return
			}
			seenKey[k.Value] = true
			out = append(out, pair{k, n.Content[i+1]})
		}
		for _, src := range mergeSources(n) {
			if !seenSrc[src] {
				seenSrc[src] = true
				add(src, depth+1)
			}
		}
	}
	add(m, 0)
	t.memo[m] = out
	return out
}

// get returns the key and value nodes of key in mapping m (merge keys
// included), or nils.
func (t *tree) get(m *yaml.Node, key string) (k, v *yaml.Node) {
	for _, p := range t.pairs(m) {
		if p.key.Value == key {
			return p.key, resolve(p.value)
		}
	}
	return nil, nil
}

// locate finds the node at path (mapping keys, or decimal indexes into
// sequences) below the document's top-level mapping and returns its
// position: the key's for a mapping entry, the item's for a sequence item.
// When the full path does not exist it returns the deepest part that does
// (0, 0 when nothing matches).
func (t *tree) locate(path ...string) (line, col int) {
	n := t.root()
	if n == nil {
		return 0, 0
	}
	for _, seg := range path {
		n = resolve(n)
		switch {
		case n == nil:
			return line, col
		case n.Kind == yaml.MappingNode:
			k, v := t.get(n, seg)
			if k == nil {
				return line, col
			}
			line, col = k.Line, k.Column
			n = v
		case n.Kind == yaml.SequenceNode:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(n.Content) {
				return line, col
			}
			item := n.Content[i]
			line, col = item.Line, item.Column
			n = item
		default:
			return line, col
		}
	}
	return line, col
}

var reYAMLLine = regexp.MustCompile(`line (\d+)(?::(\d+))?`)

// yamlIssue turns a YAML syntax error into an Issue at its line.
func yamlIssue(err error) *Issue {
	msg := err.Error()
	is := &Issue{Message: msg}
	if m := reYAMLLine.FindStringSubmatch(msg); m != nil {
		is.Line, _ = strconv.Atoi(m[1])
		if m[2] != "" {
			is.Column, _ = strconv.Atoi(m[2])
		}
	}
	return is
}

var (
	reValidating = regexp.MustCompile(`^validating [^:]+: `)
	reAdditional = regexp.MustCompile(`additional propert(?:y|ies) '([^']+)'`)
	reService    = regexp.MustCompile(`services?[ .]"?([A-Za-z0-9_-]+)"?`)
	reCompPath   = regexp.MustCompile(`^((?:services|networks|volumes|configs|secrets|models|jobs|include|name|x-[^ .]+)(?:\.[^ :]+)?)`)
	reInterpPath = regexp.MustCompile(`interpolating ([^ :]+):`)
	reQuotedKey  = regexp.MustCompile(`: "([^"]+)" is not a known key`)
)

// loaderIssue turns a compose-go loading error into Issues with the best
// line it can find: the dotted path at the start of schema errors, else a
// service named in the message, else the YAML line in the text.
func loaderIssue(t *tree, err error) []Issue {
	var out []Issue
	for _, msg := range splitErrors(err) {
		msg = strings.TrimSpace(strings.TrimPrefix(msg, "failed to parse compose.yaml: "))
		msg = reValidating.ReplaceAllString(msg, "")
		if p, ok := strings.CutSuffix(msg, " false schema"); ok {
			// An unknown key: the schema allows nothing else there.
			if i := strings.LastIndexByte(p, '.'); i > 0 {
				msg = fmt.Sprintf("%s: %q is not a known key here", p[:i], p[i+1:])
			}
		}
		is := Issue{Message: msg}
		if m := reInterpPath.FindStringSubmatch(msg); m != nil {
			is.Line, is.Column = t.locate(strings.Split(m[1], ".")...)
		} else if m := reCompPath.FindStringSubmatch(msg); m != nil {
			path := strings.Split(m[1], ".")
			if a := reAdditional.FindStringSubmatch(msg); a != nil {
				path = append(path, a[1])
			}
			if q := reQuotedKey.FindStringSubmatch(msg); q != nil {
				path = append(path, q[1])
			}
			is.Line, is.Column = t.locate(path...)
		}
		if is.Line == 0 {
			if m := reService.FindStringSubmatch(msg); m != nil {
				is.Line, is.Column = t.locate("services", m[1])
			}
		}
		if is.Line == 0 {
			if yi := yamlIssue(errors.New(msg)); yi.Line > 0 {
				is.Line, is.Column = yi.Line, yi.Column
			}
		}
		out = append(out, is)
	}
	return out
}

// splitErrors splits a joined error (interpolation reports one per value)
// into its messages.
func splitErrors(err error) []string {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var out []string
		for _, e := range j.Unwrap() {
			out = append(out, splitErrors(e)...)
		}
		if len(out) > 0 {
			return out
		}
	}
	return []string{err.Error()}
}
