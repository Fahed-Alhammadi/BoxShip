package agent

import (
	"encoding/json"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// /agent/v1/info reports the Docker socket's group (socketGid, Milestone
// 6): the server adds it to the updater helper so a group-owned socket
// works. 0 means unknown (TCP engine, missing socket).
func TestAgentInfoSocketGID(t *testing.T) {
	dir, err := os.MkdirTemp("", "dp")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fi, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	wantGID := int(fi.Sys().(*syscall.Stat_t).Gid)

	cases := []struct {
		host string
		want int
	}{
		{"unix://" + sock, wantGID},
		{"unix://" + filepath.Join(dir, "missing.sock"), 0},
		{"tcp://127.0.0.1:2375", 0},
		{"", 0},
	}
	for _, c := range cases {
		st := newInfoState(time.Now(), nil)
		st.setDockerHost(c.host)
		rec := httptest.NewRecorder()
		apiHandler(st, nil, nil).ServeHTTP(rec, httptest.NewRequest("GET", "/agent/v1/info", nil))
		var info Info
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		if info.SocketGID != c.want {
			t.Errorf("%q: socketGid %d, want %d", c.host, info.SocketGID, c.want)
		}
		var raw map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &raw)
		if _, ok := raw["socketGid"]; !ok {
			t.Errorf("%q: socketGid missing from %s", c.host, rec.Body)
		}
	}
}

// Without setDockerHost the agent reads BOXSHIP_DOCKER_HOST like LoadConfig.
func TestAgentInfoSocketFromEnv(t *testing.T) {
	t.Setenv("BOXSHIP_DOCKER_HOST", "tcp://127.0.0.1:2375")
	if got := newInfoState(time.Now(), nil).get().SocketGID; got != 0 {
		t.Fatalf("tcp engine: socketGid %d", got)
	}
	if got := envDockerHost(func(string) string { return "" }); got != DefaultDockerHost {
		t.Fatalf("default %q", got)
	}
	if got := envDockerHost(func(string) string { return " unix:///x.sock " }); got != "unix:///x.sock" {
		t.Fatalf("trimmed %q", got)
	}
}
