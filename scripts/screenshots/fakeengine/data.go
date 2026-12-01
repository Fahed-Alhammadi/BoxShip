package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	MiB = 1 << 20
	GiB = 1 << 30
	TiB = 1 << 40
	day = 24 * time.Hour
)

// imgSpec describes one image of a profile.
type imgSpec struct {
	Ref        string
	MB         int64
	Ago        time.Duration
	Labels     map[string]string
	Env        []string
	Cmd        []string
	Entrypoint []string
	WorkDir    string
	User       string
	Exposed    []string
	Volumes    []string
	Update     bool   // the registry has a newer image under this tag
	StackOnly  string // pulled by a stack deploy
	Base       string // base OS line for the history
}

// ctrSpec describes one container of a profile.
type ctrSpec struct {
	Name, Image      string
	Project, Service string
	Dir              string // compose working dir ("" = /srv/compose/<project>)
	Ports            []string
	Mounts           []string // "v:name:/dest", "b:/src:/dest[:ro]"
	Nets             []string
	NetMode          string
	Env              []string
	Cmd              []string
	Health           string
	Up               time.Duration
	State            string
	ExitCode         int
	Load             Load
	Log              string
	GPU              bool
	StackOnly        string
	Restart          string
	Privileged       bool
	Labels           map[string]string
	CapAdd           []string
}

func ago(d time.Duration) time.Time { return start.Add(-d) }

var start = time.Now()

// build turns specs into engine state.
func build(p *Profile, imgs []imgSpec, ctrs []ctrSpec, extraNets []Net, extraVols []Vol, stacksDir string, selfCtr string, sockDest string) *Engine {
	e := &Engine{P: p, t0: start, stacksDir: stacksDir, sockDest: sockDest, execs: map[string]*execState{}, subs: map[chan Event]bool{}}
	p.Distribution = map[string]string{}
	p.Registry = map[string]*Img{}
	for _, s := range imgs {
		img := makeImg(s, "img:", "digest:")
		e.imgs = append(e.imgs, img)
		repo := repoOf(s.Ref)
		if s.Update {
			nd := "sha256:" + hexID("new:"+s.Ref)
			ni := makeImg(s, "newimg:", "new:")
			ni.Created = start.Add(-36 * time.Hour)
			ni.Tags = nil
			if s.Labels != nil && s.Labels["org.opencontainers.image.title"] == "BoxShip" {
				ni.Labels = copyMap(s.Labels)
				ni.Labels["org.opencontainers.image.version"] = *flagNewVersion
			}
			p.Distribution[normRef(s.Ref)] = nd
			p.Registry[nd] = ni
			_ = repo
		} else if len(img.Digests) > 0 {
			p.Distribution[normRef(s.Ref)] = strings.SplitN(img.Digests[0], "@", 2)[1]
		}
	}
	// A dangling image left by an earlier pull.
	e.imgs = append(e.imgs, &Img{ID: "sha256:" + hexID("dangling:"+p.Name), Size: 187 * MiB, Created: ago(41 * day),
		Platform: "linux/amd64", Labels: map[string]string{}, Cmd: []string{"/bin/sh"},
		History: []Hist{{CreatedBy: "/bin/sh -c #(nop) ADD file:5d673d25da3a14ce1f6cf66e4c7fd4f4b85a3759a9d93efb3fd9ff852b5b56e4 in / ", Size: 187 * MiB, Ago: 41 * day}}})

	subnet := 18
	netByName := map[string]*Net{}
	addNet := func(n Net) *Net {
		if x, ok := netByName[n.Name]; ok {
			return x
		}
		if n.ID == "" {
			n.ID = hexID("net:" + p.Name + n.Name)
		}
		if n.Scope == "" {
			n.Scope = "local"
		}
		if n.Driver == "" {
			n.Driver = "bridge"
		}
		if n.Subnet == "" && n.Driver == "bridge" {
			n.Subnet = fmt.Sprintf("172.%d.0.0/16", subnet)
			n.Gateway = fmt.Sprintf("172.%d.0.1", subnet)
			subnet++
		}
		if n.Created.IsZero() {
			n.Created = ago(60 * day)
		}
		if n.Options == nil {
			n.Options = map[string]string{}
		}
		if n.Labels == nil {
			n.Labels = map[string]string{}
		}
		nn := n
		e.nets = append(e.nets, &nn)
		netByName[n.Name] = &nn
		return &nn
	}
	addNet(Net{Name: "bridge", Subnet: "172.17.0.0/16", Gateway: "172.17.0.1", Created: ago(120 * day),
		Options: map[string]string{"com.docker.network.bridge.default_bridge": "true", "com.docker.network.bridge.enable_icc": "true",
			"com.docker.network.bridge.enable_ip_masquerade": "true", "com.docker.network.bridge.host_binding_ipv4": "0.0.0.0",
			"com.docker.network.bridge.name": "docker0", "com.docker.network.driver.mtu": "1500"}})
	addNet(Net{Name: "host", Driver: "host", Created: ago(120 * day)})
	addNet(Net{Name: "none", Driver: "null", Created: ago(120 * day)})
	for _, n := range extraNets {
		addNet(n)
	}
	volByName := map[string]*Vol{}
	for _, v := range extraVols {
		vv := v
		if vv.Driver == "" {
			vv.Driver = "local"
		}
		if vv.Labels == nil {
			vv.Labels = map[string]string{}
		}
		e.vols = append(e.vols, &vv)
		volByName[vv.Name] = &vv
	}
	ipNext := map[string]int{}
	for _, s := range ctrs {
		var img *Img
		for _, i := range e.imgs {
			for _, t := range i.Tags {
				if normRef(t) == normRef(s.Image) {
					img = i
				}
			}
		}
		c := &Ctr{Name: s.Name, ID: hexID("ctr:" + p.Name + s.Name), State: s.State, Health: s.Health, Load: s.Load, LogKind: s.Log,
			StackOnly: s.StackOnly, Networks: map[string]*Endpoint{}, ExitCode: s.ExitCode}
		if s.Name == selfCtr {
			p.SelfID = c.ID
		}
		if c.State == "" {
			c.State = "running"
		}
		c.Created = ago(s.Up + 3*time.Minute)
		c.StartedAt = ago(s.Up)
		if c.State == "exited" {
			c.Created = ago(s.Up + 9*day)
			c.StartedAt = ago(s.Up + 2*time.Minute)
			c.FinishedAt = ago(s.Up)
		}
		labels := map[string]string{}
		if img != nil {
			for k, v := range img.Labels {
				labels[k] = v
			}
		}
		for k, v := range s.Labels {
			labels[k] = v
		}
		if s.Project != "" {
			dir := s.Dir
			if dir == "" {
				dir = "/srv/compose/" + s.Project
			}
			if s.StackOnly != "" && stacksDir != "" {
				dir = filepath.Join(stacksDir, s.Project)
			}
			svc := s.Service
			if svc == "" {
				svc = s.Name
			}
			labels["com.docker.compose.project"] = s.Project
			labels["com.docker.compose.service"] = svc
			labels["com.docker.compose.project.working_dir"] = dir
			if s.StackOnly != "" {
				labels["com.docker.compose.project.config_files"] = "-"
			} else {
				labels["com.docker.compose.project.config_files"] = dir + "/compose.yaml"
			}
			labels["com.docker.compose.container-number"] = "1"
			labels["com.docker.compose.oneoff"] = "False"
			labels["com.docker.compose.version"] = "2.40.3"
			labels["com.docker.compose.image"] = "sha256:" + strings.TrimPrefix(img.ID, "sha256:")
			labels["com.docker.compose.config-hash"] = hexID("hash:" + s.Name)
			labels["com.docker.compose.depends_on"] = ""
		}
		env := []string{}
		if img != nil {
			env = append(env, img.Env...)
		}
		for _, x := range s.Env {
			env = append(env, strings.ReplaceAll(x, "@stacks", stacksDir))
		}
		cmd := s.Cmd
		if cmd == nil && img != nil {
			cmd = img.Cmd
		}
		var entry []string
		if img != nil {
			entry = img.Entrypoint
		}
		exposed := map[string]any{}
		if img != nil {
			for _, x := range img.Exposed {
				exposed[x] = map[string]any{}
			}
		}
		bindings := map[string]any{}
		for _, ps := range s.Ports {
			pub, priv, proto := parsePort(ps)
			key := fmt.Sprintf("%d/%s", priv, proto)
			exposed[key] = map[string]any{}
			if pub != 0 {
				bindings[key] = []map[string]string{{"HostIp": "", "HostPort": strconv.Itoa(int(pub))}}
			}
		}
		cfg := map[string]any{
			"Hostname": c.ID[:12], "Domainname": "", "User": "", "AttachStdin": false, "AttachStdout": true, "AttachStderr": true,
			"ExposedPorts": exposed, "Tty": false, "OpenStdin": false, "StdinOnce": false, "Env": env, "Cmd": nilIfEmpty(cmd),
			"Image": s.Image, "Volumes": nil, "WorkingDir": "", "Entrypoint": nilIfEmpty(entry), "OnBuild": nil, "Labels": labels,
			"StopSignal": "SIGTERM",
		}
		if img != nil {
			cfg["WorkingDir"] = img.WorkDir
			cfg["User"] = img.User
		}
		if s.Health != "" {
			cfg["Healthcheck"] = map[string]any{"Test": []string{"CMD-SHELL", healthCmd(s.Name)}, "Interval": 30e9, "Timeout": 10e9, "Retries": 3, "StartPeriod": 20e9}
		}
		restart := s.Restart
		if restart == "" {
			restart = "unless-stopped"
		}
		netMode := s.NetMode
		nets := s.Nets
		if netMode == "" {
			if len(nets) == 0 {
				if s.Project != "" {
					nets = []string{s.Project + "_default"}
				} else {
					nets = []string{"bridge"}
				}
			}
			netMode = nets[0]
			if netMode == "bridge" {
				netMode = "bridge"
			}
		}
		binds := []string{}
		for _, m := range s.Mounts {
			parts := strings.Split(m, ":")
			switch parts[0] {
			case "v":
				name := parts[1]
				if v, ok := volByName[name]; !ok {
					vv := &Vol{Name: name, Driver: "local", Created: c.Created, Labels: map[string]string{}, Size: 512 * MiB, StackOnly: s.StackOnly}
					if s.Project != "" && !strings.HasPrefix(name, strings.Repeat("0", 0)) {
						vv.Labels = map[string]string{"com.docker.compose.project": s.Project, "com.docker.compose.volume": strings.TrimPrefix(name, s.Project+"_"), "com.docker.compose.version": "2.40.3"}
					}
					e.vols = append(e.vols, vv)
					volByName[name] = vv
				} else {
					_ = v
				}
				c.Mounts = append(c.Mounts, Mount{Type: "volume", Name: name, Source: "/var/lib/docker/volumes/" + name + "/_data", Dest: parts[2], RW: true})
				binds = append(binds, name+":"+parts[2])
			case "b":
				if parts[1] == "@stacks" {
					parts[1], parts[2] = stacksDir, stacksDir
				}
				dest := parts[2]
				if dest == "@sock" {
					dest = sockDest
				}
				rw := len(parts) < 4 || parts[3] != "ro"
				c.Mounts = append(c.Mounts, Mount{Type: "bind", Source: parts[1], Dest: dest, RW: rw})
				b := parts[1] + ":" + dest
				if !rw {
					b += ":ro"
				}
				binds = append(binds, b)
			}
		}
		hc := map[string]any{
			"Binds": binds, "ContainerIDFile": "", "LogConfig": map[string]any{"Type": "json-file", "Config": map[string]string{}},
			"NetworkMode": netMode, "PortBindings": bindings, "RestartPolicy": map[string]any{"Name": restart, "MaximumRetryCount": 0},
			"AutoRemove": false, "VolumeDriver": "", "VolumesFrom": nil, "ConsoleSize": []int{0, 0}, "CapAdd": nilIfEmpty(s.CapAdd), "CapDrop": nil,
			"CgroupnsMode": "private", "Dns": []string{}, "DnsOptions": []string{}, "DnsSearch": []string{}, "ExtraHosts": []string{},
			"GroupAdd": nil, "IpcMode": "private", "Cgroup": "", "Links": nil, "OomScoreAdj": 0, "PidMode": "", "Privileged": s.Privileged,
			"PublishAllPorts": false, "ReadonlyRootfs": false, "SecurityOpt": nil, "UTSMode": "", "UsernsMode": "", "ShmSize": 67108864,
			"Runtime": "runc", "Isolation": "", "CpuShares": 0, "Memory": int64(s.Load.MemLimit), "NanoCpus": 0, "CgroupParent": "",
			"BlkioWeight": 0, "CpusetCpus": "", "CpusetMems": "", "Devices": []any{}, "DeviceCgroupRules": nil, "DeviceRequests": nil,
			"MemoryReservation": 0, "MemorySwap": 0, "MemorySwappiness": nil, "OomKillDisable": nil, "PidsLimit": nil, "Ulimits": nil,
			"MaskedPaths":   []string{"/proc/asound", "/proc/acpi", "/proc/kcore", "/proc/keys", "/proc/latency_stats", "/proc/timer_list", "/proc/timer_stats", "/proc/sched_debug", "/proc/scsi", "/sys/firmware", "/sys/devices/virtual/powercap"},
			"ReadonlyPaths": []string{"/proc/bus", "/proc/fs", "/proc/irq", "/proc/sys", "/proc/sysrq-trigger"},
		}
		if s.GPU {
			hc["DeviceRequests"] = []map[string]any{{"Driver": "nvidia", "Count": 0, "DeviceIDs": []string{"0"},
				"Capabilities": [][]string{{"gpu", "compute", "utility"}}, "Options": map[string]string{}}}
		}
		c.Config, c.HostConfig = cfg, hc
		if netMode != "host" && netMode != "none" {
			for _, nn := range nets {
				n := netByName[nn]
				if n == nil {
					lbl := map[string]string{}
					if s.Project != "" && nn == s.Project+"_default" {
						lbl = map[string]string{"com.docker.compose.network": "default", "com.docker.compose.project": s.Project, "com.docker.compose.version": "2.40.3"}
					}
					n = addNet(Net{Name: nn, Labels: lbl, Created: c.Created, StackOnly: s.StackOnly})
				}
				ipNext[nn]++
				base := strings.TrimSuffix(n.Subnet, ".0.0/16")
				aliases := []string{c.Name}
				if s.Service != "" {
					aliases = append(aliases, s.Service)
				}
				c.Networks[nn] = &Endpoint{IP: fmt.Sprintf("%s.0.%d", base, ipNext[nn]+1), MAC: macOf(c.ID + nn), Aliases: aliases}
			}
		} else {
			c.Networks[netMode] = &Endpoint{Aliases: nil}
		}
		if c.State != "running" {
			for _, ep := range c.Networks {
				ep.IP = ""
			}
		}
		e.ctrs = append(e.ctrs, c)
	}
	sort.SliceStable(e.vols, func(i, j int) bool { return e.vols[i].Name < e.vols[j].Name })
	e.history()
	return e
}

func nilIfEmpty(s []string) any {
	if len(s) == 0 {
		return nil
	}
	return s
}

func copyMap(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func macOf(seed string) string {
	h := hexID("mac:" + seed)
	return fmt.Sprintf("02:42:%s:%s:%s:%s", h[0:2], h[2:4], h[4:6], h[6:8])
}

func parsePort(s string) (pub, priv uint16, proto string) {
	proto = "tcp"
	if i := strings.Index(s, "/"); i >= 0 {
		proto, s = s[i+1:], s[:i]
	}
	parts := strings.Split(s, ":")
	n := func(x string) uint16 { v, _ := strconv.Atoi(x); return uint16(v) }
	if len(parts) == 2 {
		return n(parts[0]), n(parts[1]), proto
	}
	return 0, n(parts[0]), proto
}

func repoOf(ref string) string {
	if i := strings.Index(ref, "@"); i >= 0 {
		return ref[:i]
	}
	slash := strings.LastIndex(ref, "/")
	if i := strings.LastIndex(ref, ":"); i > slash {
		return ref[:i]
	}
	return ref
}

// fullRepo is the repo as Docker writes it in RepoDigests (no docker.io/).
func fullRepo(ref string) string {
	r := repoOf(ref)
	r = strings.TrimPrefix(r, "docker.io/")
	return r
}

func makeImg(s imgSpec, idSeed, digestSeed string) *Img {
	img := &Img{ID: "sha256:" + hexID(idSeed+s.Ref), Tags: []string{s.Ref}, Size: s.MB * MiB, Created: ago(s.Ago + time.Duration(phase(s.Ref)*13000)*time.Second),
		Labels: s.Labels, Env: s.Env, Cmd: s.Cmd, Entrypoint: s.Entrypoint, WorkDir: s.WorkDir, User: s.User,
		Exposed: s.Exposed, Volumes: s.Volumes, StackOnly: s.StackOnly, Platform: "linux/amd64"}
	if img.Labels == nil {
		img.Labels = map[string]string{}
	}
	if len(img.Env) == 0 {
		img.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
	}
	img.Digests = []string{fullRepo(s.Ref) + "@sha256:" + hexID(digestSeed+s.Ref)}
	base := s.Base
	if base == "" {
		base = "ADD alpine-minirootfs-3.20.3-x86_64.tar.gz / # buildkit"
	}
	rest := s.MB*MiB - 8*MiB
	img.History = []Hist{
		{CreatedBy: base, Size: 8 * MiB, Ago: s.Ago + 40*day},
		{CreatedBy: `CMD ["/bin/sh"]`, Ago: s.Ago + 40*day},
		{CreatedBy: "RUN /bin/sh -c apk add --no-cache ca-certificates tzdata curl # buildkit", Size: rest / 5, Ago: s.Ago},
		{CreatedBy: "COPY /app /app # buildkit", Size: rest - rest/5 - rest/10, Ago: s.Ago},
		{CreatedBy: "RUN /bin/sh -c chmod +x /app/entrypoint.sh # buildkit", Size: rest / 10, Ago: s.Ago},
	}
	for _, x := range s.Exposed {
		img.History = append(img.History, Hist{CreatedBy: "EXPOSE map[" + x + ":{}]", Ago: s.Ago})
	}
	if len(s.Entrypoint) > 0 {
		img.History = append(img.History, Hist{CreatedBy: "ENTRYPOINT " + jsonArr(s.Entrypoint), Ago: s.Ago})
	}
	if len(s.Cmd) > 0 {
		img.History = append(img.History, Hist{CreatedBy: "CMD " + jsonArr(s.Cmd), Ago: s.Ago})
	}
	return img
}

func jsonArr(s []string) string {
	q := make([]string, len(s))
	for i, x := range s {
		q[i] = strconv.Quote(x)
	}
	return "[" + strings.Join(q, " ") + "]"
}

func healthCmd(name string) string {
	switch {
	case strings.Contains(name, "db"):
		return "pg_isready -U postgres"
	case name == "boxship" || name == "boxship-agent":
		return "boxship healthcheck"
	}
	return "curl -fsS http://localhost/ || exit 1"
}

// ---------------------------------------------------------------- profiles

var boxshipLabels = func() map[string]string {
	return map[string]string{
		"org.opencontainers.image.title":       "BoxShip",
		"org.opencontainers.image.source":      "https://github.com/Fahed-Alhammadi/BoxShip",
		"org.opencontainers.image.version":     *flagVersion,
		"org.opencontainers.image.description": "Self-hosted Docker manager",
		"org.opencontainers.image.licenses":    "MIT",
	}
}

func atlas(stacksDir, sockDest string) *Engine {
	p := &Profile{Name: "atlas", EngineID: "7d2c9a41-5f0e-4b8a-a3c6-91e2d4b7f008", Version: "29.1.2", API: "1.52",
		OS: "Ubuntu 24.04.1 LTS", Kernel: "6.8.0-49-generic", Arch: "x86_64", NCPU: 8, MemTotal: 33_355_018_240,
		Runtimes: []string{"io.containerd.runc.v2", "nvidia", "runc"}, CDI: []string{"nvidia.com/gpu=0", "nvidia.com/gpu=all"},
		GPUs:      []GPU{{Model: "NVIDIA GeForce RTX 3060", UUID: "GPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b", Bus: "0000:01:00.0"}},
		DiskTotal: 1_979_120_929_996, DiskUsed: 756_000_000_000,
		HostCPU: 12.5, HostMemUsed: 14 * GiB, SwapTotal: 4 * GiB, SwapUsed: 1229 * MiB, NetRx: 3.5 * MiB, NetTx: 1.2 * MiB, Load1: 1.05}
	imgs := []imgSpec{
		{Ref: "ghcr.io/fahed-alhammadi/boxship:latest", MB: 96, Ago: 3 * day, Labels: boxshipLabels(), Update: true,
			Entrypoint: []string{"/usr/local/bin/entrypoint.sh"}, Cmd: []string{"boxship", "server"}, Exposed: []string{"8080/tcp"}, Volumes: []string{"/data"},
			Env: []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "BOXSHIP_LISTEN=:8080", "BOXSHIP_DATA_DIR=/data", "BOXSHIP_DOCKER_HOST=unix:///var/run/docker.sock"}},
		{Ref: "nginx:1.27-alpine", MB: 48, Ago: 23 * day, Exposed: []string{"80/tcp"}, Entrypoint: []string{"/docker-entrypoint.sh"}, Cmd: []string{"nginx", "-g", "daemon off;"},
			Env: []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "NGINX_VERSION=1.27.3", "PKG_RELEASE=1"}},
		{Ref: "nextcloud:30-apache", MB: 1240, Ago: 12 * day, Exposed: []string{"80/tcp"}, Entrypoint: []string{"/entrypoint.sh"}, Cmd: []string{"apache2-foreground"}, WorkDir: "/var/www/html", Volumes: []string{"/var/www/html"}, Base: "ADD file:d13afefcc2b0b02b598a3ac2598fe2187db41de1e17820e5b600a955b1429d59 in / "},
		{Ref: "postgres:16-alpine", MB: 274, Ago: 20 * day, Exposed: []string{"5432/tcp"}, Entrypoint: []string{"docker-entrypoint.sh"}, Cmd: []string{"postgres"}, Volumes: []string{"/var/lib/postgresql/data"},
			Env: []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "PG_MAJOR=16", "PG_VERSION=16.6", "PGDATA=/var/lib/postgresql/data"}},
		{Ref: "redis:7.4-alpine", MB: 41, Ago: 27 * day, Exposed: []string{"6379/tcp"}, Entrypoint: []string{"docker-entrypoint.sh"}, Cmd: []string{"redis-server"}, WorkDir: "/data", Volumes: []string{"/data"}},
		{Ref: "grafana/grafana:11.3.0", MB: 476, Ago: 31 * day, Update: true, Exposed: []string{"3000/tcp"}, Entrypoint: []string{"/run.sh"}, WorkDir: "/usr/share/grafana", User: "472"},
		{Ref: "prom/prometheus:v2.55.0", MB: 289, Ago: 33 * day, Exposed: []string{"9090/tcp"}, Entrypoint: []string{"/bin/prometheus"}, Cmd: []string{"--config.file=/etc/prometheus/prometheus.yml", "--storage.tsdb.path=/prometheus"}, WorkDir: "/prometheus", User: "nobody", Volumes: []string{"/prometheus"}},
		{Ref: "prom/node-exporter:v1.8.2", MB: 23, Ago: 70 * day, Exposed: []string{"9100/tcp"}, Entrypoint: []string{"/bin/node_exporter"}, User: "nobody"},
		{Ref: "vaultwarden/server:1.32.5", MB: 251, Ago: 16 * day, Update: true, Exposed: []string{"80/tcp"}, Cmd: []string{"/start.sh"}, WorkDir: "/", Volumes: []string{"/data"}},
		{Ref: "ghcr.io/gethomepage/homepage:v0.9.13", MB: 190, Ago: 40 * day, Update: true, Exposed: []string{"3000/tcp"}, Entrypoint: []string{"docker-entrypoint.sh"}, Cmd: []string{"node", "server.js"}, WorkDir: "/app"},
		{Ref: "ghcr.io/home-assistant/home-assistant:2024.11", MB: 1820, Ago: 22 * day, Update: true, Entrypoint: []string{"/init"}, WorkDir: "/config"},
		{Ref: "pihole/pihole:2024.07.0", MB: 312, Ago: 130 * day, Exposed: []string{"53/tcp", "53/udp", "67/udp", "80/tcp"}, Entrypoint: []string{"/s6-init"}},
		{Ref: "ollama/ollama:0.4.7", MB: 3380, Ago: 9 * day, Exposed: []string{"11434/tcp"}, Entrypoint: []string{"/bin/ollama"}, Cmd: []string{"serve"}, Base: "ADD file:6df775300d76441aa33f31b22c1afce8dfe35c8ffbc14ef27c27009235b12a95 in / "},
		{Ref: "ghcr.io/open-webui/open-webui:main", MB: 4310, Ago: 18 * day, Update: true, Exposed: []string{"8080/tcp"}, Cmd: []string{"bash", "start.sh"}, WorkDir: "/app/backend"},
		{Ref: "restic/restic:0.17.3", MB: 26, Ago: 50 * day, Entrypoint: []string{"/usr/bin/restic"}},
		{Ref: "gitea/gitea:1.22", MB: 178, Ago: 14 * day, Exposed: []string{"22/tcp", "3000/tcp"}, Entrypoint: []string{"/usr/bin/entrypoint"}, Cmd: []string{"/bin/s6-svscan", "/etc/s6"}, Volumes: []string{"/data"}, StackOnly: "gitea"},
		{Ref: "gitea/act_runner:0.2.11", MB: 52, Ago: 35 * day, Entrypoint: []string{"/sbin/tini", "--", "run.sh"}, StackOnly: "gitea"},
		{Ref: "ghcr.io/requarks/wiki:2.5", MB: 482, Ago: 60 * day, Exposed: []string{"3000/tcp"}, Cmd: []string{"node", "server"}, WorkDir: "/wiki", User: "node", StackOnly: "wiki"},
	}
	up := Load{}
	_ = up
	ctrs := []ctrSpec{
		{Name: "boxship", Image: "ghcr.io/fahed-alhammadi/boxship:latest", Project: "boxship", Dir: "/srv/boxship", Ports: []string{"8080:8080"},
			Mounts: []string{"b:/var/run/docker.sock:@sock", "v:boxship_data:/data", "b:@stacks:@stacks", "b:/proc:/host/proc:ro"}, Health: "healthy", Up: 2*day + 3*time.Hour,
			Env: []string{"PUID=1000", "PGID=1000", "BOXSHIP_ADMIN_USERNAME=admin", "BOXSHIP_STACKS_DIR=@stacks"}, Restart: "unless-stopped",
			Load: Load{CPU: 1.4, Mem: 58 * MiB, NetRx: 42e3, NetTx: 180e3, BlkR: 3e3, BlkW: 22e3, Pids: 14}, Log: "boxship"},
		{Name: "nginx-proxy", Image: "nginx:1.27-alpine", Project: "edge", Service: "proxy", Ports: []string{"80:80", "443:443"}, Nets: []string{"edge_default", "proxy"},
			Mounts: []string{"b:/srv/compose/edge/nginx.conf:/etc/nginx/nginx.conf:ro", "b:/srv/compose/edge/certs:/etc/nginx/certs:ro"}, Up: 6*day + 4*time.Hour,
			Load: Load{CPU: 0.8, Mem: 21 * MiB, NetRx: 1.9 * MiB, NetTx: 2.3 * MiB, BlkW: 4e3, Pids: 9}, Log: "nginx"},
		{Name: "nextcloud", Image: "nextcloud:30-apache", Project: "cloud", Service: "app", Ports: []string{"8081:80"}, Nets: []string{"cloud_default", "proxy"},
			Mounts: []string{"v:cloud_nextcloud:/var/www/html", "b:/mnt/tank/nextcloud:/var/www/html/data"}, Up: 6*day + 4*time.Hour,
			Env:  []string{"POSTGRES_HOST=nextcloud-db", "POSTGRES_DB=nextcloud", "POSTGRES_USER=nextcloud", "REDIS_HOST=nextcloud-redis", "NEXTCLOUD_TRUSTED_DOMAINS=cloud.home.example"},
			Load: Load{CPU: 2.6, Mem: 412 * MiB, NetRx: 610e3, NetTx: 1.1 * MiB, BlkR: 90e3, BlkW: 150e3, Pids: 31}, Log: "apache"},
		{Name: "nextcloud-db", Image: "postgres:16-alpine", Project: "cloud", Service: "db", Ports: []string{"5432"}, Mounts: []string{"v:cloud_db:/var/lib/postgresql/data"}, Up: 6*day + 4*time.Hour,
			Env: []string{"POSTGRES_DB=nextcloud", "POSTGRES_USER=nextcloud", "POSTGRES_PASSWORD=••••••••"}, Load: Load{CPU: 0.9, Mem: 96 * MiB, NetRx: 80e3, NetTx: 210e3, BlkR: 12e3, BlkW: 120e3, Pids: 12}, Log: "postgres"},
		{Name: "nextcloud-redis", Image: "redis:7.4-alpine", Project: "cloud", Service: "redis", Ports: []string{"6379"}, Mounts: []string{"v:cloud_redis:/data"}, Up: 6*day + 4*time.Hour,
			Load: Load{CPU: 0.3, Mem: 9 * MiB, NetRx: 30e3, NetTx: 28e3, BlkW: 1e3, Pids: 6}, Log: "redis"},
		{Name: "grafana", Image: "grafana/grafana:11.3.0", Project: "monitoring", Ports: []string{"3000:3000"}, Nets: []string{"monitoring_default", "proxy"}, Mounts: []string{"v:monitoring_grafana:/var/lib/grafana", "b:/srv/compose/monitoring/grafana/provisioning:/etc/grafana/provisioning:ro"}, Up: 3*day + 2*time.Hour,
			Env: []string{"GF_SERVER_ROOT_URL=https://grafana.home.example", "GF_AUTH_ANONYMOUS_ENABLED=false"}, Load: Load{CPU: 0.7, Mem: 118 * MiB, NetRx: 35e3, NetTx: 60e3, BlkW: 8e3, Pids: 18}, Log: "grafana"},
		{Name: "prometheus", Image: "prom/prometheus:v2.55.0", Project: "monitoring", Mounts: []string{"v:monitoring_prometheus:/prometheus", "b:/srv/compose/monitoring/prometheus.yml:/etc/prometheus/prometheus.yml:ro"}, Ports: []string{"9090:9090"}, Up: 8 * time.Minute,
			Load: Load{CPU: 3.1, Mem: 640 * MiB, NetRx: 160e3, NetTx: 22e3, BlkR: 20e3, BlkW: 380e3, Pids: 16}, Log: "prometheus"},
		{Name: "node-exporter", Image: "prom/node-exporter:v1.8.2", Project: "monitoring", Ports: []string{"9100:9100"}, Cmd: []string{"--path.rootfs=/host"}, Mounts: []string{"b:/:/host:ro"}, Up: 3*day + 2*time.Hour,
			Load: Load{CPU: 0.4, Mem: 14 * MiB, NetRx: 6e3, NetTx: 40e3, Pids: 7}, Log: "nodeexp"},
		{Name: "vaultwarden", Image: "vaultwarden/server:1.32.5", Project: "vaultwarden", Ports: []string{"8222:80"}, Nets: []string{"vaultwarden_default", "proxy"}, Mounts: []string{"v:vaultwarden_data:/data"}, Health: "healthy", Up: 6*day + 4*time.Hour,
			Env: []string{"DOMAIN=https://vault.home.example", "SIGNUPS_ALLOWED=false", "WEBSOCKET_ENABLED=true"}, Load: Load{CPU: 0.1, Mem: 31 * MiB, NetRx: 4e3, NetTx: 9e3, BlkW: 1e3, Pids: 11}, Log: "vaultwarden"},
		{Name: "homepage", Image: "ghcr.io/gethomepage/homepage:v0.9.13", Project: "homepage", Ports: []string{"3001:3000"}, Nets: []string{"homepage_default", "proxy"}, Mounts: []string{"b:/srv/compose/homepage/config:/app/config", "b:/var/run/docker.sock:/var/run/docker.sock:ro"}, Health: "healthy", Up: 2*day + 5*time.Hour,
			Load: Load{CPU: 0.2, Mem: 88 * MiB, NetRx: 5e3, NetTx: 12e3, Pids: 12}, Log: "homepage"},
		{Name: "home-assistant", Image: "ghcr.io/home-assistant/home-assistant:2024.11", NetMode: "host", Mounts: []string{"b:/srv/homeassistant:/config", "b:/etc/localtime:/etc/localtime:ro", "b:/run/dbus:/run/dbus:ro"}, Up: 9*day + 6*time.Hour, Privileged: true,
			Env: []string{"TZ=Europe/Berlin"}, Load: Load{CPU: 1.8, Mem: 486 * MiB, NetRx: 70e3, NetTx: 45e3, BlkR: 2e3, BlkW: 40e3, Pids: 46}, Log: "hass"},
		{Name: "pihole", Image: "pihole/pihole:2024.07.0", Ports: []string{"53:53/tcp", "53:53/udp", "8053:80"}, Mounts: []string{"b:/srv/pihole/etc-pihole:/etc/pihole", "b:/srv/pihole/etc-dnsmasq.d:/etc/dnsmasq.d"}, Health: "healthy", Up: 15 * day, CapAdd: []string{"NET_ADMIN"},
			Env: []string{"TZ=Europe/Berlin", "WEBPASSWORD_FILE=/run/secrets/pihole", "FTLCONF_LOCAL_IPV4=192.168.1.10"}, Load: Load{CPU: 0.5, Mem: 74 * MiB, NetRx: 90e3, NetTx: 110e3, BlkW: 6e3, Pids: 21}, Log: "pihole"},
		{Name: "ollama", Image: "ollama/ollama:0.4.7", Project: "ai", Ports: []string{"11434:11434"}, Mounts: []string{"v:ai_ollama:/root/.ollama"}, Up: 4*day + 1*time.Hour, GPU: true,
			Env: []string{"OLLAMA_KEEP_ALIVE=24h", "NVIDIA_VISIBLE_DEVICES=all"}, Load: Load{CPU: 4.2, Mem: 5800 * MiB, NetRx: 40e3, NetTx: 210e3, BlkR: 400e3, Pids: 24}, Log: "ollama"},
		{Name: "open-webui", Image: "ghcr.io/open-webui/open-webui:main", Project: "ai", Ports: []string{"3080:8080"}, Mounts: []string{"v:ai_open-webui:/app/backend/data"}, Health: "healthy", Up: 4*day + 1*time.Hour,
			Env: []string{"OLLAMA_BASE_URL=http://ollama:11434", "WEBUI_AUTH=true"}, Load: Load{CPU: 0.6, Mem: 690 * MiB, NetRx: 210e3, NetTx: 60e3, BlkW: 5e3, Pids: 19}, Log: "openwebui"},
		{Name: "backup", Image: "restic/restic:0.17.3", Cmd: []string{"backup", "/data", "--tag", "nightly"}, Mounts: []string{"b:/srv:/data:ro", "b:/mnt/backup:/repo"}, State: "exited", Up: 3 * time.Hour, Restart: "no",
			Env: []string{"RESTIC_REPOSITORY=/repo", "RESTIC_PASSWORD_FILE=/run/secrets/restic"}, Log: "restic"},
		// BoxShip stacks (seed.mjs deploys them; visible after the fake docker CLI ran "up").
		{Name: "gitea-server-1", Image: "gitea/gitea:1.22", Project: "gitea", Service: "server", Ports: []string{"3002:3000", "2222:22"}, Mounts: []string{"v:gitea_data:/data"}, Up: 25 * time.Minute, StackOnly: "gitea",
			Env: []string{"USER_UID=1000", "USER_GID=1000", "GITEA__database__DB_TYPE=postgres", "GITEA__database__HOST=db:5432"}, Load: Load{CPU: 0.6, Mem: 142 * MiB, NetRx: 12e3, NetTx: 30e3, BlkW: 4e3, Pids: 17}, Log: "gitea"},
		{Name: "gitea-db-1", Image: "postgres:16-alpine", Project: "gitea", Service: "db", Ports: []string{"5432"}, Mounts: []string{"v:gitea_db:/var/lib/postgresql/data"}, Up: 25 * time.Minute, StackOnly: "gitea",
			Env: []string{"POSTGRES_DB=gitea", "POSTGRES_USER=gitea"}, Load: Load{CPU: 0.3, Mem: 48 * MiB, NetRx: 9e3, NetTx: 14e3, BlkW: 20e3, Pids: 9}, Log: "postgres"},
		{Name: "gitea-runner", Image: "gitea/act_runner:0.2.11", Project: "gitea", Service: "runner", Mounts: []string{"b:/var/run/docker.sock:/var/run/docker.sock"}, Up: 25 * time.Minute, StackOnly: "gitea", Privileged: true,
			Env: []string{"GITEA_INSTANCE_URL=http://server:3000", "GITEA_RUNNER_NAME=atlas-runner"}, Load: Load{CPU: 0.2, Mem: 22 * MiB, NetRx: 1e3, NetTx: 1e3, Pids: 8}, Log: "generic"},
		{Name: "wiki-wiki-1", Image: "ghcr.io/requarks/wiki:2.5", Project: "wiki", Service: "wiki", Ports: []string{"3003:3000"}, Up: 25 * time.Minute, StackOnly: "wiki",
			Env: []string{"DB_TYPE=sqlite", "DB_FILEPATH=/wiki/data/wiki.sqlite"}, Load: Load{CPU: 0.2, Mem: 166 * MiB, NetRx: 3e3, NetTx: 8e3, Pids: 11}, Log: "wiki"},
	}
	nets := []Net{{Name: "proxy", Created: ago(200 * day), Attachable: true}}
	vols := []Vol{{Name: hexID("anon:atlas-old"), Created: ago(52 * day), Size: 61 * MiB}}
	e := build(p, imgs, ctrs, nets, vols, stacksDir, "boxship", sockDest)
	p.Files = composeFiles(e)
	return e
}

func mediaNAS(stacksDir, sockDest string) *Engine {
	p := &Profile{Name: "media-nas", EngineID: "c41f07de-2a9b-4c3e-8d15-6b0a92e7f3c1", Version: "29.0.4", API: "1.52",
		OS: "Ubuntu 22.04.5 LTS", Kernel: "5.15.0-126-generic", Arch: "x86_64", NCPU: 4, MemTotal: 16_662_589_440,
		Runtimes: []string{"io.containerd.runc.v2", "runc"}, DiskTotal: 7_801_000_000_000, DiskUsed: 5_230_000_000_000,
		HostCPU: 21.5, HostMemUsed: 8800 * MiB, SwapTotal: 2 * GiB, SwapUsed: 310 * MiB, NetRx: 1.6 * MiB, NetTx: 556 * 1024, Load1: 0.86}
	ls := func(n string) map[string]string {
		return map[string]string{"org.opencontainers.image.title": n, "maintainer": "linuxserver.io", "org.opencontainers.image.source": "https://github.com/linuxserver/docker-" + n}
	}
	imgs := []imgSpec{
		{Ref: "ghcr.io/fahed-alhammadi/boxship:latest", MB: 96, Ago: 3 * day, Labels: boxshipLabels(), Update: true,
			Entrypoint: []string{"/usr/local/bin/entrypoint.sh"}, Cmd: []string{"boxship", "server"}, Exposed: []string{"8080/tcp"}, Volumes: []string{"/data"}},
		{Ref: "lscr.io/linuxserver/jellyfin:10.10.3", MB: 812, Ago: 19 * day, Update: true, Labels: ls("jellyfin"), Exposed: []string{"8096/tcp", "8920/tcp"}, Entrypoint: []string{"/init"}},
		{Ref: "lscr.io/linuxserver/sonarr:4.0.11", MB: 205, Ago: 25 * day, Update: true, Labels: ls("sonarr"), Exposed: []string{"8989/tcp"}, Entrypoint: []string{"/init"}},
		{Ref: "lscr.io/linuxserver/radarr:5.15.1", MB: 198, Ago: 25 * day, Update: true, Labels: ls("radarr"), Exposed: []string{"7878/tcp"}, Entrypoint: []string{"/init"}},
		{Ref: "lscr.io/linuxserver/prowlarr:1.27.0", MB: 176, Ago: 28 * day, Labels: ls("prowlarr"), Exposed: []string{"9696/tcp"}, Entrypoint: []string{"/init"}},
		{Ref: "lscr.io/linuxserver/qbittorrent:5.0.2", MB: 191, Ago: 21 * day, Labels: ls("qbittorrent"), Exposed: []string{"8080/tcp", "6881/tcp", "6881/udp"}, Entrypoint: []string{"/init"}},
		{Ref: "lscr.io/linuxserver/bazarr:1.4.5", MB: 402, Ago: 30 * day, Labels: ls("bazarr"), Exposed: []string{"6767/tcp"}, Entrypoint: []string{"/init"}},
		{Ref: "lscr.io/linuxserver/syncthing:1.28.1", MB: 64, Ago: 17 * day, Update: true, Labels: ls("syncthing"), Exposed: []string{"8384/tcp", "22000/tcp", "21027/udp"}, Entrypoint: []string{"/init"}},
		{Ref: "ghcr.io/immich-app/immich-server:v1.122.0", MB: 1430, Ago: 11 * day, Exposed: []string{"2283/tcp"}, Entrypoint: []string{"tini", "--", "/bin/bash"}, Cmd: []string{"start.sh"}},
		{Ref: "tensorchord/pgvecto-rs:pg16-v0.2.0", MB: 420, Ago: 300 * day, Exposed: []string{"5432/tcp"}, Entrypoint: []string{"docker-entrypoint.sh"}, Cmd: []string{"postgres"}},
	}
	media := func(name, img, port string, mounts []string, l Load) ctrSpec {
		return ctrSpec{Name: name, Image: img, Project: "media", Ports: []string{port}, Mounts: append([]string{"b:/srv/media/" + name + ":/config"}, mounts...), Up: 11*day + 3*time.Hour,
			Env: []string{"PUID=1000", "PGID=1000", "TZ=Europe/Berlin"}, Load: l, Log: "arr", Dir: "/srv/media"}
	}
	ctrs := []ctrSpec{
		{Name: "boxship-agent", Image: "ghcr.io/fahed-alhammadi/boxship:latest", Project: "boxship-agent", Dir: "/opt/boxship-agent", Cmd: []string{"boxship", "agent"},
			Mounts: []string{"b:/var/run/docker.sock:/var/run/docker.sock", "v:boxship-agent_data:/data", "b:@stacks:@stacks", "b:/proc:/host/proc:ro"}, Health: "healthy", Up: 3*day + 1*time.Hour,
			Env: []string{"PUID=1000", "PGID=1000", "BOXSHIP_SERVER_URL=https://boxship.home.example"}, Load: Load{CPU: 0.4, Mem: 24 * MiB, NetRx: 30e3, NetTx: 90e3, Pids: 10}, Log: "agent"},
		media("jellyfin", "lscr.io/linuxserver/jellyfin:10.10.3", "8096:8096", []string{"b:/mnt/media:/data/media:ro"}, Load{CPU: 6.5, Mem: 1200 * MiB, NetRx: 90e3, NetTx: 1.4 * MiB, BlkR: 2.2 * MiB, BlkW: 30e3, Pids: 38}),
		media("sonarr", "lscr.io/linuxserver/sonarr:4.0.11", "8989:8989", []string{"b:/mnt/media:/data"}, Load{CPU: 0.9, Mem: 260 * MiB, NetRx: 20e3, NetTx: 8e3, BlkW: 9e3, Pids: 22}),
		media("radarr", "lscr.io/linuxserver/radarr:5.15.1", "7878:7878", []string{"b:/mnt/media:/data"}, Load{CPU: 0.8, Mem: 240 * MiB, NetRx: 18e3, NetTx: 7e3, BlkW: 8e3, Pids: 21}),
		media("prowlarr", "lscr.io/linuxserver/prowlarr:1.27.0", "9696:9696", nil, Load{CPU: 0.3, Mem: 150 * MiB, NetRx: 9e3, NetTx: 4e3, Pids: 19}),
		media("qbittorrent", "lscr.io/linuxserver/qbittorrent:5.0.2", "8090:8080", []string{"b:/mnt/media/downloads:/downloads"}, Load{CPU: 3.2, Mem: 410 * MiB, NetRx: 1.3 * MiB, NetTx: 420e3, BlkW: 1.3 * MiB, Pids: 27}),
		media("bazarr", "lscr.io/linuxserver/bazarr:1.4.5", "6767:6767", []string{"b:/mnt/media:/data"}, Load{CPU: 0.4, Mem: 190 * MiB, NetRx: 5e3, NetTx: 2e3, Pids: 15}),
		{Name: "syncthing", Image: "lscr.io/linuxserver/syncthing:1.28.1", Project: "sync", Ports: []string{"8384:8384", "22000:22000/tcp", "21027:21027/udp"}, Mounts: []string{"b:/srv/syncthing:/config", "b:/mnt/tank/sync:/data"}, Up: 11 * day,
			Env: []string{"PUID=1000", "PGID=1000"}, Load: Load{CPU: 1.1, Mem: 96 * MiB, NetRx: 120e3, NetTx: 60e3, BlkW: 50e3, Pids: 16}, Log: "syncthing"},
		{Name: "immich-server", Image: "ghcr.io/immich-app/immich-server:v1.122.0", Project: "photos", Ports: []string{"2283:2283"}, Mounts: []string{"b:/mnt/tank/photos:/usr/src/app/upload"}, Health: "healthy", Up: 5 * day,
			Env: []string{"DB_HOSTNAME=immich-db", "DB_DATABASE_NAME=immich"}, Load: Load{CPU: 2.0, Mem: 720 * MiB, NetRx: 60e3, NetTx: 30e3, BlkR: 300e3, BlkW: 90e3, Pids: 33}, Log: "immich"},
		{Name: "immich-db", Image: "tensorchord/pgvecto-rs:pg16-v0.2.0", Project: "photos", Service: "database", Ports: []string{"5432"}, Mounts: []string{"v:photos_pgdata:/var/lib/postgresql/data"}, Health: "healthy", Up: 5 * day,
			Load: Load{CPU: 0.6, Mem: 180 * MiB, NetRx: 20e3, NetTx: 40e3, BlkW: 60e3, Pids: 14}, Log: "postgres"},
	}
	e := build(p, imgs, ctrs, nil, nil, stacksDir, "boxship-agent", sockDest)
	p.Files = composeFiles(e)
	return e
}

// composeFiles builds the compose files of the external projects (what the
// Adopt preview reads through the bind helper). Relative paths are used
// for binds under the project folder, as people write them.
func composeFiles(e *Engine) map[string]string {
	byProject := map[string][]*Ctr{}
	dirs := map[string]string{}
	for _, c := range e.ctrs {
		l := c.labels()
		p := l["com.docker.compose.project"]
		if p == "" || c.StackOnly != "" {
			continue
		}
		byProject[p] = append(byProject[p], c)
		dirs[p] = l["com.docker.compose.project.working_dir"]
	}
	files := map[string]string{}
	for p, cs := range byProject {
		dir := dirs[p]
		var b strings.Builder
		b.WriteString("services:\n")
		vols := []string{}
		extNets := map[string]bool{}
		for _, c := range cs {
			svc := c.labels()["com.docker.compose.service"]
			fmt.Fprintf(&b, "  %s:\n    image: %s\n", svc, c.image())
			if svc != c.Name {
				fmt.Fprintf(&b, "    container_name: %s\n", c.Name)
			}
			fmt.Fprintf(&b, "    restart: unless-stopped\n")
			if cmd, ok := c.Config["Cmd"].([]string); ok && len(cmd) > 0 && c.Name == "node-exporter" {
				fmt.Fprintf(&b, "    command: %s\n", jsonArr(cmd))
			}
			if pb, ok := c.HostConfig["PortBindings"].(map[string]any); ok && len(pb) > 0 {
				b.WriteString("    ports:\n")
				for _, k := range sortedKeys(pb) {
					hp := pb[k].([]map[string]string)[0]["HostPort"]
					port := strings.TrimSuffix(k, "/tcp")
					fmt.Fprintf(&b, "      - \"%s:%s\"\n", hp, port)
				}
			}
			var env []string
			for _, x := range c.Config["Env"].([]string) {
				if !strings.HasPrefix(x, "PATH=") && !strings.Contains(x, "VERSION") && !strings.HasPrefix(x, "PG") && !strings.HasPrefix(x, "BOXSHIP_LISTEN") && !strings.HasPrefix(x, "BOXSHIP_DATA") && !strings.HasPrefix(x, "BOXSHIP_DOCKER") {
					env = append(env, x)
				}
			}
			if len(env) > 0 {
				b.WriteString("    environment:\n")
				for _, x := range env {
					k, v, _ := strings.Cut(x, "=")
					if strings.Contains(k, "PASSWORD") && !strings.HasSuffix(k, "_FILE") {
						v = "${" + k + "}"
					}
					fmt.Fprintf(&b, "      %s: %q\n", k, v)
				}
			}
			if len(c.Mounts) > 0 {
				b.WriteString("    volumes:\n")
				for _, m := range c.Mounts {
					src := m.Source
					if m.Type == "volume" {
						src = strings.TrimPrefix(m.Name, p+"_")
						vols = append(vols, src)
					} else if strings.HasPrefix(src, dir+"/") {
						src = "./" + strings.TrimPrefix(src, dir+"/")
					}
					dest := m.Dest
					if m.Dest == e.sockDest {
						dest = "/var/run/docker.sock"
					}
					ro := ""
					if !m.RW {
						ro = ":ro"
					}
					fmt.Fprintf(&b, "      - %s:%s%s\n", src, dest, ro)
				}
			}
			if hcfg, ok := c.Config["Healthcheck"].(map[string]any); ok {
				t := hcfg["Test"].([]string)
				fmt.Fprintf(&b, "    healthcheck:\n      test: [\"CMD-SHELL\", %q]\n      interval: 30s\n", t[1])
			}
			if len(c.Networks) > 1 {
				b.WriteString("    networks:\n")
				for _, n := range sortedKeys(c.Networks) {
					name := strings.TrimPrefix(n, p+"_")
					if !strings.HasPrefix(n, p+"_") {
						extNets[n] = true
					}
					fmt.Fprintf(&b, "      - %s\n", name)
				}
			}
			if dr, ok := c.HostConfig["DeviceRequests"].([]map[string]any); ok && len(dr) > 0 {
				b.WriteString("    deploy:\n      resources:\n        reservations:\n          devices:\n            - driver: nvidia\n              device_ids: [\"0\"]\n              capabilities: [gpu, compute, utility]\n")
			}
		}
		if len(vols) > 0 {
			b.WriteString("\nvolumes:\n")
			seen := map[string]bool{}
			for _, v := range vols {
				if !seen[v] {
					seen[v] = true
					fmt.Fprintf(&b, "  %s:\n", v)
				}
			}
		}
		if len(extNets) > 0 {
			b.WriteString("\nnetworks:\n  default:\n")
			for _, n := range sortedKeys(extNets) {
				fmt.Fprintf(&b, "  %s:\n    external: true\n", n)
			}
		}
		files[dir+"/compose.yaml"] = b.String()
		if p == "monitoring" {
			files[dir+"/.env"] = "GF_ADMIN_USER=admin\nTZ=Europe/Berlin\n"
		}
	}
	return files
}
