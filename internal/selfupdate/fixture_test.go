package selfupdate

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// Fixture shared by the B3 tests: a BoxShip container (compose
// managed, hardened) on the image b3OldID, and a newer image b3NewID.
const (
	b3Ref     = "ghcr.io/fahed-alhammadi/boxship:latest"
	b3Repo    = "ghcr.io/fahed-alhammadi/boxship"
	b3Source  = "https://github.com/Fahed-Alhammadi/BoxShip"
	b3Job     = "00112233445566ff"
	b3Socket  = "/var/run/docker.sock"
	b3HostSoc = "/run/user-docker/docker.sock" // the socket's path on the host
)

var (
	b3OldID     = "sha256:" + strings.Repeat("a", 64)
	b3NewID     = "sha256:" + strings.Repeat("b", 64)
	b3OldDigest = "sha256:" + strings.Repeat("1", 64)
	b3NewDigest = "sha256:" + strings.Repeat("2", 64)
	b3Target    = strings.Repeat("c", 64)
)

// b3Labels are a BoxShip image's labels.
func b3Labels(version string) map[string]string {
	return map[string]string{
		LabelImageTitle: ImageTitle, LabelImageSource: b3Source, LabelImageVersion: version,
	}
}

// b3Engine returns a fake engine with the BoxShip container b3Target
// running b3OldID (tagged b3Ref, with the repo digest b3OldDigest) and the
// image b3NewID (version newVersion, repo digest b3NewDigest) on the host.
func b3Engine(t *testing.T, newVersion string) *dockertest.FakeAPI {
	t.Helper()
	f := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0"}}
	f.AddImage(dockertest.Image{ID: b3OldID, RepoTags: []string{b3Ref}, RepoDigests: []string{b3Repo + "@" + b3OldDigest},
		Labels: b3Labels("1.0.0")})
	f.AddImage(dockertest.Image{ID: b3NewID, RepoDigests: []string{b3Repo + "@" + b3NewDigest}, Labels: b3Labels(newVersion)})
	f.ImageConfigs = map[string]*container.Config{
		b3OldID: {Env: []string{"BOXSHIP_LISTEN=:8080", "BOXSHIP_DOCKER_HOST=unix://" + b3Socket}, Labels: b3Labels("1.0.0"),
			Entrypoint: []string{"/usr/local/bin/entrypoint.sh"}, Cmd: []string{"server"}},
	}
	f.AddContainer(b3Container(b3Target, "boxship", b3OldID))
	return f
}

// b3Container is a hardened, compose-managed BoxShip container.
func b3Container(id, name, image string) dockertest.Container {
	labels := map[string]string{
		"com.docker.compose.project": "dp", "com.docker.compose.service": "boxship",
		"com.docker.compose.container-number": "1", "com.docker.compose.config-hash": "abc123",
		ComposeImageLabel: image,
	}
	pids := int64(256)
	return dockertest.Container{
		ID: id, Name: name, Image: b3Ref, ImageID: image, State: "running", Created: time.Now(),
		Labels: labels,
		Mounts: []docker.MountPoint{
			{Type: "bind", Source: b3HostSoc, Destination: b3Socket, RW: true},
			{Type: "volume", Name: "dp_data", Source: "/var/lib/docker/volumes/dp_data/_data", Destination: "/data", RW: true},
		},
		Req: docker.CreateRequest{
			Config: &container.Config{
				Image: b3Ref, Env: []string{"BOXSHIP_LISTEN=:8080", "BOXSHIP_DOCKER_HOST=unix://" + b3Socket, "PUID=1234", "PGID=1234"},
				Labels: labels, Entrypoint: []string{"/usr/local/bin/entrypoint.sh"}, Cmd: []string{"server"},
			},
			Host: &container.HostConfig{
				ReadonlyRootfs: true, CapDrop: []string{"ALL"}, CapAdd: []string{"CHOWN", "SETUID", "SETGID"},
				SecurityOpt: []string{"no-new-privileges:true"}, NetworkMode: "dp_default",
				RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
				Mounts: []mount.Mount{
					{Type: mount.TypeBind, Source: b3HostSoc, Target: b3Socket},
					{Type: mount.TypeVolume, Source: "dp_data", Target: "/data"},
				},
				PortBindings: network.PortMap{
					network.MustParsePort("8080/tcp"): {{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: "8080"}},
				},
				Resources: container.Resources{PidsLimit: &pids},
			},
			Networking: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
				"dp_default": {Aliases: []string{"boxship"}},
			}},
		},
	}
}

// b3Args are valid helper arguments for the fixture.
func b3Args(kind string) Args {
	return Args{
		Kind: kind, Target: b3Target, OldImage: b3OldID, NewImage: b3NewID, Ref: b3Ref,
		RollbackTag: "boxship-rollback:" + kind, Job: b3Job, Timeout: 30 * time.Second,
	}
}

// b3Fast shortens the helper's timings for one test.
func b3Fast(t *testing.T) {
	t.Helper()
	oldDelay, oldPoll := helperStartDelay, helperHealthPoll
	helperStartDelay, helperHealthPoll = 0, time.Millisecond
	t.Cleanup(func() { helperStartDelay, helperHealthPoll = oldDelay, oldPoll })
}
