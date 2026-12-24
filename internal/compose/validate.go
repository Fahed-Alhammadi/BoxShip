package compose

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"sync/atomic"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"go.yaml.in/yaml/v4"
)

// MaxInput is the largest compose text Validate parses (the stack file
// limit setting goes up to 4 MiB; callers apply the configured, smaller
// limit first).
const MaxInput = 4 << 20

// maxConcurrent validations run at once; others wait (CPU bound).
const maxConcurrent = 4

var sem = make(chan struct{}, maxConcurrent)

// fileName is the name compose-go sees for the stack's file.
const fileName = "compose.yaml"

// Validate checks a stack's compose file the way `docker compose` will
// load it on the host, without reading anything on the server: `include`
// and `extends.file` are refused, `env_file`, `label_file` and the files
// of configs, secrets and builds are left for the host, and variables are
// interpolated from the stack's .env only (never the server's
// environment). "~" and ${HOME} are refused unless .env sets HOME (home.go
// says why). name is the project name; workDir is the stack's folder on
// the host (used only for lint). Errors block saving; warnings never do.
func Validate(ctx context.Context, name, workDir, compose, env string) Result {
	res := Result{Errors: []Issue{}, Warnings: []Issue{}, Services: []string{}, Images: []string{}}
	if len(compose) > MaxInput || len(env) > MaxInput {
		res.Errors = append(res.Errors, Issue{Message: fmt.Sprintf("the file is larger than %d KiB", MaxInput>>10)})
		return res
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		res.Errors = append(res.Errors, Issue{Message: "validation cancelled: " + ctx.Err().Error()})
		return res
	}
	return validate(ctx, name, workDir, compose, env, true)
}

// CheckDeployable runs the refusals of Validate (no lint) on a stack's
// files and returns the first error, or nil. It reads no file and no
// environment, so the host's runner can call it again before `docker
// compose` as a second line of defence.
func CheckDeployable(composeYAML, env string) error {
	if len(composeYAML) > MaxInput || len(env) > MaxInput {
		return fmt.Errorf("the file is larger than %d KiB", MaxInput>>10)
	}
	sem <- struct{}{}
	defer func() { <-sem }()
	res := validate(context.Background(), "stack", "", composeYAML, env, false)
	if len(res.Errors) == 0 {
		return nil
	}
	return errors.New(res.Errors[0].Text())
}

// validate is Validate without the size check and semaphore.
func validate(ctx context.Context, name, workDir, compose, env string, withLint bool) Result {
	res := Result{Errors: []Issue{}, Warnings: []Issue{}, Services: []string{}, Images: []string{}}
	vars, envIssues := parseEnvHome(env)
	for _, is := range envIssues {
		is.Code = CodeEnv
		res.Errors = append(res.Errors, is)
	}
	if vars == nil {
		vars = map[string]string{}
	}

	t, perr := parseTree(ctx, compose)
	if perr != nil {
		res.Errors = append(res.Errors, *perr)
		return res
	}
	if t.root() == nil {
		res.Errors = append(res.Errors, Issue{Line: 1, Column: 1, Message: "the top level of a compose file must be a mapping (services: …)"})
		return res
	}
	refs := fileRefs(t)
	if t.err != nil {
		res.Errors = append(res.Errors, Issue{Message: t.err.Error()})
		return res
	}
	if len(refs) > 0 {
		res.Errors = append(res.Errors, refs...)
		return res
	}
	if len(res.Errors) > 0 {
		return res
	}

	hostErrs, hostWarnings := runnerVariables(t, env, vars)
	project, err := load(ctx, name, workDir, compose, vars)
	if err != nil && len(hostErrs) > 0 {
		// A blank ${HOME} may be all that is wrong with it.
		res.Errors = append(res.Errors, hostErrs...)
		return res
	}
	if err != nil {
		res.Errors = append(res.Errors, loaderIssue(t, err)...)
		return res
	}
	// What compose-go actually loaded decides, whatever the text looked
	// like: the host's compose loads it the same way.
	if errs := refuseLoaded(t, project); len(errs) > 0 {
		res.Errors = append(res.Errors, errs...)
		return res
	}
	if hostErrs = append(hostErrs, homePaths(t, project, vars)...); len(hostErrs) > 0 {
		sortIssues(hostErrs)
		res.Errors = append(res.Errors, hostErrs...)
		return res
	}
	if withLint {
		res.Warnings = append(res.Warnings, hostWarnings...)
		res.Warnings = append(res.Warnings, missingVariables(t, vars)...)
		res.Warnings = append(res.Warnings, lint(t, project, name, workDir, absHome(vars))...)
		sortIssues(res.Warnings)
	}
	if t.err != nil {
		res.Errors = append(res.Errors, Issue{Message: t.err.Error()})
		return res
	}

	images := map[string]bool{}
	for _, s := range allServices(project) {
		res.Services = append(res.Services, s.Name)
		if s.Image != "" {
			images[s.Image] = true
		}
	}
	sort.Strings(res.Services)
	for im := range images {
		res.Images = append(res.Images, im)
	}
	sort.Strings(res.Images)
	return res
}

// CodeEnv marks an error in the .env file (its line is a line of .env).
const CodeEnv = "env"

// refusedLoads counts attempts by compose-go to load a file reference
// (tests assert it stays 0).
var refusedLoads atomic.Int64

// errFileRef: compose-go wanted to read a file on the server.
var errFileRef = errors.New("compose files may not refer to other compose files (include, extends.file)")

// refuseLoader is the first resource loader: it accepts every path and
// refuses to load it, so compose-go's local file loader is never reached.
type refuseLoader struct{}

func (refuseLoader) Accept(string) bool { return true }
func (refuseLoader) Load(context.Context, string) (string, error) {
	refusedLoads.Add(1)
	return "", errFileRef
}
func (refuseLoader) Dir(string) string { return "." }

// load runs compose-go on the text with the server-safe options.
func load(ctx context.Context, name, workDir, compose string, vars map[string]string) (*types.Project, error) {
	if workDir == "" {
		workDir = "/"
	}
	env := make(types.Mapping, len(vars))
	for k, v := range vars {
		env[k] = v
	}
	lookup := func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	details := types.ConfigDetails{
		WorkingDir:  workDir,
		ConfigFiles: []types.ConfigFile{{Filename: fileName, Content: []byte(compose)}},
		Environment: env,
	}
	return loader.LoadWithContext(ctx, details, func(o *loader.Options) {
		// include stays on: the refusing loader below turns any include
		// compose-go finds (however it is spelled) into an error.
		o.SkipResolveEnvironment = true
		o.SkipResolveLabels = true
		o.ResolvePaths = false
		o.ResourceLoaders = []loader.ResourceLoader{refuseLoader{}}
		if NameValid(name) {
			o.SetProjectName(name, true)
		} else {
			o.SetProjectName("stack", true)
		}
		if o.Interpolate != nil {
			o.Interpolate.LookupValue = lookup
			o.Interpolate.Substitute = func(s string, m template.Mapping) (string, error) {
				return template.SubstituteWithOptions(s, m, template.WithoutLogging)
			}
		}
	})
}

// NameValid mirrors compose's project name rule as used for stacks.
func NameValid(s string) bool {
	if s == "" || len(s) > 63 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case (r == '_' || r == '-') && i > 0:
		default:
			return false
		}
	}
	return true
}

// allServices returns the enabled and the profile-disabled services.
func allServices(p *types.Project) []types.ServiceConfig {
	var out []types.ServiceConfig
	for _, s := range p.Services {
		out = append(out, s)
	}
	for _, s := range p.DisabledServices {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b types.ServiceConfig) int {
		switch {
		case a.Name < b.Name:
			return -1
		case a.Name > b.Name:
			return 1
		}
		return 0
	})
	return out
}

// fileRefs finds what the server refuses before loading: references to
// other compose files that would make the loader read the server's disk
// (a top-level include, the file of any extends), and provider services
// (compose would run their type as a program on the host).
func fileRefs(t *tree) []Issue {
	var out []Issue
	top := t.root()
	if k, _ := t.get(top, "include"); k != nil {
		out = append(out, Issue{Line: k.Line, Column: k.Column, Code: "include",
			Message: "include is not supported: put every service of the stack in this one file"})
	}
	for _, section := range []string{"services", "jobs"} {
		_, sv := t.get(top, section)
		for _, p := range t.pairs(sv) {
			// compose runs a provider's type as a program: refused.
			if pk, _ := t.get(p.value, "provider"); pk != nil {
				out = append(out, Issue{Line: pk.Line, Column: pk.Column, Code: "provider",
					Message: fmt.Sprintf("%s.%s: provider services are not supported", section, p.key.Value)})
			}
			_, ext := t.get(p.value, "extends")
			if ext == nil || ext.Kind != yaml.MappingNode {
				continue
			}
			if fk, _ := t.get(ext, "file"); fk != nil {
				out = append(out, Issue{Line: fk.Line, Column: fk.Column, Code: "extends-file",
					Message: fmt.Sprintf("%s.%s: extends.file is not supported: extend a service of this file instead", section, p.key.Value)})
			}
		}
	}
	return out
}

// missingVariables warns once per variable used without a default that the
// .env does not set (it interpolates to an empty string).
func missingVariables(t *tree, vars map[string]string) []Issue {
	var out []Issue
	seen := map[string]bool{}
	var walk func(n *yaml.Node, depth int)
	walk = func(n *yaml.Node, depth int) {
		if n == nil || depth > 64 {
			return
		}
		switch n.Kind {
		case yaml.DocumentNode, yaml.SequenceNode, yaml.MappingNode:
			for _, c := range n.Content {
				walk(c, depth+1)
			}
		case yaml.ScalarNode:
			found := template.ExtractVariables(map[string]any{"v": n.Value}, template.DefaultPattern)
			names := make([]string, 0, len(found))
			for k := range found {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				v := found[k]
				if _, ok := vars[k]; ok || seen[k] || v.Required || v.DefaultValue != "" || k == "COMPOSE_PROJECT_NAME" ||
					slices.Contains(runnerVars, k) {
					continue
				}
				seen[k] = true
				out = append(out, Issue{Line: n.Line, Column: n.Column, Code: CodeMissingVar,
					Message: fmt.Sprintf("${%s} is not set in .env: it becomes an empty string", k)})
			}
		}
	}
	walk(t.doc, 0)
	return out
}

// refuseLoaded checks the project compose-go loaded: a provider service is
// refused even when the text hid the key from fileRefs (the host's compose
// would run it). The line comes from the text when it can be found.
func refuseLoaded(t *tree, p *types.Project) []Issue {
	var out []Issue
	for _, s := range allServices(p) {
		if s.Provider == nil {
			continue
		}
		line, col := t.locate("services", s.Name, "provider")
		if line == 0 {
			line, col = t.locate("services", s.Name)
		}
		out = append(out, Issue{Line: line, Column: col, Code: "provider",
			Message: fmt.Sprintf("services.%s: provider services are not supported", s.Name)})
	}
	return out
}

func sortIssues(is []Issue) {
	sort.SliceStable(is, func(i, j int) bool {
		if is[i].Line != is[j].Line {
			return is[i].Line < is[j].Line
		}
		return is[i].Column < is[j].Column
	})
}

// ServiceNames lists the services of a compose text cheaply (no
// validation, no interpolation); nil when it does not parse.
func ServiceNames(compose string) []string {
	if len(compose) > MaxInput {
		return nil
	}
	t, perr := parseTree(context.Background(), compose)
	if perr != nil {
		return nil
	}
	_, sv := t.get(t.root(), "services")
	var out []string
	for _, p := range t.pairs(sv) {
		out = append(out, p.key.Value)
	}
	sort.Strings(out)
	return out
}

func sortedKeys[M ~map[string]V, V any](m M) []string {
	return slices.Sorted(maps.Keys(m))
}
