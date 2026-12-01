package e2e

import (
	"archive/tar"
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
)

// xEngine is enginetest's Engine API fake with the routes the other
// Milestone 2 features need: container create, actions, top, rename and
// remove; image list, inspect, history and build; networks and volumes
// (list, create, inspect, remove); the volume browser's helper container
// (create, attach, start, wait); and a
// console exec that behaves like a shell on a TTY (it records its input,
// echoes lines, exits on "exit" or on Ctrl-D at an empty line, and keeps
// running when the connection just closes, like a real shell whose PTY the
// engine keeps open). Everything else is proxied to the enginetest engine
// (logs, stats, events, pull, load, save, ping, info, container list and
// inspect), so those streams are enginetest's own.
type xEngine struct {
	*enginetest.Engine
	// Sock is the socket agents dial (the front of this fake).
	Sock string

	mu         sync.Mutex
	containers []enginetest.Container
	execs      map[string]*fakeExec
	helpers    map[string]*fakeHelper
	actions    []string          // "<action> <container id>", in order
	volumes    map[string]string // volume name → content of its hello.txt
	nets       map[string]string // networks created through the API: name → ID
	builds     []string          // Dockerfiles of the builds, in order
	hostFiles  map[string]string // files of the host a bind helper can read: absolute path → content
	nextID     int
	// realNames makes rename and remove change the listed containers (as
	// recreate needs); off, they are only recorded.
	realNames bool
}

// fakeExec is one console exec.
type fakeExec struct {
	container string
	running   atomic.Bool
	ended     chan struct{} // closed when the "shell" exits

	mu    sync.Mutex
	input []byte
}

func (x *fakeExec) record(b byte) {
	x.mu.Lock()
	x.input = append(x.input, b)
	x.mu.Unlock()
}

// Input is every byte the exec received on stdin.
func (x *fakeExec) Input() []byte {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]byte(nil), x.input...)
}

// fakeHelper is one volume-browser helper container.
type fakeHelper struct {
	args    []string
	volume  string
	started chan struct{}
	once    sync.Once
	exit    atomic.Int64
}

// startXEngine starts the fake with the given engine ID and containers.
func startXEngine(t *testing.T, name, engineID string, cs ...enginetest.Container) *xEngine {
	t.Helper()
	back, eng := enginetest.Start(t)
	eng.Lock()
	eng.ID, eng.Name = engineID, name
	eng.Tick = 25 * time.Millisecond
	eng.Unlock()
	eng.SetContainers(cs...)
	x := &xEngine{
		Engine: eng, containers: cs,
		execs: map[string]*fakeExec{}, helpers: map[string]*fakeHelper{},
		volumes: map[string]string{"appdata": "dp-42\n"}, nets: map[string]string{},
	}
	x.Sock = filepath.Join(enginetest.ShortTempDir(t), "x.sock")
	l, err := net.Listen("unix", x.Sock)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", "engine"
		},
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", back)
		}},
		FlushInterval: -1,
	}
	srv := &http.Server{Handler: x.handler(proxy), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	return x
}

var apiVersionPrefix = regexp.MustCompile(`^/v[0-9.]+/`)

func (x *xEngine) handler(proxy http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /containers/create", x.create)
	mux.HandleFunc("POST /containers/{id}/attach", x.attach)
	mux.HandleFunc("POST /containers/{id}/wait", x.wait)
	mux.HandleFunc("POST /containers/{id}/exec", x.execCreate)
	mux.HandleFunc("POST /containers/{id}/{action}", x.action)
	mux.HandleFunc("GET /containers/{id}/top", x.top)
	mux.HandleFunc("DELETE /containers/{id}", x.remove)
	mux.HandleFunc("POST /exec/{id}/start", x.execStart)
	mux.HandleFunc("GET /exec/{id}/json", x.execInspect)
	mux.HandleFunc("POST /exec/{id}/resize", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /images/json", x.listImages)
	mux.Handle("GET /images/get", proxy)
	mux.HandleFunc("GET /images/", x.image) // {name…}/json, {name…}/history
	mux.HandleFunc("POST /build", x.build)
	mux.HandleFunc("GET /networks", x.networks)
	mux.HandleFunc("GET /networks/{id}", x.inspectNetwork)
	mux.HandleFunc("POST /networks/create", x.createNetwork)
	mux.HandleFunc("DELETE /networks/{id}", x.removeNetwork)
	mux.HandleFunc("POST /volumes/create", x.createVolume)
	mux.HandleFunc("DELETE /volumes/{name}", x.removeVolume)
	mux.HandleFunc("GET /volumes", x.listVolumes)
	mux.HandleFunc("GET /volumes/{name}", x.inspectVolume)
	mux.Handle("/", proxy)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loc := apiVersionPrefix.FindStringIndex(r.URL.Path); loc != nil {
			r.URL.Path = r.URL.Path[loc[1]-1:]
			r.URL.RawPath = ""
		}
		mux.ServeHTTP(w, r)
	})
}

func engineJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func engineNotFound(w http.ResponseWriter, what string) {
	engineJSON(w, http.StatusNotFound, map[string]string{"message": "No such " + what})
}

// container finds a listed container by ID, name or ID prefix.
func (x *xEngine) container(ref string) (enginetest.Container, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, c := range x.containers {
		if c.ID == ref || c.Name == ref || (len(ref) >= 4 && strings.HasPrefix(c.ID, ref)) {
			return c, true
		}
	}
	return enginetest.Container{}, false
}

func (x *xEngine) helper(id string) *fakeHelper {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.helpers[id]
}

// Actions returns the container actions the engine received.
func (x *xEngine) Actions() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]string(nil), x.actions...)
}

// addContainers lists more containers (what `docker compose up` would have
// made), on this fake and on the enginetest engine behind it.
func (x *xEngine) addContainers(cs ...enginetest.Container) {
	x.mu.Lock()
	x.containers = append(x.containers, cs...)
	all := append([]enginetest.Container(nil), x.containers...)
	x.mu.Unlock()
	x.SetContainers(all...)
}

// setHostFiles sets the host files a bind helper can read.
func (x *xEngine) setHostFiles(files map[string]string) {
	x.mu.Lock()
	x.hostFiles = files
	x.mu.Unlock()
}

// Builds returns the Dockerfiles the engine built.
func (x *xEngine) Builds() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]string(nil), x.builds...)
}

// Execs returns the console execs, oldest first.
func (x *xEngine) Execs() []*fakeExec {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := make([]*fakeExec, 0, len(x.execs))
	for i := 1; i <= x.nextID; i++ {
		if e, ok := x.execs[fmt.Sprintf("%064x", i)]; ok {
			out = append(out, e)
		}
	}
	return out
}

// Helpers is the number of helper containers that exist right now.
func (x *xEngine) Helpers() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.helpers)
}

func (x *xEngine) newID() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.nextID++
	return fmt.Sprintf("%064x", x.nextID)
}

func (x *xEngine) action(w http.ResponseWriter, r *http.Request) {
	id, act := r.PathValue("id"), r.PathValue("action")
	switch act {
	case "start", "stop", "restart", "kill", "pause", "unpause", "rename":
	default:
		engineNotFound(w, "route")
		return
	}
	if h := x.helper(id); h != nil && act == "start" {
		h.once.Do(func() { close(h.started) })
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c, ok := x.container(id)
	if !ok {
		engineNotFound(w, "container")
		return
	}
	x.mu.Lock()
	x.actions = append(x.actions, act+" "+c.ID)
	if act == "rename" && x.realNames {
		x.setLocked(func(l []enginetest.Container) []enginetest.Container {
			for i := range l {
				if l[i].ID == c.ID {
					l[i].Name = r.URL.Query().Get("name")
				}
			}
			return l
		})
	}
	x.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// setLocked changes the listed containers on this fake and on the
// enginetest engine behind it; x.mu is held.
func (x *xEngine) setLocked(change func([]enginetest.Container) []enginetest.Container) {
	x.containers = change(x.containers)
	x.SetContainers(append([]enginetest.Container(nil), x.containers...)...)
}

func (x *xEngine) top(w http.ResponseWriter, r *http.Request) {
	if _, ok := x.container(r.PathValue("id")); !ok {
		engineNotFound(w, "container")
		return
	}
	engineJSON(w, 200, map[string]any{
		"Titles":    []string{"UID", "PID", "CMD"},
		"Processes": [][]string{{"root", "1", "sleep 300"}},
	})
}

func (x *xEngine) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	x.mu.Lock()
	_, helper := x.helpers[id]
	delete(x.helpers, id)
	x.mu.Unlock()
	if helper {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c, ok := x.container(id)
	if !ok {
		engineNotFound(w, "container")
		return
	}
	x.mu.Lock()
	x.actions = append(x.actions, "remove "+c.ID)
	if x.realNames {
		x.setLocked(func(l []enginetest.Container) []enginetest.Container {
			return slices.DeleteFunc(l, func(y enginetest.Container) bool { return y.ID == c.ID })
		})
	}
	x.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// create makes a volume-browser helper (attach/start/wait/remove serve
// it) or an ordinary container, which is then listed and inspected by the
// enginetest engine too.
func (x *xEngine) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Image      string
		Cmd        []string
		Labels     map[string]string
		HostConfig struct {
			Mounts []struct{ Type, Source, Target string }
		}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		engineJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	// The HostConfig is kept as sent, so inspect returns it (DeviceRequests…).
	var raw struct{ HostConfig json.RawMessage }
	_ = json.Unmarshal(body, &raw)
	if req.Labels["boxship.helper"] != "volume-browse" {
		name := r.URL.Query().Get("name")
		if name == "" {
			name = "made"
		}
		if _, exists := x.container(name); exists {
			engineJSON(w, http.StatusConflict, map[string]string{"message": "Conflict. The container name is already in use"})
			return
		}
		id := x.newID()
		x.mu.Lock()
		x.containers = append(x.containers, enginetest.Container{ID: id, Name: name, Image: req.Image, State: "created", Labels: req.Labels,
			HostConfig: raw.HostConfig})
		all := append([]enginetest.Container(nil), x.containers...)
		x.actions = append(x.actions, "create "+id)
		x.mu.Unlock()
		x.SetContainers(all...)
		engineJSON(w, http.StatusCreated, map[string]any{"Id": id, "Warnings": []string{}})
		return
	}
	if len(req.Cmd) == 0 || req.Cmd[0] != "volume-helper" {
		engineJSON(w, http.StatusBadRequest, map[string]string{"message": "a helper must run volume-helper"})
		return
	}
	h := &fakeHelper{args: req.Cmd[1:], started: make(chan struct{})}
	for _, m := range req.HostConfig.Mounts {
		if m.Target == "/v" {
			h.volume = m.Source
		}
	}
	id := x.newID()
	x.mu.Lock()
	x.helpers[id] = h
	x.mu.Unlock()
	engineJSON(w, http.StatusCreated, map[string]any{"Id": id, "Warnings": []string{}})
}

// stdFrame writes one stdcopy frame (1 = stdout, 2 = stderr).
func stdFrame(w io.Writer, stream byte, b []byte) error {
	var hdr [8]byte
	hdr[0] = stream
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(b)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}

// hijack answers 101 and returns the raw connection and its reader.
func hijack(w http.ResponseWriter, r *http.Request, contentType string) (net.Conn, *bufio.Reader, bool) {
	hj, ok := w.(http.Hijacker)
	if !ok || r.Header.Get("Upgrade") == "" {
		engineJSON(w, http.StatusBadRequest, map[string]string{"message": "upgrade required"})
		return nil, nil, false
	}
	_, _ = io.Copy(io.Discard, r.Body)
	conn, buf, err := hj.Hijack()
	if err != nil {
		return nil, nil, false
	}
	_, _ = buf.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: " + contentType +
		"\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	_ = buf.Flush()
	return conn, buf.Reader, true
}

// attach serves a helper's output once it is started: a listing of the
// volume root, or the content of hello.txt.
func (x *xEngine) attach(w http.ResponseWriter, r *http.Request) {
	h := x.helper(r.PathValue("id"))
	if h == nil {
		engineNotFound(w, "container")
		return
	}
	conn, _, ok := hijack(w, r, "application/vnd.docker.multiplexed-stream")
	if !ok {
		return
	}
	defer conn.Close()
	select {
	case <-h.started:
	case <-time.After(10 * time.Second):
		return
	}
	x.mu.Lock()
	content, exists := x.volumes[h.volume]
	bindRead := strings.HasPrefix(h.volume, "/") && len(h.args) >= 2 && h.args[0] == "read"
	file, isFile := "", false
	if bindRead {
		// A bind helper on a host folder (Adopt reads compose files).
		file, isFile = x.hostFiles[path.Join(h.volume, h.args[1])]
	}
	x.mu.Unlock()
	if bindRead {
		if !isFile {
			_ = stdFrame(conn, 2, []byte("path not found\n"))
			h.exit.Store(4)
			return
		}
		_ = stdFrame(conn, 1, fmt.Appendf(nil, "{\"size\":%d}\n%s", len(file), file))
		return
	}
	if !exists || len(h.args) < 2 {
		h.exit.Store(2)
		return
	}
	switch {
	case h.args[0] == "list" && h.args[1] == "":
		listing := map[string]any{"entries": []map[string]any{{
			"name": "hello.txt", "type": "file", "size": len(content), "mode": "-rw-r--r--",
			"modTime": time.Unix(1700000000, 0).UTC().Format(time.RFC3339),
		}}, "truncated": false}
		b, _ := json.Marshal(listing)
		_ = stdFrame(conn, 1, append(b, '\n'))
	case h.args[0] == "read" && h.args[1] == "hello.txt":
		_ = stdFrame(conn, 1, fmt.Appendf(nil, "{\"size\":%d}\n%s", len(content), content))
	default:
		_ = stdFrame(conn, 2, []byte("path not found\n"))
		h.exit.Store(4)
	}
}

func (x *xEngine) wait(w http.ResponseWriter, r *http.Request) {
	h := x.helper(r.PathValue("id"))
	if h == nil {
		engineNotFound(w, "container")
		return
	}
	engineJSON(w, 200, map[string]any{"StatusCode": h.exit.Load()})
}

func (x *xEngine) execCreate(w http.ResponseWriter, r *http.Request) {
	c, ok := x.container(r.PathValue("id"))
	if !ok {
		engineNotFound(w, "container")
		return
	}
	id := x.newID()
	x.mu.Lock()
	x.execs[id] = &fakeExec{container: c.ID, ended: make(chan struct{})}
	x.mu.Unlock()
	engineJSON(w, http.StatusCreated, map[string]string{"Id": id})
}

func (x *xEngine) exec(id string) *fakeExec {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.execs[id]
}

// execStart runs the "shell": it echoes each line (as a TTY would), and
// exits on a line "exit" or on Ctrl-D at an empty line; Ctrl-C clears the
// line. If the connection closes without either, the shell keeps running.
func (x *xEngine) execStart(w http.ResponseWriter, r *http.Request) {
	ex := x.exec(r.PathValue("id"))
	if ex == nil {
		engineNotFound(w, "exec instance")
		return
	}
	conn, rd, ok := hijack(w, r, "application/vnd.docker.raw-stream")
	if !ok {
		return
	}
	defer conn.Close()
	ex.running.Store(true)
	exit := func() {
		ex.running.Store(false)
		close(ex.ended)
	}
	in := io.MultiReader(rd, conn)
	var line []byte
	buf := make([]byte, 4096)
	for {
		n, err := in.Read(buf)
		for _, c := range buf[:n] {
			ex.record(c)
			switch c {
			case 0x03:
				line = line[:0]
				_, _ = conn.Write([]byte("^C\r\n$ "))
			case 0x04:
				if len(line) == 0 {
					exit()
					return
				}
			case '\n':
				cmd := string(line)
				line = line[:0]
				if _, werr := conn.Write([]byte(cmd + "\r\n$ ")); werr != nil {
					return
				}
				if cmd == "exit" {
					exit()
					return
				}
			default:
				line = append(line, c)
			}
		}
		if err != nil {
			return // connection gone, shell still "running"
		}
	}
}

func (x *xEngine) execInspect(w http.ResponseWriter, r *http.Request) {
	ex := x.exec(r.PathValue("id"))
	if ex == nil {
		engineNotFound(w, "exec instance")
		return
	}
	engineJSON(w, 200, map[string]any{"ID": r.PathValue("id"), "Running": ex.running.Load(), "ExitCode": 0,
		"ContainerID": ex.container, "Pid": 0})
}

// fakeImageID is the only image the fake has (enginetest's containers use it).
var fakeImageID = "sha256:" + strings.Repeat("b", 64)

func (x *xEngine) listImages(w http.ResponseWriter, _ *http.Request) {
	engineJSON(w, 200, []map[string]any{{
		"Id": fakeImageID, "RepoTags": []string{"nginx:latest"}, "RepoDigests": []string{},
		"Created": 1700000000, "Size": 1000, "SharedSize": -1, "Labels": map[string]string{}, "Containers": 1,
		"ParentId": "",
	}})
}

// image serves /images/{name…}/json and /images/{name…}/history.
func (x *xEngine) image(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/images/")
	switch {
	case strings.HasSuffix(rest, "/json"):
		// Every name is the one image (a pull of any ref "lands" on it).
		engineJSON(w, 200, map[string]any{
			"Id": fakeImageID, "RepoTags": []string{"nginx:latest"}, "RepoDigests": []string{}, "Created": "2024-01-01T00:00:00Z",
			"Size": 1000, "Os": "linux", "Architecture": "amd64", "Config": map[string]any{"Cmd": []string{"sh"}},
		})
	case strings.HasSuffix(rest, "/history"):
		engineJSON(w, 200, []map[string]any{{
			"Id": fakeImageID, "Created": 1700000000, "CreatedBy": "/bin/sh -c #(nop) CMD [\"sh\"]",
			"Tags": []string{"nginx:latest"}, "Size": 0, "Comment": "",
		}})
	default:
		engineNotFound(w, "image")
	}
}

// build reads the context tar and answers like the classic builder.
func (x *xEngine) build(w http.ResponseWriter, r *http.Request) {
	tr := tar.NewReader(r.Body)
	dockerfile := ""
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			engineJSON(w, http.StatusBadRequest, map[string]string{"message": "bad build context: " + err.Error()})
			return
		}
		if hdr.Name == "Dockerfile" {
			b, _ := io.ReadAll(io.LimitReader(tr, 1<<20))
			dockerfile = string(b)
		}
	}
	if dockerfile == "" {
		engineJSON(w, http.StatusBadRequest, map[string]string{"message": "Cannot locate specified Dockerfile: Dockerfile"})
		return
	}
	x.mu.Lock()
	x.builds = append(x.builds, dockerfile)
	n := len(x.builds)
	x.mu.Unlock()
	id := fmt.Sprintf("sha256:%064x", 0xb0000+n)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	_ = enc.Encode(map[string]string{"stream": "Step 1/1 : " + strings.TrimSpace(dockerfile) + "\n"})
	_ = enc.Encode(map[string]any{"aux": map[string]string{"ID": id}})
	_ = enc.Encode(map[string]string{"stream": "Successfully built " + id[7:19] + "\n"})
	for _, t := range r.URL.Query()["t"] {
		_ = enc.Encode(map[string]string{"stream": "Successfully tagged " + t + "\n"})
	}
}

func networkJSON(name, id string) map[string]any {
	return map[string]any{
		"Name": name, "Id": id, "Created": "2024-01-01T00:00:00Z", "Scope": "local",
		"Driver": "bridge", "EnableIPv6": false, "Internal": false, "Attachable": false, "Ingress": false,
		"IPAM":       map[string]any{"Driver": "default", "Config": []map[string]string{{"Subnet": "172.17.0.0/16", "Gateway": "172.17.0.1"}}},
		"Containers": map[string]any{}, "Options": map[string]string{}, "Labels": map[string]string{},
	}
}

// network finds a network by ID, ID prefix or name: "bridge" plus the
// ones created through the API.
func (x *xEngine) network(ref string) (name, id string, ok bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	all := map[string]string{"bridge": strings.Repeat("c", 64)}
	for n, i := range x.nets {
		all[n] = i
	}
	for n, i := range all {
		if ref == n || ref == i || (len(ref) >= 4 && strings.HasPrefix(i, ref)) {
			return n, i, true
		}
	}
	return "", "", false
}

func (x *xEngine) networks(w http.ResponseWriter, _ *http.Request) {
	x.mu.Lock()
	out := []map[string]any{networkJSON("bridge", strings.Repeat("c", 64))}
	for n, id := range x.nets {
		out = append(out, networkJSON(n, id))
	}
	x.mu.Unlock()
	engineJSON(w, 200, out)
}

func (x *xEngine) inspectNetwork(w http.ResponseWriter, r *http.Request) {
	name, id, ok := x.network(r.PathValue("id"))
	if !ok {
		engineNotFound(w, "network")
		return
	}
	engineJSON(w, 200, networkJSON(name, id))
}

func (x *xEngine) createNetwork(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Name == "" {
		engineJSON(w, http.StatusBadRequest, map[string]string{"message": "bad network create"})
		return
	}
	if _, _, exists := x.network(req.Name); exists {
		engineJSON(w, http.StatusConflict, map[string]string{"message": "network with name " + req.Name + " already exists"})
		return
	}
	id := x.newID()
	x.mu.Lock()
	x.nets[req.Name] = id
	x.mu.Unlock()
	engineJSON(w, http.StatusCreated, map[string]any{"Id": id})
}

func (x *xEngine) removeNetwork(w http.ResponseWriter, r *http.Request) {
	name, _, ok := x.network(r.PathValue("id"))
	if !ok {
		engineNotFound(w, "network")
		return
	}
	if name == "bridge" {
		engineJSON(w, http.StatusForbidden, map[string]string{"message": "bridge is a pre-defined network and cannot be removed"})
		return
	}
	x.mu.Lock()
	delete(x.nets, name)
	x.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (x *xEngine) createVolume(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Name == "" {
		engineJSON(w, http.StatusBadRequest, map[string]string{"message": "bad volume create"})
		return
	}
	x.mu.Lock()
	if _, ok := x.volumes[req.Name]; !ok {
		x.volumes[req.Name] = ""
	}
	x.mu.Unlock()
	engineJSON(w, http.StatusCreated, volumeJSON(req.Name))
}

func (x *xEngine) removeVolume(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	x.mu.Lock()
	_, ok := x.volumes[name]
	delete(x.volumes, name)
	x.mu.Unlock()
	if !ok {
		engineNotFound(w, "volume")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func volumeJSON(name string) map[string]any {
	return map[string]any{"Name": name, "Driver": "local", "Mountpoint": "/var/lib/docker/volumes/" + name + "/_data",
		"CreatedAt": "2024-01-01T00:00:00Z", "Labels": map[string]string{}, "Scope": "local", "Options": map[string]string{}}
}

func (x *xEngine) listVolumes(w http.ResponseWriter, _ *http.Request) {
	x.mu.Lock()
	vols := make([]map[string]any, 0, len(x.volumes))
	for name := range x.volumes {
		vols = append(vols, volumeJSON(name))
	}
	x.mu.Unlock()
	engineJSON(w, 200, map[string]any{"Volumes": vols, "Warnings": []string{}})
}

func (x *xEngine) inspectVolume(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	x.mu.Lock()
	_, ok := x.volumes[name]
	x.mu.Unlock()
	if !ok {
		engineNotFound(w, "volume")
		return
	}
	engineJSON(w, 200, volumeJSON(name))
}
