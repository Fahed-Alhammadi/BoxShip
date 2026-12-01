package docker

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// ContainerSpec is the part of a container's configuration the create/edit
// form models. Everything else (log config, healthcheck, DNS, extra hosts,
// ulimits, sysctls, extra networks, device requests that are not GPU
// requests…) is carried over from the base request by Apply. GPU requests
// (HostConfig.DeviceRequests) are modelled by GPU (Milestone 5, see
// spec_gpu.go).
type ContainerSpec struct {
	Image      string            `json:"image"`
	Name       string            `json:"name"`
	Cmd        []string          `json:"cmd"`
	Entrypoint []string          `json:"entrypoint"`
	WorkingDir string            `json:"workingDir"`
	User       string            `json:"user"`
	Hostname   string            `json:"hostname"`
	TTY        bool              `json:"tty"`
	OpenStdin  bool              `json:"openStdin"`
	Env        []string          `json:"env"`
	Labels     map[string]string `json:"labels"`
	Ports      []PortBinding     `json:"ports"`
	Mounts     []MountSpec       `json:"mounts"`
	// Network is "bridge", "host", "none", a network name or
	// "container:<name>". Empty means the engine default (bridge).
	Network string `json:"network"`
	// Aliases and IPv4 apply to Network; only user-defined networks have them.
	Aliases    []string     `json:"aliases"`
	IPv4       string       `json:"ipv4"`
	Restart    RestartSpec  `json:"restart"`
	Resources  ResourceSpec `json:"resources"`
	CapAdd     []string     `json:"capAdd"`
	CapDrop    []string     `json:"capDrop"`
	Privileged bool         `json:"privileged"`
	Devices    []DeviceSpec `json:"devices"`
	// GPU is the container's NVIDIA GPU request; nil = none.
	GPU *GPUSpec `json:"gpu,omitempty"`
}

// GPUSpec is the GPU request of the form (HostConfig.DeviceRequests with the
// NVIDIA driver). Mode is one of validate.GPUMode*: "" (none), "all",
// "count" (Count GPUs), "devices" (DeviceIDs: indexes, GPU-… UUIDs or MIG-…
// IDs) or "custom" (requests set outside BoxShip that the form cannot
// show; Apply keeps them exactly as they are).
type GPUSpec struct {
	Mode         string   `json:"mode"`
	Count        int      `json:"count,omitempty"`
	DeviceIDs    []string `json:"deviceIds,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// PortBinding publishes a container port on the host.
type PortBinding struct {
	HostIP        string `json:"hostIp"`        // "" = all interfaces
	HostPort      uint16 `json:"hostPort"`      // 0 = a random free port
	ContainerPort uint16 `json:"containerPort"` // 1-65535
	Protocol      string `json:"protocol"`      // tcp (default), udp, sctp
}

// Mount types the form models.
const (
	MountBind   = "bind"
	MountVolume = "volume"
	MountTmpfs  = "tmpfs"
)

// MountSpec is one bind mount, volume or tmpfs.
type MountSpec struct {
	Type           string `json:"type"`   // bind, volume or tmpfs
	Source         string `json:"source"` // host path (bind), volume name ("" = new anonymous volume), "" (tmpfs)
	Target         string `json:"target"`
	ReadOnly       bool   `json:"readOnly"`
	TmpfsSizeBytes int64  `json:"tmpfsSizeBytes"` // tmpfs only; 0 = engine default
}

// RestartSpec is the restart policy.
type RestartSpec struct {
	Name       string `json:"name"`       // no (default), always, unless-stopped, on-failure
	MaxRetries int    `json:"maxRetries"` // on-failure only; 0 = unlimited
}

// ResourceSpec holds the resource limits; 0 means "no limit" everywhere.
type ResourceSpec struct {
	MemoryBytes            int64 `json:"memoryBytes"`
	MemoryReservationBytes int64 `json:"memoryReservationBytes"`
	NanoCPUs               int64 `json:"nanoCpus"`
	CPUShares              int64 `json:"cpuShares"`
	PidsLimit              int64 `json:"pidsLimit"`
}

// DeviceSpec maps a host device into the container.
type DeviceSpec struct {
	HostPath      string `json:"hostPath"`
	ContainerPath string `json:"containerPath"` // "" = same as HostPath
	Perms         string `json:"perms"`         // subset of "rwm"; "" = rwm
}

// FieldError is a validation failure of one spec field; Field is the JSON
// path ("ports[1].hostPort").
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"error"`
}

func (e FieldError) Error() string { return e.Field + ": " + e.Message }

// Spec limits (the JSON body cap of 256 KiB bounds the rest).
const (
	maxArgs       = 1000
	maxArgBytes   = 32 << 10
	maxListItems  = 1000
	maxAliases    = 32
	maxHostname   = 253
	maxPathLength = 4096
)

var reHostname = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// composeLabelPrefix marks labels Compose uses to recognise its containers.
// Apply always keeps them from the base, so an edit never detaches a
// container from its Compose project.
const composeLabelPrefix = "com.docker.compose."

// IsImageID reports whether s names an image by ID ("sha256:<hex>" or a
// bare 64-hex ID) rather than by reference. Such images are never pulled.
func IsImageID(s string) bool {
	return validate.ImageID(s) && (strings.HasPrefix(s, "sha256:") || len(s) == 64)
}

// Validate checks every field against the plan's input rules and returns
// all failures (nil when the spec is valid).
func (s ContainerSpec) Validate() []FieldError {
	var errs []FieldError
	add := func(field, format string, a ...any) {
		errs = append(errs, FieldError{Field: field, Message: fmt.Sprintf(format, a...)})
	}

	if s.Image == "" {
		add("image", "image is required")
	} else if !IsImageID(s.Image) {
		if _, err := validate.ImageRef(s.Image); err != nil {
			add("image", "%s", err.Error())
		}
	}
	if s.Name != "" && !validate.ContainerName(s.Name) {
		add("name", "name must start with a letter or digit and contain only letters, digits, _ . - (at most 128)")
	}
	checkArgs := func(field string, args []string) {
		if len(args) > maxArgs {
			add(field, "at most %d arguments", maxArgs)
			return
		}
		for i, a := range args {
			if len(a) > maxArgBytes || strings.IndexByte(a, 0) >= 0 {
				add(fmt.Sprintf("%s[%d]", field, i), "argument must be at most %d KiB without NUL", maxArgBytes>>10)
			}
		}
	}
	checkArgs("cmd", s.Cmd)
	checkArgs("entrypoint", s.Entrypoint)
	if s.WorkingDir != "" && !validate.AbsPath(s.WorkingDir) {
		add("workingDir", "working directory must be an absolute, clean path")
	}
	if s.User != "" && !validate.ExecUser(s.User) {
		add("user", "user must be a name or ID, optionally with :group")
	}
	if s.Hostname != "" && (len(s.Hostname) > maxHostname || !reHostname.MatchString(s.Hostname)) {
		add("hostname", "invalid hostname")
	}
	if i, err := validate.EnvList(s.Env); err != nil {
		if i < 0 {
			add("env", "%s", err.Error())
		} else {
			add(fmt.Sprintf("env[%d]", i), "%s", err.Error())
		}
	}
	if _, err := validate.Labels(s.Labels); err != nil {
		add("labels", "label %s", strings.TrimPrefix(err.Error(), "invalid "))
	}

	if len(s.Ports) > maxListItems {
		add("ports", "at most %d ports", maxListItems)
	}
	type portKey struct {
		ip    string
		port  uint16
		proto string
	}
	seenPorts := map[portKey]int{}
	for i, p := range s.Ports {
		f := fmt.Sprintf("ports[%d]", i)
		if !validate.Port(int(p.ContainerPort)) {
			add(f+".containerPort", "container port must be 1-65535")
		}
		if !validate.HostIP(p.HostIP) {
			add(f+".hostIp", "invalid host IP")
		}
		proto := cmp.Or(p.Protocol, "tcp")
		if !validate.Protocol(proto) {
			add(f+".protocol", "protocol must be tcp, udp or sctp")
		}
		if p.HostPort != 0 {
			k := portKey{p.HostIP, p.HostPort, proto}
			if j, dup := seenPorts[k]; dup {
				add(f+".hostPort", "host port %d/%s is already used by ports[%d]", p.HostPort, proto, j)
			} else {
				seenPorts[k] = i
			}
		}
	}

	if len(s.Mounts) > maxListItems {
		add("mounts", "at most %d mounts", maxListItems)
	}
	targets := map[string]int{}
	for i, m := range s.Mounts {
		f := fmt.Sprintf("mounts[%d]", i)
		if len(m.Target) > maxPathLength || !validate.AbsPath(m.Target) {
			add(f+".target", "target must be an absolute, clean path")
		} else if strings.Contains(m.Target, ":") {
			add(f+".target", "path must not contain ':'")
		} else if j, dup := targets[m.Target]; dup {
			add(f+".target", "target is already used by mounts[%d]", j)
		} else {
			targets[m.Target] = i
		}
		switch m.Type {
		case MountBind:
			if len(m.Source) > maxPathLength || !validate.AbsPath(m.Source) {
				add(f+".source", "host path must be an absolute, clean path")
			} else if strings.Contains(m.Source, ":") {
				add(f+".source", "path must not contain ':'")
			}
		case MountVolume:
			if m.Source != "" && !validate.VolumeName(m.Source) {
				add(f+".source", "invalid volume name")
			}
		case MountTmpfs:
			if m.Source != "" {
				add(f+".source", "tmpfs has no source")
			}
			if m.ReadOnly {
				add(f+".readOnly", "tmpfs cannot be read-only")
			}
		default:
			add(f+".type", "type must be bind, volume or tmpfs")
		}
		if m.TmpfsSizeBytes < 0 {
			add(f+".tmpfsSizeBytes", "size must not be negative")
		} else if m.TmpfsSizeBytes > 0 && m.Type != MountTmpfs {
			add(f+".tmpfsSizeBytes", "size applies to tmpfs only")
		}
	}

	mode := s.Network
	userNet := true
	switch {
	case mode == "" || mode == "bridge" || mode == "default" || mode == "host" || mode == "none":
		userNet = false
	case strings.HasPrefix(mode, "container:"):
		userNet = false
		if !validate.ContainerRef(strings.TrimPrefix(mode, "container:")) {
			add("network", "invalid container in network mode")
		}
		// The engine refuses these with another container's network.
		if len(s.Ports) > 0 {
			add("ports", "ports cannot be published with another container's network")
		}
		if s.Hostname != "" {
			add("hostname", "the hostname comes from the other container with its network")
		}
	default:
		if !validate.NetworkRef(mode) {
			add("network", "invalid network name")
		}
	}
	if len(s.Aliases) > 0 && !userNet {
		add("aliases", "aliases need a user-defined network")
	} else if len(s.Aliases) > maxAliases {
		add("aliases", "at most %d aliases", maxAliases)
	} else {
		for i, a := range s.Aliases {
			if !validate.NetworkRef(a) {
				add(fmt.Sprintf("aliases[%d]", i), "alias must start with a letter or digit and contain only letters, digits, _ . -")
			}
		}
	}
	if s.IPv4 != "" {
		if !userNet {
			add("ipv4", "a fixed IP needs a user-defined network")
		} else if a, err := validate.Addr(s.IPv4); err != nil || !a.Is4() {
			add("ipv4", "invalid IPv4 address")
		}
	}

	switch s.Restart.Name {
	case "", "no", "always", "unless-stopped":
		if s.Restart.MaxRetries != 0 {
			add("restart.maxRetries", "retries apply to on-failure only")
		}
	case "on-failure":
		if s.Restart.MaxRetries < 0 {
			add("restart.maxRetries", "retries must not be negative")
		}
	default:
		add("restart.name", "policy must be no, always, unless-stopped or on-failure")
	}

	r := s.Resources
	for _, v := range []struct {
		field string
		n     int64
	}{
		{"resources.memoryBytes", r.MemoryBytes},
		{"resources.memoryReservationBytes", r.MemoryReservationBytes},
		{"resources.nanoCpus", r.NanoCPUs},
		{"resources.cpuShares", r.CPUShares},
		{"resources.pidsLimit", r.PidsLimit},
	} {
		if v.n < 0 {
			add(v.field, "must not be negative")
		}
	}
	if r.MemoryBytes > 0 && r.MemoryReservationBytes > r.MemoryBytes {
		add("resources.memoryReservationBytes", "reservation must not exceed the memory limit")
	}

	checkCaps := func(field string, caps []string) {
		if len(caps) > maxListItems {
			add(field, "too many capabilities")
			return
		}
		for i, c := range caps {
			if !validate.Capability(c) {
				add(fmt.Sprintf("%s[%d]", field, i), "unknown capability %q", c)
			}
		}
	}
	checkCaps("capAdd", s.CapAdd)
	checkCaps("capDrop", s.CapDrop)

	if len(s.Devices) > maxListItems {
		add("devices", "at most %d devices", maxListItems)
	}
	for i, d := range s.Devices {
		f := fmt.Sprintf("devices[%d]", i)
		if !validate.DevicePath(d.HostPath) {
			add(f+".hostPath", "host path must be under /dev/")
		}
		if d.ContainerPath != "" && !validate.AbsPath(d.ContainerPath) {
			add(f+".containerPath", "container path must be an absolute, clean path")
		}
		if d.Perms != "" && !validate.DevicePerms(d.Perms) {
			add(f+".perms", "permissions must be a combination of r, w and m")
		}
	}
	errs = append(errs, validateGPU(s.GPU)...)
	return errs
}

// ValidateFor is Validate plus the checks that depend on the request the
// spec is applied to (base: the container being edited, or an empty request
// on create). A "custom" GPU request is accepted only when base has GPU
// requests the form cannot model.
func (s ContainerSpec) ValidateFor(base CreateRequest) []FieldError {
	errs := s.Validate()
	return append(errs, validateGPUFor(s.GPU, base)...)
}

// Apply returns base with every field the form models replaced by s.
// Everything else in base is kept: log config, healthcheck, DNS, extra
// hosts, ulimits, sysctls, security options, other network endpoints,
// Compose labels, options of mounts that keep their target. base is not
// modified.
func (s ContainerSpec) Apply(base CreateRequest) CreateRequest {
	req := CloneRequest(base)
	if req.Config == nil {
		req.Config = &container.Config{}
	}
	if req.Host == nil {
		req.Host = &container.HostConfig{}
	}
	cfg, host := req.Config, req.Host
	req.Name = strings.TrimPrefix(s.Name, "/")

	cfg.Image = s.Image
	cfg.Cmd = nilIfEmpty(s.Cmd)
	cfg.Entrypoint = nilIfEmpty(s.Entrypoint)
	cfg.WorkingDir = s.WorkingDir
	cfg.User = s.User
	cfg.Hostname = s.Hostname
	cfg.Tty = s.TTY
	cfg.OpenStdin = s.OpenStdin
	if !s.OpenStdin {
		cfg.AttachStdin, cfg.StdinOnce = false, false
	}
	cfg.Env = nilIfEmpty(s.Env)

	labels := map[string]string{}
	for k, v := range base.labels() {
		if strings.HasPrefix(k, composeLabelPrefix) {
			labels[k] = v
		}
	}
	maps.Copy(labels, s.Labels)
	cfg.Labels = labels
	if len(labels) == 0 {
		cfg.Labels = nil
	}

	applyPorts(s.Ports, cfg, host)
	applyMounts(s.Mounts, host)
	applyNetwork(s, base, &req)

	host.RestartPolicy = container.RestartPolicy{Name: container.RestartPolicyMode(cmp.Or(s.Restart.Name, "no"))}
	if s.Restart.Name == "on-failure" {
		host.RestartPolicy.MaximumRetryCount = s.Restart.MaxRetries
	}

	if strings.HasPrefix(string(host.NetworkMode), "container:") {
		// The engine refuses published or exposed ports with another
		// container's network (inspect lists the image's EXPOSE too).
		host.PortBindings = nil
		host.PublishAllPorts = false
		cfg.ExposedPorts = nil
	}

	r := s.Resources
	if oldMem, oldSwap := host.Memory, host.MemorySwap; r.MemoryBytes != oldMem && oldSwap != -1 {
		switch {
		case r.MemoryBytes == 0:
			host.MemorySwap = 0 // the engine refuses swap without a memory limit
		case oldSwap == oldMem && oldMem > 0:
			host.MemorySwap = r.MemoryBytes // "no swap" stays "no swap"
		case oldSwap >= r.MemoryBytes:
			// still valid: keep it
		default:
			host.MemorySwap = 0 // too small for the new limit: engine default
		}
	}
	host.Memory = r.MemoryBytes
	host.MemoryReservation = r.MemoryReservationBytes
	host.NanoCPUs = r.NanoCPUs
	if r.NanoCPUs > 0 {
		// The engine refuses NanoCPUs together with a CFS period/quota.
		host.CPUPeriod, host.CPUQuota = 0, 0
	}
	host.CPUShares = r.CPUShares
	switch {
	case r.PidsLimit > 0:
		host.PidsLimit = &r.PidsLimit
	case host.PidsLimit != nil && *host.PidsLimit <= 0:
		// An explicit "unlimited" (-1 or 0) stays as it was.
	default:
		host.PidsLimit = nil
	}

	host.CapAdd = nilIfEmpty(s.CapAdd)
	host.CapDrop = nilIfEmpty(s.CapDrop)
	host.Privileged = s.Privileged
	host.Devices = nil
	for _, d := range s.Devices {
		host.Devices = append(host.Devices, container.DeviceMapping{
			PathOnHost: d.HostPath, PathInContainer: cmp.Or(d.ContainerPath, d.HostPath),
			CgroupPermissions: cmp.Or(d.Perms, "rwm"),
		})
	}
	applyGPU(s.GPU, base, host)
	return req
}

func (r CreateRequest) labels() map[string]string {
	if r.Config == nil {
		return nil
	}
	return r.Config.Labels
}

// singleHostPort reports whether a binding's host port is one the form
// models: empty (random) or a single port number, not a range "8000-8010".
func singleHostPort(hostPort string) bool {
	if hostPort == "" {
		return true
	}
	_, err := strconv.ParseUint(hostPort, 10, 16)
	return err == nil
}

// applyPorts replaces the modelled port bindings. Bindings the form cannot
// show (host port ranges) are kept.
func applyPorts(ports []PortBinding, cfg *container.Config, host *container.HostConfig) {
	kept := network.PortMap{}
	for p, bindings := range host.PortBindings {
		for _, b := range bindings {
			if !singleHostPort(b.HostPort) {
				kept[p] = append(kept[p], b)
			}
		}
	}
	host.PortBindings = nil
	if len(kept) > 0 {
		host.PortBindings = kept
	}
	for _, p := range ports {
		port, ok := network.PortFrom(p.ContainerPort, network.IPProtocol(cmp.Or(p.Protocol, "tcp")))
		if !ok {
			continue // Validate rejects these
		}
		b := network.PortBinding{}
		if p.HostIP != "" {
			b.HostIP, _ = netip.ParseAddr(p.HostIP)
		}
		if p.HostPort != 0 {
			b.HostPort = strconv.Itoa(int(p.HostPort))
		}
		if host.PortBindings == nil {
			host.PortBindings = network.PortMap{}
		}
		host.PortBindings[port] = append(host.PortBindings[port], b)
		if cfg.ExposedPorts == nil {
			cfg.ExposedPorts = network.PortSet{}
		}
		cfg.ExposedPorts[port] = struct{}{}
	}
}

// bindEntry is a parsed HostConfig.Binds entry "src:dst[:opts]".
type bindEntry struct {
	src, dst string
	opts     []string
}

// parseBind parses a Linux bind string. ok is false for forms the form
// does not model (missing source, relative target).
func parseBind(s string) (bindEntry, bool) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || !strings.HasPrefix(parts[1], "/") {
		return bindEntry{}, false
	}
	b := bindEntry{src: parts[0], dst: parts[1]}
	if len(parts) == 3 && parts[2] != "" {
		b.opts = strings.Split(parts[2], ",")
	}
	return b, true
}

func (b bindEntry) readOnly() bool { return slices.Contains(b.opts, "ro") }

// withMode returns the bind string for source src with ro/rw replaced and
// every other option (z, Z, propagation, nocopy…) kept. An existing mode
// is replaced where it stands, so an explicit "rw" (compose writes one)
// survives a recreate unchanged; without one, "ro" is appended.
func (b bindEntry) withMode(src string, ro bool) string {
	mode := "rw"
	if ro {
		mode = "ro"
	}
	opts := make([]string, 0, len(b.opts)+1)
	placed := false
	for _, o := range b.opts {
		if o != "ro" && o != "rw" {
			opts = append(opts, o)
		} else if !placed {
			opts = append(opts, mode)
			placed = true
		}
	}
	if !placed && ro {
		opts = append(opts, "ro")
	}
	if len(opts) == 0 {
		return src + ":" + b.dst
	}
	return src + ":" + b.dst + ":" + strings.Join(opts, ",")
}

func modelledMountType(t mount.Type) bool {
	return t == mount.TypeBind || t == mount.TypeVolume || t == mount.TypeTmpfs
}

// applyMounts replaces the modelled mounts. A spec mount whose target and
// type match a base entry keeps that entry's options; base entries the
// form cannot show (unparseable binds, image/npipe/cluster mounts) are kept
// unless a spec mount now uses their target.
func applyMounts(specs []MountSpec, host *container.HostConfig) {
	baseBinds := map[string]bindEntry{}
	var keepBinds []string
	for _, s := range host.Binds {
		if b, ok := parseBind(s); ok {
			baseBinds[b.dst] = b
		} else {
			keepBinds = append(keepBinds, s)
		}
	}
	baseMounts := map[string]mount.Mount{}
	var keepMounts []mount.Mount
	for _, m := range host.Mounts {
		if modelledMountType(m.Type) {
			baseMounts[m.Target] = m
		} else {
			keepMounts = append(keepMounts, m)
		}
	}

	targets := map[string]bool{}
	var binds []string
	var mounts []mount.Mount
	for _, s := range specs {
		targets[s.Target] = true
		if b, ok := baseBinds[s.Target]; ok && s.Source != "" && (s.Type == MountBind || s.Type == MountVolume) {
			if _, isMount := baseMounts[s.Target]; !isMount {
				binds = append(binds, b.withMode(s.Source, s.ReadOnly))
				continue
			}
		}
		m, ok := baseMounts[s.Target]
		if !ok || string(m.Type) != s.Type {
			if s.Type == MountBind {
				// New binds use the -v form: the engine creates a missing
				// host folder, like `docker run -v`.
				binds = append(binds, bindEntry{dst: s.Target}.withMode(s.Source, s.ReadOnly))
				continue
			}
			m = mount.Mount{}
		}
		m.Type = mount.Type(s.Type)
		m.Source = s.Source
		m.Target = s.Target
		m.ReadOnly = s.ReadOnly
		if s.Type == MountTmpfs {
			if m.TmpfsOptions == nil {
				m.TmpfsOptions = &mount.TmpfsOptions{}
			}
			m.TmpfsOptions.SizeBytes = s.TmpfsSizeBytes
		}
		mounts = append(mounts, m)
	}
	for _, s := range keepBinds {
		if b := strings.Split(s, ":"); len(b) < 2 || !targets[b[1]] {
			binds = append(binds, s)
		}
	}
	for _, m := range keepMounts {
		if !targets[m.Target] {
			mounts = append(mounts, m)
		}
	}
	host.Binds = binds
	host.Mounts = mounts
}

// primaryNetwork is the endpoint key of a network mode: "default" and ""
// mean "bridge".
func primaryNetwork(mode container.NetworkMode) string {
	if mode == "" || mode == "default" {
		return "bridge"
	}
	return string(mode)
}

func hasEndpoint(mode string) bool { return !strings.HasPrefix(mode, "container:") }

func applyNetwork(s ContainerSpec, base CreateRequest, req *CreateRequest) {
	oldMode := ""
	if base.Host != nil {
		oldMode = primaryNetwork(base.Host.NetworkMode)
	}
	newMode := primaryNetwork(container.NetworkMode(s.Network))
	if s.Network == "" {
		req.Host.NetworkMode = ""
	} else {
		req.Host.NetworkMode = container.NetworkMode(s.Network)
	}

	endpoints := map[string]*network.EndpointSettings{}
	if req.Networking != nil {
		for k, ep := range req.Networking.EndpointsConfig {
			// Leaving the old primary network means leaving it; host and
			// none cannot be combined with other networks.
			if k == oldMode && k != newMode {
				continue
			}
			if newMode == "host" || newMode == "none" || !hasEndpoint(newMode) {
				if k != newMode {
					continue
				}
			}
			endpoints[k] = ep
		}
	}
	if hasEndpoint(newMode) {
		ep := endpoints[newMode]
		if ep == nil {
			ep = &network.EndpointSettings{}
		}
		ep.Aliases = nilIfEmpty(s.Aliases)
		var ip netip.Addr
		if s.IPv4 != "" {
			ip, _ = netip.ParseAddr(s.IPv4)
		}
		if ip.IsValid() || ep.IPAMConfig != nil {
			if ep.IPAMConfig == nil {
				ep.IPAMConfig = &network.EndpointIPAMConfig{}
			}
			ep.IPAMConfig.IPv4Address = ip
			if !ep.IPAMConfig.IPv4Address.IsValid() && !ep.IPAMConfig.IPv6Address.IsValid() && len(ep.IPAMConfig.LinkLocalIPs) == 0 {
				ep.IPAMConfig = nil
			}
		}
		endpoints[newMode] = ep
	}
	if len(endpoints) == 0 {
		req.Networking = nil
		return
	}
	req.Networking = &network.NetworkingConfig{EndpointsConfig: endpoints}
}

// SpecOf returns the form model of a create request (the inverse of Apply
// for every modelled field). Entries the form cannot show are left out;
// Apply keeps them.
func SpecOf(req CreateRequest) ContainerSpec {
	s := ContainerSpec{Name: strings.TrimPrefix(req.Name, "/")}
	if c := req.Config; c != nil {
		s.Image = c.Image
		s.Cmd = nilIfEmpty(slices.Clone(c.Cmd))
		s.Entrypoint = nilIfEmpty(slices.Clone(c.Entrypoint))
		s.WorkingDir = c.WorkingDir
		s.User = c.User
		s.Hostname = c.Hostname
		s.TTY = c.Tty
		s.OpenStdin = c.OpenStdin
		s.Env = nilIfEmpty(slices.Clone(c.Env))
		if len(c.Labels) > 0 {
			s.Labels = maps.Clone(c.Labels)
		}
	}
	h := req.Host
	if h == nil {
		h = &container.HostConfig{}
	}

	for p, bindings := range h.PortBindings {
		for _, b := range bindings {
			pb := PortBinding{ContainerPort: p.Num(), Protocol: string(p.Proto())}
			if b.HostIP.IsValid() {
				pb.HostIP = b.HostIP.String()
			}
			if b.HostPort != "" {
				n, err := strconv.ParseUint(b.HostPort, 10, 16)
				if err != nil {
					continue // a host port range: not modelled
				}
				pb.HostPort = uint16(n)
			}
			s.Ports = append(s.Ports, pb)
		}
	}
	slices.SortFunc(s.Ports, func(a, b PortBinding) int {
		return cmp.Or(cmp.Compare(a.ContainerPort, b.ContainerPort), cmp.Compare(a.Protocol, b.Protocol),
			cmp.Compare(a.HostIP, b.HostIP), cmp.Compare(a.HostPort, b.HostPort))
	})

	for _, raw := range h.Binds {
		b, ok := parseBind(raw)
		if !ok {
			continue
		}
		t := MountVolume
		if strings.HasPrefix(b.src, "/") {
			t = MountBind
		}
		s.Mounts = append(s.Mounts, MountSpec{Type: t, Source: b.src, Target: b.dst, ReadOnly: b.readOnly()})
	}
	for _, m := range h.Mounts {
		if !modelledMountType(m.Type) {
			continue
		}
		ms := MountSpec{Type: string(m.Type), Source: m.Source, Target: m.Target, ReadOnly: m.ReadOnly}
		if m.Type == mount.TypeTmpfs {
			ms.Source = ""
			if m.TmpfsOptions != nil {
				ms.TmpfsSizeBytes = m.TmpfsOptions.SizeBytes
			}
		}
		s.Mounts = append(s.Mounts, ms)
	}

	s.Network = primaryNetwork(h.NetworkMode)
	if req.Networking != nil {
		if ep := req.Networking.EndpointsConfig[s.Network]; ep != nil {
			s.Aliases = nilIfEmpty(slices.Clone(ep.Aliases))
			if ep.IPAMConfig != nil && ep.IPAMConfig.IPv4Address.IsValid() {
				s.IPv4 = ep.IPAMConfig.IPv4Address.String()
			}
		}
	}

	s.Restart = RestartSpec{Name: cmp.Or(string(h.RestartPolicy.Name), "no")}
	if s.Restart.Name == "on-failure" {
		s.Restart.MaxRetries = h.RestartPolicy.MaximumRetryCount
	}
	s.Resources = ResourceSpec{
		MemoryBytes: h.Memory, MemoryReservationBytes: h.MemoryReservation,
		NanoCPUs: h.NanoCPUs, CPUShares: h.CPUShares,
	}
	if h.PidsLimit != nil && *h.PidsLimit > 0 {
		s.Resources.PidsLimit = *h.PidsLimit
	}
	s.CapAdd = nilIfEmpty(slices.Clone(h.CapAdd))
	s.CapDrop = nilIfEmpty(slices.Clone(h.CapDrop))
	s.Privileged = h.Privileged
	for _, d := range h.Devices {
		s.Devices = append(s.Devices, DeviceSpec{HostPath: d.PathOnHost, ContainerPath: d.PathInContainer, Perms: d.CgroupPermissions})
	}
	s.GPU = gpuOf(h)
	return s
}

// CloneRequest deep-copies a create request.
func CloneRequest(req CreateRequest) CreateRequest {
	out := CreateRequest{Name: req.Name}
	if req.Config != nil {
		out.Config = new(container.Config)
		copyJSON(req.Config, out.Config)
	}
	if req.Host != nil {
		out.Host = new(container.HostConfig)
		copyJSON(req.Host, out.Host)
	}
	if req.Networking != nil {
		out.Networking = new(network.NetworkingConfig)
		copyJSON(req.Networking, out.Networking)
	}
	return out
}

// copyJSON copies src into dst through JSON. The engine types it is used on
// always marshal, so a failure is a programming error.
func copyJSON(src, dst any) {
	b, err := json.Marshal(src)
	if err == nil {
		err = json.Unmarshal(b, dst)
	}
	if err != nil {
		panic("docker: copy create request: " + err.Error())
	}
}

func nilIfEmpty[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	return s
}
