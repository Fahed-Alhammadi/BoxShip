package docker_test

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

var selfID = strings.Repeat("3f", 32)

// A Docker container on cgroup v2 / overlay2: the hostname, hosts and
// resolv.conf files are bind mounts out of /var/lib/docker/containers/<id>/.
var dockerMountinfo = `1093 942 0:118 / / rw,relatime master:350 - overlay overlay rw,lowerdir=/var/lib/docker/overlay2/l/X:/var/lib/docker/overlay2/l/Y,upperdir=/var/lib/docker/overlay2/abc/diff
1094 1093 0:121 / /proc rw,nosuid,nodev,noexec,relatime - proc proc rw
1100 1093 254:1 /docker/containers/` + selfID + `/resolv.conf /etc/resolv.conf rw,relatime - ext4 /dev/vda1 rw
1101 1093 254:1 /docker/containers/` + selfID + `/hostname /etc/hostname rw,relatime - ext4 /dev/vda1 rw
1102 1093 254:1 /docker/containers/` + selfID + `/hosts /etc/hosts rw,relatime - ext4 /dev/vda1 rw
1103 1093 254:1 /docker/volumes/dp-data/_data /data rw,relatime master:1 - ext4 /dev/vda1 rw
`

// Podman keeps these files under overlay-containers/<id>/userdata, which
// must not match.
var podmanMountinfo = `600 500 0:50 / / rw - overlay overlay rw
601 600 0:51 /containers/storage/overlay-containers/` + selfID + `/userdata/hostname /etc/hostname rw - tmpfs tmpfs rw
`

func fsWith(mountinfo string) fstest.MapFS {
	return fstest.MapFS{"proc/self/mountinfo": {Data: []byte(mountinfo)}}
}

func TestSelfFromMountinfo(t *testing.T) {
	f := &dockertest.FakeAPI{}
	f.AddContainer(dockertest.Container{ID: selfID, Name: "boxship"})
	if got := docker.SelfContainerID(context.Background(), fsWith(dockerMountinfo), f); got != selfID {
		t.Fatalf("docker fixture: got %q", got)
	}
	if got := docker.SelfContainerID(context.Background(), fsWith(podmanMountinfo), f); got != "" {
		t.Fatalf("podman fixture: got %q", got)
	}
	if got := docker.SelfContainerID(context.Background(), fstest.MapFS{}, f); got != "" {
		t.Fatalf("no mountinfo: got %q", got)
	}
}

func TestSelfNotConfirmedByEngine(t *testing.T) {
	f := &dockertest.FakeAPI{}
	f.AddContainer(dockertest.Container{Name: "something-else"})
	if got := docker.SelfContainerID(context.Background(), fsWith(dockerMountinfo), f); got != "" {
		t.Fatalf("got %q, want \"\"", got)
	}
}
