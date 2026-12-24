package compose

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"go.yaml.in/yaml/v4"
)

// Lint codes of warnings. Warnings never block: anyone with access to a
// host may already do all of this with the container form.
const (
	CodePrivileged    = "privileged"
	CodeHostNamespace = "host-namespace" // network_mode, pid or ipc: host
	CodeCapAdd        = "cap-add"
	CodeDevices       = "devices"
	CodeHostMount     = "host-mount"
	CodeSensitive     = "sensitive-mount" // /, /etc, the Docker socket, BoxShip's folders
	CodeContainerName = "container-name"
	CodeProjectName   = "project-name"
	CodeSwarmOnly     = "swarm-only"
	CodeBuildOutside  = "build-outside" // build context or additional contexts outside the stack's folder
	CodeFileOutside   = "file-outside"  // secrets/configs file outside the stack's folder
	CodeMissingVar    = "missing-variable"
)

// sensitivePaths are host paths whose mount gives a container control of
// the host or of BoxShip.
var sensitivePaths = []string{"/etc", "/var/run/docker.sock", "/run/docker.sock", "/opt/boxship", "/var/lib/docker", "/proc", "/sys", "/root", "/boot"}

// swarmOnlyDeploy are deploy keys that only Swarm uses (docker compose
// ignores them).
var swarmOnlyDeploy = []string{"placement", "update_config", "rollback_config", "endpoint_mode"}

// lint: home is the HOME of .env ("" = none), which "~" stands for.
func lint(t *tree, p *types.Project, name, workDir, home string) []Issue {
	var out []Issue
	add := func(code, msg string, at ...string) {
		line, col := t.locate(at...)
		out = append(out, Issue{Line: line, Column: col, Code: code, Message: msg})
	}
	top := t.root()
	if k, v := t.get(top, "name"); k != nil && v != nil && v.Kind == yaml.ScalarNode && v.Value != name && name != "" {
		out = append(out, Issue{Line: k.Line, Column: k.Column, Code: CodeProjectName,
			Message: fmt.Sprintf("name %q is ignored: the stack always runs as project %q", v.Value, name)})
	}

	for _, s := range allServices(p) {
		at := func(rest ...string) []string { return append([]string{"services", s.Name}, rest...) }
		sv := s.Name
		if s.Privileged {
			add(CodePrivileged, sv+": privileged gives the container full control of the host", at("privileged")...)
		}
		for key, val := range map[string]string{"network_mode": s.NetworkMode, "pid": s.Pid, "ipc": s.Ipc} {
			if val == "host" {
				add(CodeHostNamespace, fmt.Sprintf("%s: %s: host shares the host's namespace with the container", sv, key), at(key)...)
			}
		}
		if len(s.CapAdd) > 0 {
			add(CodeCapAdd, fmt.Sprintf("%s: cap_add gives extra kernel capabilities (%s)", sv, strings.Join(s.CapAdd, ", ")), at("cap_add")...)
		}
		if len(s.Devices) > 0 {
			add(CodeDevices, sv+": devices gives the container direct access to host devices", at("devices")...)
		}
		for i, v := range s.Volumes {
			src := expandHome(v.Source, home)
			if v.Type != types.VolumeTypeBind || !path.IsAbs(src) {
				continue
			}
			src = path.Clean(src)
			if workDir != "" && (src == workDir || strings.HasPrefix(src, workDir+"/")) {
				continue
			}
			if sensitive(src) {
				add(CodeSensitive, fmt.Sprintf("%s: mounts %s from the host: the container can take over the host or BoxShip", sv, src), at("volumes", strconv.Itoa(i))...)
			} else {
				add(CodeHostMount, fmt.Sprintf("%s: mounts the host folder %s", sv, src), at("volumes", strconv.Itoa(i))...)
			}
		}
		if s.ContainerName != "" {
			add(CodeContainerName, fmt.Sprintf("%s: container_name %q must be unique on the host and prevents scaling", sv, s.ContainerName), at("container_name")...)
		}
		if s.Build != nil && s.Build.Context != "" && !remoteContext(s.Build.Context) {
			c := expandHome(s.Build.Context, home)
			outside := false
			if path.IsAbs(c) {
				cc := path.Clean(c)
				outside = workDir == "" || (cc != workDir && !strings.HasPrefix(cc, workDir+"/"))
			} else {
				cc := path.Clean(c)
				outside = cc == ".." || strings.HasPrefix(cc, "../")
			}
			if outside {
				add(CodeBuildOutside, fmt.Sprintf("%s: the build context %s is outside the stack's folder: the build can read files of the host running BoxShip", sv, c), at("build")...)
			}
		}
		if s.Build != nil && len(s.Build.AdditionalContexts) > 0 {
			names := make([]string, 0, len(s.Build.AdditionalContexts))
			for k := range s.Build.AdditionalContexts {
				names = append(names, k)
			}
			sort.Strings(names)
			add(CodeBuildOutside, fmt.Sprintf("%s: build.additional_contexts (%s) let the build read other folders of the host running BoxShip", sv, strings.Join(names, ", ")),
				at("build", "additional_contexts")...)
		}
	}

	// File-based secrets and configs outside the stack's folder: compose
	// reads them where BoxShip runs.
	fileObjects := []struct {
		section string
		files   map[string]string
	}{{"secrets", map[string]string{}}, {"configs", map[string]string{}}}
	for k, v := range p.Secrets {
		fileObjects[0].files[k] = v.File
	}
	for k, v := range p.Configs {
		fileObjects[1].files[k] = v.File
	}
	for _, fo := range fileObjects {
		keys := make([]string, 0, len(fo.files))
		for k := range fo.files {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			f := expandHome(fo.files[k], home)
			if f == "" || !outsideDir(f, workDir) {
				continue
			}
			add(CodeFileOutside, fmt.Sprintf("%s.%s: the file %s is outside the stack's folder: it is read on the host running BoxShip", fo.section, k, f),
				fo.section, k, "file")
		}
	}

	// Swarm-only deploy keys, from the text (compose-go keeps them).
	_, services := t.get(top, "services")
	for _, sp := range t.pairs(services) {
		_, dep := t.get(sp.value, "deploy")
		var keys []string
		for _, dp := range t.pairs(dep) {
			k := dp.key.Value
			for _, so := range swarmOnlyDeploy {
				if k == so {
					keys = append(keys, k)
				}
			}
			if v := resolve(dp.value); k == "mode" && v != nil && v.Kind == yaml.ScalarNode && strings.HasPrefix(v.Value, "global") {
				keys = append(keys, "mode: global")
			}
		}
		if len(keys) > 0 {
			sort.Strings(keys)
			add(CodeSwarmOnly, fmt.Sprintf("%s: deploy %s only applies to Swarm and is ignored", sp.key.Value, strings.Join(keys, ", ")),
				"services", sp.key.Value, "deploy")
		}
	}
	return out
}

// outsideDir: an absolute path not under workDir, or a relative one that
// leaves the project folder.
func outsideDir(p, workDir string) bool {
	c := path.Clean(p)
	if path.IsAbs(c) {
		return workDir == "" || (c != workDir && !strings.HasPrefix(c, workDir+"/"))
	}
	return c == ".." || strings.HasPrefix(c, "../")
}

func sensitive(p string) bool {
	if p == "/" {
		return true
	}
	for _, s := range sensitivePaths {
		if p == s || strings.HasPrefix(p, s+"/") {
			return true
		}
	}
	return false
}

// remoteContext: a build context compose fetches itself (Git or URL).
func remoteContext(c string) bool {
	return strings.Contains(c, "://") || strings.HasPrefix(c, "git@") || strings.HasPrefix(c, "github.com/")
}
