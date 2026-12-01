package docker

import (
	"bufio"
	"context"
	"io/fs"
	"regexp"
)

// containerPathID finds a container ID in the bind-mount sources Docker gives
// every container (/var/lib/docker/containers/<id>/hostname, …/hosts,
// …/resolv.conf), as they appear in /proc/self/mountinfo.
var containerPathID = regexp.MustCompile(`/containers/([0-9a-f]{64})/`)

// maxMountinfoCandidates bounds how many IDs are checked with the engine.
const maxMountinfoCandidates = 8

// SelfContainerID returns the 64-hex ID of the container this process runs
// in, or "" when it is not in a container (or the engine cannot confirm it).
// It reads proc/self/mountinfo from fsys (os.DirFS("/") in production) and
// confirms each candidate with InspectContainer, so a stray path cannot make
// BoxShip protect the wrong container.
func SelfContainerID(ctx context.Context, fsys fs.FS, api API) string {
	f, err := fsys.Open("proc/self/mountinfo")
	if err != nil {
		return ""
	}
	defer f.Close()
	var candidates []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() && len(candidates) < maxMountinfoCandidates {
		for _, m := range containerPathID.FindAllStringSubmatch(sc.Text(), -1) {
			if id := m[1]; !seen[id] {
				seen[id] = true
				candidates = append(candidates, id)
			}
		}
	}
	for _, id := range candidates {
		d, err := api.InspectContainer(ctx, id)
		if err == nil && d.Summary.ID == id {
			return id
		}
	}
	return ""
}
