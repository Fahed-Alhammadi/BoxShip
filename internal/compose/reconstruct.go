package compose

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// ReconstructHeader starts every reconstructed file.
const ReconstructHeader = "Reconstructed from running containers by BoxShip: review before deploying"

// Codes of reconstruction warnings.
const (
	CodeReconstructed = "reconstructed"
	CodeInlineEnv     = "inline-env"
	CodeScaled        = "scaled"
)

// ImageDefaults are the parts of an image's configuration a container
// inherits; Reconstruct leaves them out of the service.
type ImageDefaults struct {
	Env        []string
	Cmd        []string
	Entrypoint []string
}

// inspect is the part of the engine's container inspect JSON Reconstruct
// reads.
type inspect struct {
	ID      string
	Name    string
	Created string
	Config  struct {
		Image      string
		Cmd        []string
		Entrypoint []string
		Env        []string
		Labels     map[string]string
		User       string
		WorkingDir string
		Hostname   string
	}
	HostConfig struct {
		PortBindings  map[string][]struct{ HostIp, HostPort string }
		RestartPolicy struct{ Name string }
		Privileged    bool
		NetworkMode   string
	}
	Mounts []struct {
		Type        string
		Name        string
		Source      string
		Destination string
		RW          bool
	}
	NetworkSettings struct {
		Networks map[string]json.RawMessage
	}
}

var reAnonVolume = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Reconstruct rebuilds a compose file for project from its containers'
// inspect results (one service per com.docker.compose.service label). It
// is a starting point the user reviews: image, command and entrypoint
// (when they differ from the image's), environment (inline, minus the
// image's own values), ports, mounts, networks and named volumes of the
// project, restart policy and labels other than compose's. images maps an
// image reference (Config.Image) to its defaults; missing entries keep
// everything.
func Reconstruct(project string, cs []docker.ContainerDetails, images map[string]ImageDefaults) (compose, env string, warnings []Issue) {
	byService := map[string][]inspect{}
	var order []string
	for _, c := range cs {
		var in inspect
		if json.Unmarshal(c.Raw, &in) != nil {
			continue
		}
		svc := in.Config.Labels["com.docker.compose.service"]
		if svc == "" {
			svc = strings.TrimPrefix(in.Name, "/")
		}
		if _, ok := byService[svc]; !ok {
			order = append(order, svc)
		}
		byService[svc] = append(byService[svc], in)
	}
	sort.Strings(order)

	services := mapping()
	topVolumes := mapping()
	topNetworks := mapping()
	inlineEnv := false
	for _, name := range order {
		list := byService[name]
		sort.SliceStable(list, func(i, j int) bool { return list[i].Created < list[j].Created })
		if len(list) > 1 {
			warnings = append(warnings, Issue{Code: CodeScaled, Message: fmt.Sprintf(
				"%s: %d containers; the file describes the first one (set deploy.replicas if you scaled it)", name, len(list))})
		}
		in := list[0]
		svc := mapping()
		setScalar(svc, "image", in.Config.Image)
		def, known := images[in.Config.Image]
		if !known || !slices.Equal(def.Entrypoint, in.Config.Entrypoint) {
			if len(in.Config.Entrypoint) > 0 {
				setSeq(svc, "entrypoint", in.Config.Entrypoint)
			}
		}
		if !known || !slices.Equal(def.Cmd, in.Config.Cmd) {
			if len(in.Config.Cmd) > 0 {
				setSeq(svc, "command", in.Config.Cmd)
			}
		}
		if cn := strings.TrimPrefix(in.Name, "/"); cn != "" && !defaultContainerName(project, name, cn) {
			setScalar(svc, "container_name", cn)
		}
		if in.Config.User != "" {
			setScalar(svc, "user", in.Config.User)
		}
		if in.Config.WorkingDir != "" {
			setScalar(svc, "working_dir", in.Config.WorkingDir)
		}
		if envs := ownEnv(in.Config.Env, def.Env); len(envs) > 0 {
			m := mapping()
			for _, kv := range envs {
				k, v, _ := strings.Cut(kv, "=")
				setScalar(m, k, v)
			}
			add(svc, "environment", m)
			inlineEnv = true
		}
		if ports := portList(in.HostConfig.PortBindings); len(ports) > 0 {
			setSeq(svc, "ports", ports)
		}
		var vols, tmpfs []string
		for _, m := range in.Mounts {
			ro := ""
			if !m.RW {
				ro = ":ro"
			}
			switch m.Type {
			case "bind":
				vols = append(vols, m.Source+":"+m.Destination+ro)
			case "volume":
				switch {
				case reAnonVolume.MatchString(m.Name):
					vols = append(vols, m.Destination)
				case strings.HasPrefix(m.Name, project+"_"):
					key := strings.TrimPrefix(m.Name, project+"_")
					vols = append(vols, key+":"+m.Destination+ro)
					setNode(topVolumes, key, mapping())
				default:
					vols = append(vols, m.Name+":"+m.Destination+ro)
					ext := mapping()
					setScalar(ext, "external", "true")
					setNode(topVolumes, m.Name, ext)
				}
			case "tmpfs":
				tmpfs = append(tmpfs, m.Destination)
			}
		}
		if len(vols) > 0 {
			setSeq(svc, "volumes", vols)
		}
		if len(tmpfs) > 0 {
			setSeq(svc, "tmpfs", tmpfs)
		}
		nm := in.HostConfig.NetworkMode
		if nm == "host" || nm == "none" || strings.HasPrefix(nm, "container:") {
			setScalar(svc, "network_mode", nm)
		} else {
			var nets []string
			for n := range in.NetworkSettings.Networks {
				switch {
				case n == project+"_default":
				case strings.HasPrefix(n, project+"_"):
					key := strings.TrimPrefix(n, project+"_")
					nets = append(nets, key)
					setNode(topNetworks, key, mapping())
				default:
					nets = append(nets, n)
					ext := mapping()
					setScalar(ext, "external", "true")
					setNode(topNetworks, n, ext)
				}
			}
			if len(nets) > 0 {
				sort.Strings(nets)
				setSeq(svc, "networks", nets)
			}
		}
		if in.HostConfig.Privileged {
			setScalar(svc, "privileged", "true")
		}
		if rp := in.HostConfig.RestartPolicy.Name; rp != "" && rp != "no" {
			setScalar(svc, "restart", rp)
		}
		var labelKeys []string
		for k := range in.Config.Labels {
			if !strings.HasPrefix(k, "com.docker.compose.") {
				labelKeys = append(labelKeys, k)
			}
		}
		if len(labelKeys) > 0 {
			sort.Strings(labelKeys)
			m := mapping()
			for _, k := range labelKeys {
				setScalar(m, k, in.Config.Labels[k])
			}
			add(svc, "labels", m)
		}
		setNode(services, name, svc)
	}

	top := mapping()
	top.HeadComment = ReconstructHeader
	add(top, "services", services)
	if len(topNetworks.Content) > 0 {
		add(top, "networks", sortMapping(topNetworks))
	}
	if len(topVolumes.Content) > 0 {
		add(top, "volumes", sortMapping(topVolumes))
	}
	out, err := encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{top}})
	if err != nil {
		out = "# " + ReconstructHeader + "\nservices: {}\n"
	}
	warnings = append([]Issue{{Code: CodeReconstructed, Message: "The compose file could not be read, so it was rebuilt from the running containers. Check every service before deploying: some settings (health checks, depends_on, resource limits) are not recovered."}}, warnings...)
	if inlineEnv {
		warnings = append(warnings, Issue{Code: CodeInlineEnv, Message: "Environment variables are written inline: move passwords and other secrets to .env and refer to them as ${NAME}."})
	}
	return out, "", warnings
}

// defaultContainerName: the name compose gives (project-service-N, or the
// old project_service_N).
func defaultContainerName(project, service, name string) bool {
	for _, sep := range []string{"-", "_"} {
		prefix := project + sep + service + sep
		if rest, ok := strings.CutPrefix(name, prefix); ok && rest != "" && strings.Trim(rest, "0123456789") == "" {
			return true
		}
	}
	return false
}

// ownEnv returns the container's variables that the image does not set to
// the same value.
func ownEnv(env, image []string) []string {
	var out []string
	for _, kv := range env {
		if !slices.Contains(image, kv) {
			out = append(out, kv)
		}
	}
	sort.Strings(out)
	return out
}

func portList(b map[string][]struct{ HostIp, HostPort string }) []string {
	var out []string
	for port, binds := range b {
		cport, proto, _ := strings.Cut(port, "/")
		suffix := ""
		if proto != "" && proto != "tcp" {
			suffix = "/" + proto
		}
		for _, x := range binds {
			switch {
			case x.HostPort == "":
				out = append(out, cport+suffix)
			case x.HostIp != "" && x.HostIp != "0.0.0.0" && x.HostIp != "::":
				out = append(out, x.HostIp+":"+x.HostPort+":"+cport+suffix)
			default:
				out = append(out, x.HostPort+":"+cport+suffix)
			}
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// Node builders (keys in insertion order).

func mapping() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }

// scalar is a string value as written by a user: "$" is doubled so compose
// does not interpolate what the container already received literally.
func scalar(v string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Value: strings.ReplaceAll(v, "$", "$$")}
	// Strings that YAML would read as something else are quoted.
	switch v {
	case "true", "false":
		n.Tag = "!!bool"
	default:
		n.Tag = "!!str"
	}
	return n
}

func add(m *yaml.Node, key string, v *yaml.Node) {
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
}

func setNode(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	add(m, key, v)
}

func setScalar(m *yaml.Node, key, v string) { add(m, key, scalar(v)) }

func setSeq(m *yaml.Node, key string, items []string) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, it := range items {
		seq.Content = append(seq.Content, scalar(it))
	}
	add(m, key, seq)
}

func sortMapping(m *yaml.Node) *yaml.Node {
	type kv struct{ k, v *yaml.Node }
	var items []kv
	for i := 0; i+1 < len(m.Content); i += 2 {
		items = append(items, kv{m.Content[i], m.Content[i+1]})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].k.Value < items[j].k.Value })
	out := mapping()
	for _, it := range items {
		out.Content = append(out.Content, it.k, it.v)
	}
	return out
}
