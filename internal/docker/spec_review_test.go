package docker_test

import (
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// Regression tests for the review of the spec model.

func TestSpecApplyKeepsHostPortRanges(t *testing.T) {
	p80 := network.MustParsePort("80/tcp")
	p443 := network.MustParsePort("443/tcp")
	base := docker.CreateRequest{
		Config: &container.Config{Image: "nginx"},
		Host: &container.HostConfig{PortBindings: network.PortMap{
			p80:  {{HostPort: "8000-8010"}},
			p443: {{HostPort: "8443"}},
		}},
	}
	// A no-change edit keeps the range the form cannot show.
	got := docker.SpecOf(base).Apply(base)
	if b := got.Host.PortBindings[p80]; len(b) != 1 || b[0].HostPort != "8000-8010" {
		t.Fatalf("range lost: %+v", got.Host.PortBindings)
	}
	if b := got.Host.PortBindings[p443]; len(b) != 1 || b[0].HostPort != "8443" {
		t.Fatalf("443: %+v", got.Host.PortBindings)
	}
	// Removing the modelled port in the form removes only that one.
	s := docker.SpecOf(base)
	s.Ports = nil
	got = s.Apply(base)
	if len(got.Host.PortBindings) != 1 || got.Host.PortBindings[p80][0].HostPort != "8000-8010" {
		t.Fatalf("bindings %+v", got.Host.PortBindings)
	}
}

func TestSpecApplyContainerNetworkClearsPorts(t *testing.T) {
	p80 := network.MustParsePort("80/tcp")
	base := docker.CreateRequest{
		Config: &container.Config{Image: "nginx", ExposedPorts: network.PortSet{p80: {}}},
		Host: &container.HostConfig{NetworkMode: "container:vpn", PublishAllPorts: true,
			PortBindings: network.PortMap{p80: {{HostPort: "8000-8010"}}}},
	}
	s := docker.SpecOf(base)
	if errs := s.Validate(); len(errs) != 0 {
		t.Fatalf("a no-change edit must validate: %v", errs)
	}
	got := s.Apply(base)
	if got.Config.ExposedPorts != nil || got.Host.PortBindings != nil || got.Host.PublishAllPorts {
		t.Fatalf("ports kept with container: mode: %+v %+v", got.Config.ExposedPorts, got.Host.PortBindings)
	}
	// Switching an existing container to container: mode clears them too.
	base.Host.NetworkMode = "bridge"
	s = docker.SpecOf(base)
	s.Network = "container:vpn"
	if got = s.Apply(base); got.Config.ExposedPorts != nil || got.Host.PortBindings != nil {
		t.Fatalf("switch kept ports: %+v", got.Host.PortBindings)
	}
	// Ports in the form with container: mode are a field error.
	s.Ports = []docker.PortBinding{{ContainerPort: 80}}
	if errs := s.Validate(); len(errs) == 0 || errs[0].Field != "ports" {
		t.Fatalf("errors %v", errs)
	}
}

func TestSpecApplyMemorySwap(t *testing.T) {
	cases := []struct {
		name               string
		oldMem, oldSwap    int64
		newMem, wantedSwap int64
	}{
		{"no swap stays no swap", 512, 512, 1024, 1024},
		{"unlimited swap kept", 512, -1, 1024, -1},
		{"large swap kept", 512, 4096, 1024, 4096},
		{"too small swap reset", 512, 1024, 2048, 0},
		{"memory removed", 512, 1024, 0, 0},
		{"unchanged memory keeps swap", 512, 2048, 512, 2048},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := docker.CreateRequest{Config: &container.Config{Image: "x"},
				Host: &container.HostConfig{Resources: container.Resources{Memory: c.oldMem, MemorySwap: c.oldSwap}}}
			s := docker.SpecOf(base)
			s.Resources.MemoryBytes = c.newMem
			if got := s.Apply(base).Host.MemorySwap; got != c.wantedSwap {
				t.Fatalf("swap %d, want %d", got, c.wantedSwap)
			}
		})
	}
}

func TestSpecApplyKeepsUnlimitedPids(t *testing.T) {
	unlimited := int64(-1)
	base := docker.CreateRequest{Config: &container.Config{Image: "x"},
		Host: &container.HostConfig{Resources: container.Resources{PidsLimit: &unlimited}}}
	got := docker.SpecOf(base).Apply(base)
	if got.Host.PidsLimit == nil || *got.Host.PidsLimit != -1 {
		t.Fatalf("pids %v", got.Host.PidsLimit)
	}
	limited := int64(100)
	base.Host.PidsLimit = &limited
	s := docker.SpecOf(base)
	s.Resources.PidsLimit = 0 // cleared in the form
	if got := s.Apply(base); got.Host.PidsLimit != nil {
		t.Fatalf("pids %v", *got.Host.PidsLimit)
	}
}

func TestSpecValidateRejectsColonInBindPaths(t *testing.T) {
	for _, m := range []docker.MountSpec{
		{Type: "bind", Source: "/srv/a:b", Target: "/data"},
		{Type: "bind", Source: "/srv", Target: "/data:ro"},
		{Type: "volume", Source: "v", Target: "/x:y"},
	} {
		s := docker.ContainerSpec{Image: "nginx", Mounts: []docker.MountSpec{m}}
		if errs := s.Validate(); len(errs) == 0 || errs[0].Message != "path must not contain ':'" {
			t.Fatalf("%+v: errors %v", m, errs)
		}
	}
}
