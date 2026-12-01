package stacks

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// configPrefix names the per-run DOCKER_CONFIG folders in the temp dir.
const configPrefix = "boxship-compose-"

// dockerHubKey is the key docker's config.json uses for Docker Hub.
const dockerHubKey = "https://index.docker.io/v1/"

// newDockerConfig creates a fresh 0700 folder under base (the container's
// /tmp tmpfs) holding a config.json (0600) with exactly auths as its
// registry logins. The caller removes the folder when the run ends, whatever
// happens (see removeDockerConfig). The folder doubles as HOME, so the CLI
// never reads another config.
func newDockerConfig(base string, auths Auths) (string, error) {
	type entry struct {
		Auth string `json:"auth"`
	}
	file := struct {
		Auths map[string]entry `json:"auths"`
	}{Auths: map[string]entry{}}
	for addr, a := range auths {
		if !validRegistryKey(addr) {
			return "", fmt.Errorf("invalid registry address %q", addr)
		}
		key := addr
		if addr == "docker.io" {
			key = dockerHubKey
		}
		file.Auths[key] = entry{Auth: base64.StdEncoding.EncodeToString([]byte(a.Username + ":" + a.Password))}
	}
	data, err := json.Marshal(file)
	if err != nil {
		return "", err
	}
	d, err := os.MkdirTemp(base, configPrefix+strconv.Itoa(os.Getpid())+"-")
	if err != nil {
		return "", fmt.Errorf("create the registry login folder: %w", err)
	}
	if err := os.Chmod(d, 0o700); err != nil {
		_ = os.RemoveAll(d)
		return "", err
	}
	if err := os.WriteFile(filepath.Join(d, "config.json"), data, 0o600); err != nil {
		_ = os.RemoveAll(d)
		return "", fmt.Errorf("write the registry logins: %w", err)
	}
	return d, nil
}

// validRegistryKey: "docker.io", "ghcr.io" or host[:port], short and plain.
func validRegistryKey(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for _, r := range s {
		if r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(".-:[]", r)) {
			return false
		}
	}
	return true
}

// sweepDockerConfigs removes per-run folders a crashed earlier process left
// in base. A folder is named boxship-compose-<pid>-<random> after the process
// that made it: one of another live process is kept (a second runner on the
// same temp dir); one of a dead process goes. A folder of this process's own
// PID (in a container the PID repeats after a restart) or without a PID goes
// only when it is older than started.
func sweepDockerConfigs(base string, started time.Time) (n int) {
	es, err := os.ReadDir(base)
	if err != nil {
		return 0
	}
	self := os.Getpid()
	for _, e := range es {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), configPrefix) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		pid, hasPID := ownerPID(e.Name())
		switch {
		case hasPID && pid != self && pidAlive(pid):
			continue
		case (!hasPID || pid == self) && !fi.ModTime().Before(started):
			continue
		}
		if os.RemoveAll(filepath.Join(base, e.Name())) == nil {
			n++
		}
	}
	return n
}

// ownerPID reads the PID in a per-run folder's name.
func ownerPID(name string) (int, bool) {
	rest := strings.TrimPrefix(name, configPrefix)
	p, _, ok := strings.Cut(rest, "-")
	if !ok {
		return 0, false
	}
	pid, err := strconv.Atoi(p)
	return pid, err == nil && pid > 0
}
