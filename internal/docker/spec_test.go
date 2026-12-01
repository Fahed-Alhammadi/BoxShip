package docker_test

import (
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

func validSpec() docker.ContainerSpec {
	return docker.ContainerSpec{Image: "nginx:1.27", Name: "web"}
}

func TestSpecValidate(t *testing.T) {
	long := strings.Repeat("a", 129)
	cases := []struct {
		name  string
		mod   func(*docker.ContainerSpec)
		field string // "" = valid
	}{
		{"minimal", func(*docker.ContainerSpec) {}, ""},
		{"full", func(s *docker.ContainerSpec) {
			*s = docker.ContainerSpec{
				Image: "ghcr.io/o/app@sha256:" + strings.Repeat("a", 64), Name: "/app_1.x-y",
				Cmd: []string{"sh", "-c", "echo hi"}, Entrypoint: []string{""}, WorkingDir: "/srv", User: "1000:1000",
				Hostname: "app.local", TTY: true, OpenStdin: true, Env: []string{"A=1", "B="},
				Labels: map[string]string{"a.b": "c"},
				Ports: []docker.PortBinding{
					{HostIP: "127.0.0.1", HostPort: 8080, ContainerPort: 80, Protocol: "tcp"},
					{HostPort: 8080, ContainerPort: 80, Protocol: "udp"},
					{ContainerPort: 443}, {ContainerPort: 444},
				},
				Mounts: []docker.MountSpec{
					{Type: "bind", Source: "/srv/data", Target: "/data", ReadOnly: true},
					{Type: "volume", Source: "vol", Target: "/v"},
					{Type: "volume", Target: "/anon"},
					{Type: "tmpfs", Target: "/tmp", TmpfsSizeBytes: 1 << 20},
				},
				Network: "mynet", Aliases: []string{"app", "app.internal"}, IPv4: "10.0.0.5",
				Restart:   docker.RestartSpec{Name: "on-failure", MaxRetries: 3},
				Resources: docker.ResourceSpec{MemoryBytes: 1 << 30, MemoryReservationBytes: 1 << 29, NanoCPUs: 1.5e9, CPUShares: 512, PidsLimit: 100},
				CapAdd:    []string{"NET_ADMIN", "cap_sys_time"}, CapDrop: []string{"ALL"},
				Devices: []docker.DeviceSpec{{HostPath: "/dev/fuse", Perms: "rw"}, {HostPath: "/dev/snd", ContainerPath: "/dev/snd"}},
			}
		}, ""},
		{"image id", func(s *docker.ContainerSpec) { s.Image = "sha256:" + strings.Repeat("ab", 32) }, ""},
		{"no image", func(s *docker.ContainerSpec) { s.Image = "" }, "image"},
		{"bad image", func(s *docker.ContainerSpec) { s.Image = "UPPER/case" }, "image"},
		{"bad image chars", func(s *docker.ContainerSpec) { s.Image = "nginx latest" }, "image"},
		{"long image", func(s *docker.ContainerSpec) { s.Image = strings.Repeat("a", 513) }, "image"},
		{"bad name", func(s *docker.ContainerSpec) { s.Name = "-web" }, "name"},
		{"long name", func(s *docker.ContainerSpec) { s.Name = long }, "name"},
		{"name with space", func(s *docker.ContainerSpec) { s.Name = "my web" }, "name"},
		{"cmd NUL", func(s *docker.ContainerSpec) { s.Cmd = []string{"ok", "a\x00b"} }, "cmd[1]"},
		{"entrypoint NUL", func(s *docker.ContainerSpec) { s.Entrypoint = []string{"\x00"} }, "entrypoint[0]"},
		{"relative workdir", func(s *docker.ContainerSpec) { s.WorkingDir = "srv" }, "workingDir"},
		{"bad user", func(s *docker.ContainerSpec) { s.User = "a b" }, "user"},
		{"bad hostname", func(s *docker.ContainerSpec) { s.Hostname = "-x" }, "hostname"},
		{"env no =", func(s *docker.ContainerSpec) { s.Env = []string{"A=1", "B"} }, "env[1]"},
		{"env empty key", func(s *docker.ContainerSpec) { s.Env = []string{"=1"} }, "env[0]"},
		{"env NUL", func(s *docker.ContainerSpec) { s.Env = []string{"A=\x00"} }, "env[0]"},
		{"env too big", func(s *docker.ContainerSpec) { s.Env = []string{"A=" + strings.Repeat("x", 32<<10)} }, "env[0]"},
		{"env too many", func(s *docker.ContainerSpec) { s.Env = slices.Repeat([]string{"A=1"}, 1001) }, "env"},
		{"label key =", func(s *docker.ContainerSpec) { s.Labels = map[string]string{"a=b": "c"} }, "labels"},
		{"label value big", func(s *docker.ContainerSpec) { s.Labels = map[string]string{"a": strings.Repeat("x", 4097)} }, "labels"},
		{"port 0", func(s *docker.ContainerSpec) { s.Ports = []docker.PortBinding{{ContainerPort: 0}} }, "ports[0].containerPort"},
		{"bad host ip", func(s *docker.ContainerSpec) {
			s.Ports = []docker.PortBinding{{ContainerPort: 80}, {ContainerPort: 80, HostIP: "1.2.3"}}
		}, "ports[1].hostIp"},
		{"bad protocol", func(s *docker.ContainerSpec) { s.Ports = []docker.PortBinding{{ContainerPort: 80, Protocol: "icmp"}} }, "ports[0].protocol"},
		{"duplicate host port", func(s *docker.ContainerSpec) {
			s.Ports = []docker.PortBinding{{ContainerPort: 80, HostPort: 8080}, {ContainerPort: 81, HostPort: 8080, Protocol: "tcp"}}
		}, "ports[1].hostPort"},
		{"relative bind source", func(s *docker.ContainerSpec) {
			s.Mounts = []docker.MountSpec{{Type: "bind", Source: "data", Target: "/data"}}
		}, "mounts[0].source"},
		{"unclean bind source", func(s *docker.ContainerSpec) {
			s.Mounts = []docker.MountSpec{{Type: "bind", Source: "/a/../etc", Target: "/data"}}
		}, "mounts[0].source"},
		{"relative target", func(s *docker.ContainerSpec) {
			s.Mounts = []docker.MountSpec{{Type: "volume", Source: "v", Target: "data"}}
		}, "mounts[0].target"},
		{"duplicate target", func(s *docker.ContainerSpec) {
			s.Mounts = []docker.MountSpec{{Type: "volume", Target: "/d"}, {Type: "tmpfs", Target: "/d"}}
		}, "mounts[1].target"},
		{"bad volume name", func(s *docker.ContainerSpec) {
			s.Mounts = []docker.MountSpec{{Type: "volume", Source: "../x", Target: "/d"}}
		}, "mounts[0].source"},
		{"tmpfs source", func(s *docker.ContainerSpec) {
			s.Mounts = []docker.MountSpec{{Type: "tmpfs", Source: "x", Target: "/d"}}
		}, "mounts[0].source"},
		{"tmpfs negative", func(s *docker.ContainerSpec) {
			s.Mounts = []docker.MountSpec{{Type: "tmpfs", Target: "/d", TmpfsSizeBytes: -1}}
		}, "mounts[0].tmpfsSizeBytes"},
		{"size on volume", func(s *docker.ContainerSpec) {
			s.Mounts = []docker.MountSpec{{Type: "volume", Target: "/d", TmpfsSizeBytes: 5}}
		}, "mounts[0].tmpfsSizeBytes"},
		{"bad mount type", func(s *docker.ContainerSpec) {
			s.Mounts = []docker.MountSpec{{Type: "npipe", Target: "/d"}}
		}, "mounts[0].type"},
		{"bad network", func(s *docker.ContainerSpec) { s.Network = "my net" }, "network"},
		{"container network", func(s *docker.ContainerSpec) { s.Network = "container:db" }, ""},
		{"bad container network", func(s *docker.ContainerSpec) { s.Network = "container:" }, "network"},
		{"alias on bridge", func(s *docker.ContainerSpec) { s.Network = "bridge"; s.Aliases = []string{"a"} }, "aliases"},
		{"bad alias", func(s *docker.ContainerSpec) { s.Network = "n"; s.Aliases = []string{"ok", "no way"} }, "aliases[1]"},
		{"ip on host", func(s *docker.ContainerSpec) { s.Network = "host"; s.IPv4 = "10.0.0.1" }, "ipv4"},
		{"bad ipv4", func(s *docker.ContainerSpec) { s.Network = "n"; s.IPv4 = "fe80::1" }, "ipv4"},
		{"bad restart", func(s *docker.ContainerSpec) { s.Restart.Name = "sometimes" }, "restart.name"},
		{"retries without on-failure", func(s *docker.ContainerSpec) { s.Restart = docker.RestartSpec{Name: "always", MaxRetries: 2} }, "restart.maxRetries"},
		{"negative retries", func(s *docker.ContainerSpec) { s.Restart = docker.RestartSpec{Name: "on-failure", MaxRetries: -1} }, "restart.maxRetries"},
		{"negative memory", func(s *docker.ContainerSpec) { s.Resources.MemoryBytes = -1 }, "resources.memoryBytes"},
		{"negative cpus", func(s *docker.ContainerSpec) { s.Resources.NanoCPUs = -1 }, "resources.nanoCpus"},
		{"negative pids", func(s *docker.ContainerSpec) { s.Resources.PidsLimit = -1 }, "resources.pidsLimit"},
		{"reservation above limit", func(s *docker.ContainerSpec) {
			s.Resources = docker.ResourceSpec{MemoryBytes: 100 << 20, MemoryReservationBytes: 200 << 20}
		}, "resources.memoryReservationBytes"},
		{"bad cap", func(s *docker.ContainerSpec) { s.CapAdd = []string{"NET_ADMIN", "FLY"} }, "capAdd[1]"},
		{"bad cap drop", func(s *docker.ContainerSpec) { s.CapDrop = []string{"x"} }, "capDrop[0]"},
		{"device outside dev", func(s *docker.ContainerSpec) { s.Devices = []docker.DeviceSpec{{HostPath: "/etc/passwd"}} }, "devices[0].hostPath"},
		{"device dotdot", func(s *docker.ContainerSpec) { s.Devices = []docker.DeviceSpec{{HostPath: "/dev/../etc"}} }, "devices[0].hostPath"},
		{"device perms", func(s *docker.ContainerSpec) { s.Devices = []docker.DeviceSpec{{HostPath: "/dev/fuse", Perms: "rwx"}} }, "devices[0].perms"},
		{"device container path", func(s *docker.ContainerSpec) {
			s.Devices = []docker.DeviceSpec{{HostPath: "/dev/fuse", ContainerPath: "fuse"}}
		}, "devices[0].containerPath"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := validSpec()
			c.mod(&s)
			errs := s.Validate()
			if c.field == "" {
				if len(errs) != 0 {
					t.Fatalf("unexpected errors %v", errs)
				}
				return
			}
			if len(errs) == 0 || errs[0].Field != c.field {
				t.Fatalf("errors %v, want first field %q", errs, c.field)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

func TestSpecApplyKeepsUnmodelled(t *testing.T) {
	pids := int64(50)
	base := docker.CreateRequest{
		Name: "old",
		Config: &container.Config{
			Image: "nginx:1.26", Cmd: []string{"old"}, Env: []string{"OLD=1"},
			Labels:      map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": "web", "mine": "x"},
			Healthcheck: &container.HealthConfig{Test: []string{"CMD", "true"}},
			StopSignal:  "SIGQUIT", Domainname: "example.org",
			ExposedPorts: network.PortSet{network.MustParsePort("9000/tcp"): {}},
		},
		Host: &container.HostConfig{
			LogConfig:   container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "10m"}},
			DNS:         []netip.Addr{netip.MustParseAddr("1.1.1.1")},
			ExtraHosts:  []string{"db:10.0.0.9"},
			SecurityOpt: []string{"no-new-privileges:true"},
			Sysctls:     map[string]string{"net.ipv4.ip_forward": "1"},
			Tmpfs:       map[string]string{"/run": "size=1m"},
			VolumesFrom: []string{"data"},
			Init:        ptr(true),
			NetworkMode: "front",
			Binds:       []string{"/srv/conf:/conf:ro,z", "/a:relative", "/srv/old:/gone"},
			Mounts: []mount.Mount{
				{Type: mount.TypeVolume, Source: "cache", Target: "/cache", VolumeOptions: &mount.VolumeOptions{NoCopy: true}},
				{Type: mount.TypeImage, Source: "busybox", Target: "/img"},
			},
			Resources: container.Resources{
				Memory: 256 << 20, MemorySwap: 512 << 20, CPUPeriod: 100000, CPUQuota: 50000, PidsLimit: &pids,
				Ulimits: []*container.Ulimit{{Name: "nofile", Soft: 1024, Hard: 2048}},
			},
		},
		Networking: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
			"front": {Aliases: []string{"old-alias"}, DriverOpts: map[string]string{"k": "v"}},
			"back":  {Aliases: []string{"db-client"}, IPAMConfig: &network.EndpointIPAMConfig{IPv4Address: netip.MustParseAddr("172.20.0.9")}},
		}},
	}
	before := docker.CloneRequest(base)
	spec := docker.ContainerSpec{
		Image: "nginx:1.27", Name: "new", Cmd: []string{"new"}, Env: []string{"NEW=1"},
		Labels:    map[string]string{"mine": "y"},
		Ports:     []docker.PortBinding{{HostPort: 8080, ContainerPort: 80}},
		Mounts:    []docker.MountSpec{{Type: "bind", Source: "/srv/conf2", Target: "/conf"}, {Type: "volume", Source: "cache2", Target: "/cache"}},
		Network:   "front",
		Aliases:   []string{"web"},
		Restart:   docker.RestartSpec{Name: "unless-stopped"},
		Resources: docker.ResourceSpec{MemoryBytes: 1 << 30, NanoCPUs: 2e9},
		CapAdd:    []string{"NET_ADMIN"},
	}
	got := spec.Apply(base)
	if !reflect.DeepEqual(base, before) {
		t.Fatal("Apply modified base")
	}

	c, h := got.Config, got.Host
	if got.Name != "new" || c.Image != "nginx:1.27" || !slices.Equal(c.Cmd, []string{"new"}) || !slices.Equal(c.Env, []string{"NEW=1"}) {
		t.Fatalf("modelled config not replaced: %+v", c)
	}
	wantLabels := map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": "web", "mine": "y"}
	if !reflect.DeepEqual(c.Labels, wantLabels) {
		t.Fatalf("labels %v", c.Labels)
	}
	if c.Healthcheck == nil || c.StopSignal != "SIGQUIT" || c.Domainname != "example.org" {
		t.Fatalf("unmodelled config lost: %+v", c)
	}
	if _, ok := c.ExposedPorts[network.MustParsePort("9000/tcp")]; !ok {
		t.Fatal("exposed port lost")
	}
	if _, ok := c.ExposedPorts[network.MustParsePort("80/tcp")]; !ok {
		t.Fatal("published port not exposed")
	}
	if h.LogConfig.Config["max-size"] != "10m" || len(h.DNS) != 1 || !slices.Equal(h.ExtraHosts, []string{"db:10.0.0.9"}) ||
		!slices.Equal(h.SecurityOpt, []string{"no-new-privileges:true"}) || h.Sysctls["net.ipv4.ip_forward"] != "1" ||
		h.Tmpfs["/run"] != "size=1m" || !slices.Equal(h.VolumesFrom, []string{"data"}) || h.Init == nil || !*h.Init ||
		len(h.Ulimits) != 1 {
		t.Fatalf("unmodelled host config lost: %+v", h)
	}
	if h.Memory != 1<<30 || h.MemorySwap != 0 || h.NanoCPUs != 2e9 || h.CPUPeriod != 0 || h.CPUQuota != 0 || h.PidsLimit != nil {
		t.Fatalf("resources %+v", h.Resources)
	}
	if h.RestartPolicy.Name != "unless-stopped" || !slices.Equal(h.CapAdd, []string{"NET_ADMIN"}) {
		t.Fatalf("restart/caps %+v %v", h.RestartPolicy, h.CapAdd)
	}
	// The bind keeps its rw,z options; the unparseable bind stays; the removed bind goes.
	if !slices.Equal(h.Binds, []string{"/srv/conf2:/conf:rw,z", "/a:relative"}) {
		t.Fatalf("binds %v", h.Binds)
	}
	if len(h.Mounts) != 2 || h.Mounts[0].Source != "cache2" || h.Mounts[0].VolumeOptions == nil || !h.Mounts[0].VolumeOptions.NoCopy ||
		h.Mounts[1].Type != mount.TypeImage {
		t.Fatalf("mounts %+v", h.Mounts)
	}
	eps := got.Networking.EndpointsConfig
	if len(eps) != 2 || !slices.Equal(eps["front"].Aliases, []string{"web"}) || eps["front"].DriverOpts["k"] != "v" {
		t.Fatalf("primary endpoint %+v", eps["front"])
	}
	if b := eps["back"]; b == nil || b.IPAMConfig.IPv4Address.String() != "172.20.0.9" || !slices.Equal(b.Aliases, []string{"db-client"}) {
		t.Fatalf("second endpoint lost: %+v", b)
	}
}

func TestSpecApplyNetworkChange(t *testing.T) {
	base := docker.CreateRequest{
		Config: &container.Config{Image: "x"},
		Host:   &container.HostConfig{NetworkMode: "front"},
		Networking: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
			"front": {Aliases: []string{"a"}}, "back": {},
		}},
	}
	got := docker.ContainerSpec{Image: "x", Network: "other", IPv4: "10.1.0.2"}.Apply(base)
	eps := got.Networking.EndpointsConfig
	if _, ok := eps["front"]; ok || eps["back"] == nil || eps["other"].IPAMConfig.IPv4Address.String() != "10.1.0.2" {
		t.Fatalf("endpoints %+v", eps)
	}
	got = docker.ContainerSpec{Image: "x", Network: "host"}.Apply(base)
	if got.Host.NetworkMode != "host" || len(got.Networking.EndpointsConfig) != 1 {
		t.Fatalf("host mode endpoints %+v", got.Networking)
	}
	got = docker.ContainerSpec{Image: "x", Network: "container:db"}.Apply(base)
	if got.Networking != nil {
		t.Fatalf("container mode endpoints %+v", got.Networking)
	}
	// Clearing a fixed IP removes it.
	base.Networking.EndpointsConfig["front"].IPAMConfig = &network.EndpointIPAMConfig{IPv4Address: netip.MustParseAddr("10.0.0.3")}
	got = docker.ContainerSpec{Image: "x", Network: "front"}.Apply(base)
	if got.Networking.EndpointsConfig["front"].IPAMConfig != nil {
		t.Fatalf("ip kept: %+v", got.Networking.EndpointsConfig["front"].IPAMConfig)
	}
}

func TestSpecRoundTrip(t *testing.T) {
	spec := docker.ContainerSpec{
		Image: "nginx:1.27", Name: "web",
		Cmd: []string{"nginx", "-g", "daemon off;"}, Entrypoint: []string{"/docker-entrypoint.sh"},
		WorkingDir: "/srv", User: "101", Hostname: "web1", TTY: true, OpenStdin: true,
		Env:    []string{"A=1", "B=two words"},
		Labels: map[string]string{"x": "y"},
		Ports: []docker.PortBinding{
			{ContainerPort: 53, Protocol: "udp", HostPort: 5353},
			{ContainerPort: 80, Protocol: "tcp", HostPort: 8080},
			{ContainerPort: 80, Protocol: "tcp", HostIP: "127.0.0.1", HostPort: 8081},
			{ContainerPort: 443, Protocol: "tcp"},
		},
		Mounts: []docker.MountSpec{
			{Type: "bind", Source: "/srv/html", Target: "/usr/share/nginx/html", ReadOnly: true},
			{Type: "volume", Source: "logs", Target: "/var/log/nginx"},
			{Type: "tmpfs", Target: "/tmp", TmpfsSizeBytes: 64 << 20},
		},
		Network: "front", Aliases: []string{"www"}, IPv4: "172.30.0.10",
		Restart:   docker.RestartSpec{Name: "on-failure", MaxRetries: 5},
		Resources: docker.ResourceSpec{MemoryBytes: 512 << 20, MemoryReservationBytes: 256 << 20, NanoCPUs: 5e8, CPUShares: 256, PidsLimit: 200},
		CapAdd:    []string{"NET_BIND_SERVICE"}, CapDrop: []string{"ALL"},
		Devices: []docker.DeviceSpec{{HostPath: "/dev/fuse", ContainerPath: "/dev/fuse", Perms: "rwm"}},
	}
	if errs := spec.Validate(); len(errs) > 0 {
		t.Fatal(errs)
	}
	empty := docker.CreateRequest{Config: &container.Config{}, Host: &container.HostConfig{}}
	got := docker.SpecOf(spec.Apply(empty))
	if !reflect.DeepEqual(got, spec) {
		t.Fatalf("round trip\n got %+v\nwant %+v", got, spec)
	}
	// The defaults come back explicitly.
	got = docker.SpecOf(docker.ContainerSpec{Image: "x"}.Apply(empty))
	want := docker.ContainerSpec{Image: "x", Network: "bridge", Restart: docker.RestartSpec{Name: "no"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("defaults\n got %+v\nwant %+v", got, want)
	}
}

func TestSpecOfAnonymousVolume(t *testing.T) {
	name := strings.Repeat("3f", 32)
	req := docker.CreateRequest{Config: &container.Config{Image: "x"}, Host: &container.HostConfig{
		Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: name, Target: "/data"}},
	}}
	s := docker.SpecOf(req)
	if len(s.Mounts) != 1 || s.Mounts[0] != (docker.MountSpec{Type: "volume", Source: name, Target: "/data"}) {
		t.Fatalf("mounts %+v", s.Mounts)
	}
	if errs := s.Validate(); len(errs) > 0 {
		t.Fatal(errs)
	}
	again := s.Apply(req)
	if len(again.Host.Mounts) != 1 || again.Host.Mounts[0].Source != name {
		t.Fatalf("apply %+v", again.Host.Mounts)
	}
}

func TestSpecOfBindsAndNamedVolumeBinds(t *testing.T) {
	req := docker.CreateRequest{Config: &container.Config{Image: "x"}, Host: &container.HostConfig{
		Binds: []string{"/srv:/srv:ro", "named:/v", "/x:/y:rw,Z"},
	}}
	s := docker.SpecOf(req)
	want := []docker.MountSpec{
		{Type: "bind", Source: "/srv", Target: "/srv", ReadOnly: true},
		{Type: "volume", Source: "named", Target: "/v"},
		{Type: "bind", Source: "/x", Target: "/y"},
	}
	if !reflect.DeepEqual(s.Mounts, want) {
		t.Fatalf("mounts %+v", s.Mounts)
	}
	same := s.Apply(req)
	if !slices.Equal(same.Host.Binds, req.Host.Binds) {
		t.Fatalf("unchanged spec rewrote binds: %v", same.Host.Binds)
	}
	s.Mounts[2].ReadOnly = true
	got := s.Apply(req)
	if !slices.Equal(got.Host.Binds, []string{"/srv:/srv:ro", "named:/v", "/x:/y:ro,Z"}) {
		t.Fatalf("binds %v", got.Host.Binds)
	}
}

// Compose writes binds with an explicit ":rw"; a recreate (update,
// self-update) must keep them exactly.
func TestSpecApplyKeepsExplicitRW(t *testing.T) {
	binds := []string{"/d:/data:rw", "/var/run/docker.sock:/var/run/docker.sock:rw", "/s:/s"}
	req := docker.CreateRequest{Config: &container.Config{Image: "x"}, Host: &container.HostConfig{Binds: binds}}
	got := docker.SpecOf(req).Apply(req)
	if !slices.Equal(got.Host.Binds, binds) {
		t.Fatalf("binds %v", got.Host.Binds)
	}
}
