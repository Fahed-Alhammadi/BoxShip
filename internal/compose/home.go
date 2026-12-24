package compose

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"go.yaml.in/yaml/v4"
)

// Compose takes "~" from the HOME of its own process, and its process
// environment wins over the stack's .env. On the host that environment
// belongs to BoxShip, not to the stack: a home folder that is not in .env
// does not exist, and one that .env sets must be what compose sees
// (stacks/cli.go passes EnvHome on). Without this check "~/config" would be
// some folder the user never named, and the container would start with
// empty data.

// Codes of errors and warnings about the environment compose runs in.
const (
	CodeHome       = "home"        // "~" or ${HOME} without HOME in .env
	CodeRunnerPath = "runner-path" // ${DOCKER_CONFIG}: a new folder on every run
	CodeRunnerVar  = "runner-variable"
)

// homeMoved tells people with a stack from before this check where its data
// went (BoxShip up to 1.21 used a new folder in /tmp for every deploy).
const homeMoved = "If this stack was deployed before, its files are in a temporary folder under /tmp on the host " +
	"(the container's mounts show which one): copy them to the new path first"

// runnerVars always have BoxShip's own value on the host, whatever .env says.
var runnerVars = []string{"PATH", "DOCKER_HOST"}

// EnvHome is the home folder a stack's .env sets with HOME, or "" when it
// sets none that is an absolute path.
func EnvHome(env string) string {
	vars, _ := ParseEnv(env)
	return absHome(vars)
}

func absHome(vars map[string]string) string {
	if h := vars["HOME"]; path.IsAbs(h) && !strings.ContainsRune(h, 0) {
		return h
	}
	return ""
}

// parseEnvHome is ParseEnv as compose does it on the host: when .env sets
// HOME, compose's process has it too, so every line of .env sees it.
func parseEnvHome(env string) (map[string]string, []Issue) {
	vars, issues := ParseEnv(env)
	if home := absHome(vars); home != "" {
		if v, err := parseEnvWith(env, "HOME", home); err == nil {
			return v, issues
		}
	}
	return vars, issues
}

// parseEnvWith parses .env with one variable set in the environment.
func parseEnvWith(env, name, value string) (map[string]string, error) {
	return dotenv.UnmarshalWithLookup(env, func(k string) (string, bool) { return value, k == name })
}

// homePath reports whether compose expands p to a home folder ("~" or
// "~/…"; "~user" is not looked up).
func homePath(p string) bool { return p == "~" || strings.HasPrefix(p, "~/") }

// expandHome is p with a leading "~" replaced by home, when there is one.
func expandHome(p, home string) string {
	if home != "" && homePath(p) {
		return path.Join(home, p[1:])
	}
	return p
}

// marker stands for a variable's value while looking for its uses; it
// cannot occur in a compose file (YAML has no NUL).
const marker = "\x00"

// variableUses calls f for the first value of the compose file whose text
// depends on the variable name, directly, in a default that applies, or
// through a line of .env. got is the value with marker in place of the
// variable, unset the value when the variable is not set.
func variableUses(t *tree, name, env string, vars map[string]string, f func(n *yaml.Node, got, unset string) (stop bool)) {
	marked, err := parseEnvWith(env, name, marker)
	if err != nil {
		return // reported as an .env error
	}
	marked[name] = marker
	subst := func(s string, m map[string]string) (string, bool) {
		out, err := template.SubstituteWithOptions(s, func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}, template.WithoutLogging)
		return out, err == nil
	}
	var walk func(n *yaml.Node, depth int) bool
	walk = func(n *yaml.Node, depth int) bool {
		if n == nil || depth > 512 {
			return false
		}
		switch n.Kind {
		case yaml.DocumentNode, yaml.SequenceNode:
			for _, c := range n.Content {
				if walk(c, depth+1) {
					return true
				}
			}
		case yaml.MappingNode:
			// Compose never interpolates keys.
			for i := 1; i < len(n.Content); i += 2 {
				if walk(n.Content[i], depth+1) {
					return true
				}
			}
		case yaml.ScalarNode:
			if !strings.Contains(n.Value, "$") {
				return false
			}
			got, ok := subst(n.Value, marked)
			if !ok || !strings.Contains(got, marker) {
				return false
			}
			unset, ok := subst(n.Value, vars)
			return ok && f(n, got, unset)
		}
		return false
	}
	walk(t.doc, 0)
}

// runnerVariables checks the variables whose value on the host would come
// from BoxShip's environment instead of the stack's .env. It must run
// before compose-go loads the file: a blank HOME can make it unreadable.
func runnerVariables(t *tree, env string, vars map[string]string) (errs, warnings []Issue) {
	if vars["HOME"] == "" {
		variableUses(t, "HOME", env, vars, func(n *yaml.Node, got, unset string) bool {
			if strings.ReplaceAll(got, marker, "") != unset {
				return false // a default applies: ${HOME:-/srv}
			}
			errs = append(errs, Issue{Line: n.Line, Column: n.Column, Code: CodeHome,
				Message: "${HOME} is not set in .env: write the full path on the host instead, for example /home/you, or add the line " +
					"HOME=/home/you to .env (for the HOME inside the container write $${HOME}). " + homeMoved})
			return true
		})
	}
	variableUses(t, "DOCKER_CONFIG", env, vars, func(n *yaml.Node, _, _ string) bool {
		errs = append(errs, Issue{Line: n.Line, Column: n.Column, Code: CodeRunnerPath,
			Message: "${DOCKER_CONFIG} is a temporary folder of BoxShip that changes with every deploy: write the full path on the host instead, for example /home/you/.docker"})
		return true
	})
	for _, name := range runnerVars {
		variableUses(t, name, env, vars, func(n *yaml.Node, _, _ string) bool {
			warnings = append(warnings, Issue{Line: n.Line, Column: n.Column, Code: CodeRunnerVar,
				Message: fmt.Sprintf("${%s} is BoxShip's own value here, also when .env sets it: write the value itself, or use another variable name", name)})
			return true
		})
	}
	return errs, warnings
}

// UsesHome reports whether what compose makes of the files depends on the
// HOME of its process: a "~" path, or ${HOME} (also with a default).
// Agents up to 1.21 run compose with a temporary HOME of their own.
func UsesHome(composeYAML, env string) bool {
	if len(composeYAML) > MaxInput || len(env) > MaxInput {
		return false // refused anyway
	}
	sem <- struct{}{}
	defer func() { <-sem }()
	ctx := context.Background()
	t, perr := parseTree(ctx, composeYAML)
	if perr != nil {
		return false
	}
	vars, _ := parseEnvHome(env)
	uses := false
	variableUses(t, "HOME", env, vars, func(*yaml.Node, string, string) bool {
		uses = true
		return true
	})
	if uses {
		return true
	}
	p, err := load(ctx, "stack", "", composeYAML, vars)
	if err != nil {
		return false
	}
	eachHostPath(p, func(v string, _ ...string) { uses = uses || homePath(v) })
	return uses
}

// homePaths refuses the host paths of the loaded project that start with
// "~" when there is no home folder to put there.
func homePaths(t *tree, p *types.Project, vars map[string]string) []Issue {
	if absHome(vars) != "" {
		return nil
	}
	var out []Issue
	fix := "write the full path on the host instead, for example /home/you%s, or add the line HOME=/home/you to .env. " + homeMoved
	if h := vars["HOME"]; h != "" {
		fix = "HOME in .env must be an absolute path such as /home/you, or write the full path here, for example /home/you%s. " + homeMoved
	}
	eachHostPath(p, func(v string, at ...string) {
		if !homePath(v) {
			return
		}
		line, col := t.locate(at...)
		out = append(out, Issue{Line: line, Column: col, Code: CodeHome,
			Message: fmt.Sprintf("%s: %s: BoxShip does not know which home folder ~ means: ", strings.Join(at[:2], "."), v) + fmt.Sprintf(fix, v[1:])})
	})
	return out
}

// eachHostPath calls check for every path of the project in which compose
// expands "~", with its place in the file.
func eachHostPath(p *types.Project, check func(v string, at ...string)) {
	files := func(at []string, envFiles []types.EnvFile, labelFiles []string, volumes []types.ServiceVolumeConfig) {
		in := func(rest ...string) []string { return append(at[:len(at):len(at)], rest...) }
		for i, v := range volumes {
			if v.Type == types.VolumeTypeBind {
				check(v.Source, in("volumes", strconv.Itoa(i))...)
			}
		}
		for i, f := range envFiles {
			check(f.Path, in("env_file", strconv.Itoa(i))...)
		}
		for i, f := range labelFiles {
			check(f, in("label_file", strconv.Itoa(i))...)
		}
	}
	for _, s := range allServices(p) {
		at := []string{"services", s.Name}
		files(at, s.EnvFiles, s.LabelFiles, s.Volumes)
		for i, h := range s.PreStart {
			files([]string{"services", s.Name, "pre_start", strconv.Itoa(i)}, h.EnvFiles, h.LabelFiles, h.Volumes)
		}
		homeBuild(s.Build, at, check)
	}
	for _, jobs := range []types.Jobs{p.Jobs, p.DisabledJobs} {
		for _, k := range sortedKeys(jobs) {
			j := jobs[k]
			at := []string{"jobs", k}
			files(at, j.EnvFiles, j.LabelFiles, j.Volumes)
			homeBuild(j.Build, at, check)
		}
	}
	for _, k := range sortedKeys(p.Configs) {
		check(p.Configs[k].File, "configs", k, "file")
	}
	for _, k := range sortedKeys(p.Secrets) {
		check(p.Secrets[k].File, "secrets", k, "file")
	}
	for _, k := range sortedKeys(p.Volumes) {
		if o := p.Volumes[k].DriverOpts; o["o"] == "bind" {
			check(o["device"], "volumes", k, "driver_opts", "device")
		}
	}
}

func homeBuild(b *types.BuildConfig, at []string, check func(v string, at ...string)) {
	if b == nil {
		return
	}
	in := func(rest ...string) []string { return append(at[:len(at):len(at)], rest...) }
	check(b.Context, in("build", "context")...)
	for _, k := range sortedKeys(b.AdditionalContexts) {
		check(b.AdditionalContexts[k], in("build", "additional_contexts", k)...)
	}
	for _, k := range b.SSH {
		check(k.Path, in("build", "ssh")...)
	}
}
