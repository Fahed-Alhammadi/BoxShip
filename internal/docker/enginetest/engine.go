// Package enginetest is a minimal Docker Engine API served over HTTP on a
// unix socket. Unlike dockertest (a Go-level fake of docker.API) it lets the
// real SDK client run, directly or through an agent tunnel, so every kind of
// stream is exercised: chunked logs and stats, the event stream, NDJSON
// pulls, uploads (load), downloads (save) and hijacked exec sessions.
package enginetest

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// APIVersion is what /_ping and /version report.
const APIVersion = "1.47"

// Container is one container the fake lists and inspects.
type Container struct {
	ID     string // 64 hex
	Name   string // without "/"
	Image  string
	State  string // "running", "exited"…
	Labels map[string]string
	// HostConfig is returned by inspect as is (nil: an empty object). A
	// fake that creates containers stores the create request's HostConfig
	// here, so DeviceRequests and the rest round-trip.
	HostConfig json.RawMessage

	// Milestone 6. ImageID is what list and inspect report ("" = "sha256:"
	// + 64×"b"); Health ("" = no health check), RestartCount and ExitCode
	// are reported by inspect. Config is the create request's Config (nil:
	// built from Image and Labels).
	ImageID      string
	Health       string
	RestartCount int
	ExitCode     int
	Config       json.RawMessage
}

// imageID is the container's image ID as reported.
func (c Container) imageID() string {
	if c.ImageID != "" {
		return c.ImageID
	}
	return "sha256:" + strings.Repeat("b", 64)
}

// StatsCounters script one stats record (cumulative counters).
type StatsCounters struct {
	CPUTotal, SystemTotal uint64 // ns
	OnlineCPUs            int
	MemUsage, MemLimit    uint64
	InactiveFile          uint64 // cgroup v2 "inactive_file"; subtracted from usage by the client
	NetRx, NetTx          uint64
	BlockRead, BlockWrite uint64
}

// Engine is the fake's state. Set fields before the first request or under
// Lock; the counters are safe to read at any time.
type Engine struct {
	// ID is the engine ID reported by /info (same-engine detection).
	ID   string
	Name string

	mu         sync.Mutex
	containers []Container
	// ListPadding adds a label of this many bytes to every /containers/json
	// item (response-cap tests).
	ListPadding int
	// SaveSize is how many bytes /images/get returns.
	SaveSize int64
	// Tick is the interval of streamed log lines, stats and events.
	Tick time.Duration

	// Runtimes, DefaultRuntime and CDIDevices are reported by /info
	// (Milestone 5 GPU detection). nil Runtimes reports just "runc".
	Runtimes       []string
	DefaultRuntime string
	CDIDevices     []string
	// StatsOnce scripts the records of GET /containers/{id}/stats with
	// stream=false, by container ID or name: each request returns the next
	// record, the last one repeats. Unscripted containers get generated
	// counters that grow with every request.
	StatsOnce     map[string][]StatsCounters
	statsOnceNext map[string]int
	statsQueries  []string

	loadedSHA   string
	loadedBytes int64
	execs       map[string]*execState

	// RefuseLogins makes POST /auth answer 401 like a registry that
	// rejects the credentials.
	RefuseLogins bool
	logins       []Auth
	buildAuths   []map[string]Auth
	pullAuths    []string

	// Milestone 6 (updates.go): scripted distribution answers, images,
	// exec exit codes and container logs, and what was asked.
	Distribution   map[string]DistributionAnswer
	RegistryImages map[string]Image
	ExecExit       map[string]int
	Logs           map[string]string
	images         []Image
	distCalls      []DistCall
	pulls          []string
	tags           []string

	openConns   atomic.Int64
	ExecStarted atomic.Int64
	Requests    atomic.Int64
}

type execState struct {
	running atomic.Bool
	exit    int
	cmd     []string
}

// Lock and Unlock guard the exported settings and containers.
func (e *Engine) Lock()   { e.mu.Lock() }
func (e *Engine) Unlock() { e.mu.Unlock() }

// SetContainers replaces the container list.
func (e *Engine) SetContainers(cs ...Container) {
	e.mu.Lock()
	e.containers = cs
	e.mu.Unlock()
}

// OpenConns is the number of client connections open right now.
func (e *Engine) OpenConns() int64 { return e.openConns.Load() }

// Loaded returns the SHA-256 (hex) and size of the last /images/load body.
func (e *Engine) Loaded() (sha string, n int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.loadedSHA, e.loadedBytes
}

// SaveData is the deterministic content /images/get returns (n bytes).
func SaveData(n int64) io.Reader { return io.LimitReader(&pattern{}, n) }

type pattern struct{ off int64 }

func (p *pattern) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = byte((p.off + int64(i)) % 251)
	}
	p.off += int64(len(b))
	return len(b), nil
}

// ShortTempDir is a temp dir with a short path (macOS limits unix socket
// paths to about 104 bytes, which t.TempDir() can exceed).
func ShortTempDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// Start serves a new engine on a unix socket and returns the socket path.
// It has one running container "web" (ID "a1"×32); everything stops at test
// cleanup.
func Start(t testing.TB) (sock string, e *Engine) {
	t.Helper()
	sock = filepath.Join(ShortTempDir(t), "e.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	e = &Engine{
		ID:   "ENGINE-" + strings.Repeat("A", 8),
		Name: "fake-engine",
		Tick: 20 * time.Millisecond,
		containers: []Container{{
			ID: strings.Repeat("a1", 32), Name: "web", Image: "nginx:latest", State: "running",
			Labels: map[string]string{},
		}},
		SaveSize: 1 << 20,
		execs:    map[string]*execState{},
	}
	srv := &http.Server{
		Handler:           e.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ConnState: func(_ net.Conn, s http.ConnState) {
			switch s {
			case http.StateNew:
				e.openConns.Add(1)
			case http.StateClosed, http.StateHijacked:
				e.openConns.Add(-1)
			}
		},
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	return sock, e
}

var versionPrefix = regexp.MustCompile(`^/v[0-9.]+/`)

func (e *Engine) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", e.ping)
	mux.HandleFunc("GET /version", e.version)
	mux.HandleFunc("GET /info", e.info)
	mux.HandleFunc("GET /containers/json", e.listContainers)
	mux.HandleFunc("GET /containers/{id}/json", e.inspectContainer)
	mux.HandleFunc("GET /containers/{id}/logs", e.logs)
	mux.HandleFunc("GET /containers/{id}/stats", e.stats)
	mux.HandleFunc("POST /containers/{id}/exec", e.execCreate)
	mux.HandleFunc("POST /exec/{id}/start", e.execStart)
	mux.HandleFunc("GET /exec/{id}/json", e.execInspect)
	mux.HandleFunc("POST /exec/{id}/resize", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /events", e.events)
	mux.HandleFunc("POST /images/create", e.pull)
	mux.HandleFunc("POST /images/load", e.load)
	mux.HandleFunc("GET /images/get", e.save)
	mux.HandleFunc("POST /auth", e.auth)
	mux.HandleFunc("POST /build", e.build)
	e.updateRoutes(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.Requests.Add(1)
		if loc := versionPrefix.FindStringIndex(r.URL.Path); loc != nil {
			r.URL.Path = r.URL.Path[loc[1]-1:]
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func notFound(w http.ResponseWriter, what string) {
	writeJSON(w, http.StatusNotFound, map[string]string{"message": "No such " + what})
}

func (e *Engine) ping(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Api-Version", APIVersion)
	w.Header().Set("Ostype", "linux")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("OK"))
}

func (e *Engine) version(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"Version": "27.0.0-fake", "ApiVersion": APIVersion, "MinAPIVersion": "1.24",
		"Os": "linux", "Arch": "amd64", "KernelVersion": "6.0"})
}

func (e *Engine) info(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	n := len(e.containers)
	runtimes := map[string]any{"runc": map[string]any{"path": "runc"}}
	if e.Runtimes != nil {
		runtimes = map[string]any{}
		for _, r := range e.Runtimes {
			runtimes[r] = map[string]any{"path": r}
		}
	}
	defRuntime := e.DefaultRuntime
	if defRuntime == "" {
		defRuntime = "runc"
	}
	devices := []map[string]string{}
	for _, d := range e.CDIDevices {
		devices = append(devices, map[string]string{"Source": "cdi", "ID": d})
	}
	e.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ID": e.ID, "Name": e.Name, "Containers": n, "ContainersRunning": n,
		"ServerVersion": "27.0.0-fake", "OperatingSystem": "FakeOS", "OSType": "linux", "Architecture": "x86_64",
		"NCPU": 2, "MemTotal": 1 << 30, "DockerRootDir": "/var/lib/docker",
		"Runtimes": runtimes, "DefaultRuntime": defRuntime, "DiscoveredDevices": devices})
}

// StatsQueries returns the raw query strings of every stats request.
func (e *Engine) StatsQueries() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.statsQueries...)
}

// nextStatsOnce returns the next scripted (or generated) one-shot record
// for container c.
func (e *Engine) nextStatsOnce(c Container) StatsCounters {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.statsOnceNext == nil {
		e.statsOnceNext = map[string]int{}
	}
	key := c.ID
	if _, ok := e.StatsOnce[key]; !ok {
		key = c.Name
	}
	n := e.statsOnceNext[key]
	e.statsOnceNext[key] = n + 1
	if script := e.StatsOnce[key]; len(script) > 0 {
		return script[min(n, len(script)-1)]
	}
	k := uint64(n + 1)
	return StatsCounters{
		CPUTotal: 1_000_000 * k, SystemTotal: 100_000_000 * k, OnlineCPUs: 2,
		MemUsage: 1 << 20, MemLimit: 1 << 30, NetRx: 1000 * k, NetTx: 500 * k, BlockRead: 4096 * k, BlockWrite: 2048 * k,
	}
}

func statsRecord(s StatsCounters) map[string]any {
	return map[string]any{
		"read":      time.Now().UTC().Format(time.RFC3339Nano),
		"cpu_stats": map[string]any{"cpu_usage": map[string]any{"total_usage": s.CPUTotal}, "system_cpu_usage": s.SystemTotal, "online_cpus": s.OnlineCPUs},
		// One-shot: the engine sends an empty precpu.
		"precpu_stats": map[string]any{"cpu_usage": map[string]any{"total_usage": 0}},
		"memory_stats": map[string]any{"usage": s.MemUsage, "limit": s.MemLimit, "stats": map[string]any{"inactive_file": s.InactiveFile}},
		"networks":     map[string]any{"eth0": map[string]any{"rx_bytes": s.NetRx, "tx_bytes": s.NetTx}},
		"blkio_stats": map[string]any{"io_service_bytes_recursive": []map[string]any{
			{"major": 8, "minor": 0, "op": "read", "value": s.BlockRead},
			{"major": 8, "minor": 0, "op": "write", "value": s.BlockWrite},
		}},
	}
}

func (e *Engine) find(id string) (Container, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range e.containers {
		if c.ID == id || c.Name == id || (len(id) >= 4 && strings.HasPrefix(c.ID, id)) {
			return c, true
		}
	}
	return Container{}, false
}

func (e *Engine) listContainers(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	cs := append([]Container(nil), e.containers...)
	pad := e.ListPadding
	e.mu.Unlock()
	out := make([]map[string]any, 0, len(cs))
	for _, c := range cs {
		labels := map[string]string{}
		for k, v := range c.Labels {
			labels[k] = v
		}
		if pad > 0 {
			labels["padding"] = strings.Repeat("x", pad)
		}
		out = append(out, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "Image": c.Image,
			"ImageID": c.imageID(), "State": c.State, "Status": "Up 1 minute",
			"Created": time.Now().Unix(), "Labels": labels, "Ports": []any{}, "Mounts": []any{}})
	}
	writeJSON(w, 200, out)
}

func (e *Engine) inspectContainer(w http.ResponseWriter, r *http.Request) {
	c, ok := e.find(r.PathValue("id"))
	if !ok {
		notFound(w, "container")
		return
	}
	var hostConfig any = map[string]any{}
	if len(c.HostConfig) > 0 {
		hostConfig = c.HostConfig
	}
	state := map[string]any{"Status": c.State, "Running": c.State == "running", "ExitCode": c.ExitCode,
		"StartedAt": "2026-01-01T00:00:00Z"}
	if c.Health != "" {
		state["Health"] = map[string]any{"Status": c.Health, "FailingStreak": 0}
	}
	var config any = map[string]any{"Image": c.Image, "Tty": false, "Labels": c.Labels}
	if len(c.Config) > 0 {
		config = c.Config
	}
	writeJSON(w, 200, map[string]any{
		"Id": c.ID, "Name": "/" + c.Name, "Created": time.Now().UTC().Format(time.RFC3339Nano),
		"Image":        c.imageID(),
		"State":        state,
		"RestartCount": c.RestartCount,
		"Config":       config,
		"HostConfig":   hostConfig, "Mounts": []any{},
		"NetworkSettings": map[string]any{"Ports": map[string]any{}},
	})
}

// frame writes one stdcopy frame (stdout).
func frame(w io.Writer, s string) error {
	var hdr [8]byte
	hdr[0] = 1
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(s)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := io.WriteString(w, s)
	return err
}

func flush(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func (e *Engine) tick() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.Tick
}

// logs: three lines, then with follow=1 a line per tick until the client
// goes away.
func (e *Engine) logs(w http.ResponseWriter, r *http.Request) {
	c, ok := e.find(r.PathValue("id"))
	if !ok {
		notFound(w, "container")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
	w.WriteHeader(200)
	if text, ok := e.scriptedLogs(c); ok {
		_ = frame(w, text)
		return
	}
	for i := 1; i <= 3; i++ {
		if frame(w, fmt.Sprintf("line %d\n", i)) != nil {
			return
		}
	}
	flush(w)
	if r.URL.Query().Get("follow") != "1" && r.URL.Query().Get("follow") != "true" {
		return
	}
	t := time.NewTicker(e.tick())
	defer t.Stop()
	for i := 4; ; i++ {
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
		}
		if frame(w, fmt.Sprintf("line %d\n", i)) != nil {
			return
		}
		flush(w)
	}
}

func (e *Engine) stats(w http.ResponseWriter, r *http.Request) {
	c, ok := e.find(r.PathValue("id"))
	if !ok {
		notFound(w, "container")
		return
	}
	q := r.URL.Query()
	e.mu.Lock()
	e.statsQueries = append(e.statsQueries, r.URL.RawQuery)
	e.mu.Unlock()
	if q.Get("one-shot") == "1" || q.Get("one-shot") == "true" {
		if q.Get("stream") != "0" && q.Get("stream") != "false" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": "cannot have stream=true and one-shot=true"})
			return
		}
		writeJSON(w, 200, statsRecord(e.nextStatsOnce(c)))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	t := time.NewTicker(e.tick())
	defer t.Stop()
	for i := 1; ; i++ {
		sample := map[string]any{
			"read": time.Now().UTC().Format(time.RFC3339Nano),
			"cpu_stats": map[string]any{"cpu_usage": map[string]any{"total_usage": 1000 * i},
				"system_cpu_usage": 100000 * i, "online_cpus": 2},
			"precpu_stats": map[string]any{"cpu_usage": map[string]any{"total_usage": 1000 * (i - 1)},
				"system_cpu_usage": 100000 * (i - 1), "online_cpus": 2},
			"memory_stats": map[string]any{"usage": 1 << 20, "limit": 1 << 30},
		}
		if enc.Encode(sample) != nil {
			return
		}
		flush(w)
		if r.URL.Query().Get("stream") == "0" || r.URL.Query().Get("stream") == "false" {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
		}
	}
}

func (e *Engine) execCreate(w http.ResponseWriter, r *http.Request) {
	if _, ok := e.find(r.PathValue("id")); !ok {
		notFound(w, "container")
		return
	}
	var body struct {
		Cmd []string `json:"Cmd"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
	id := fmt.Sprintf("%064x", e.ExecStarted.Load()+e.Requests.Load())
	e.mu.Lock()
	e.execs[id] = &execState{cmd: body.Cmd}
	e.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]string{"Id": id})
}

func (e *Engine) exec(id string) *execState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.execs[id]
}

// execStart upgrades the connection and echoes stdin to stdout until it
// reads a line "exit" (exit code 0) or the client closes.
func (e *Engine) execStart(w http.ResponseWriter, r *http.Request) {
	ex := e.exec(r.PathValue("id"))
	if ex == nil {
		notFound(w, "exec instance")
		return
	}
	if r.Header.Get("Upgrade") == "" {
		// A detached start (ExecRun): the process "runs" at once and ends
		// with its scripted exit code.
		var opts struct {
			Detach bool `json:"Detach"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&opts)
		if opts.Detach {
			e.mu.Lock()
			ex.exit = e.ExecExit[strings.Join(ex.cmd, " ")]
			e.mu.Unlock()
			e.ExecStarted.Add(1)
			w.WriteHeader(http.StatusOK)
			return
		}
	}
	hj, ok := w.(http.Hijacker)
	if !ok || r.Header.Get("Upgrade") == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "upgrade required"})
		return
	}
	_, _ = io.Copy(io.Discard, r.Body) // the start options; stdin follows them
	conn, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = buf.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	_ = buf.Flush()
	// Mark the exec running before counting it: tests wait on ExecStarted
	// and then inspect, which must not see "not running" in between.
	ex.running.Store(true)
	defer ex.running.Store(false)
	e.ExecStarted.Add(1)
	rd := bufio.NewReader(io.MultiReader(buf.Reader, conn))
	for {
		line, err := rd.ReadString('\n')
		if line != "" {
			if _, werr := conn.Write([]byte(line)); werr != nil {
				return
			}
		}
		if err != nil || strings.TrimSpace(line) == "exit" {
			return
		}
	}
}

func (e *Engine) execInspect(w http.ResponseWriter, r *http.Request) {
	ex := e.exec(r.PathValue("id"))
	if ex == nil {
		notFound(w, "exec instance")
		return
	}
	e.mu.Lock()
	code := ex.exit
	e.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ID": r.PathValue("id"), "Running": ex.running.Load(), "ExitCode": code, "Pid": 0})
}

// events: one container "start" event per tick until the client goes away.
func (e *Engine) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	flush(w)
	enc := json.NewEncoder(w)
	t := time.NewTicker(e.tick())
	defer t.Stop()
	for {
		now := time.Now()
		ev := map[string]any{"Type": "container", "Action": "start",
			"Actor": map[string]any{"ID": strings.Repeat("a1", 32), "Attributes": map[string]string{"name": "web"}},
			"scope": "local", "time": now.Unix(), "timeNano": now.UnixNano()}
		if enc.Encode(ev) != nil {
			return
		}
		flush(w)
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
		}
	}
}

func (e *Engine) pull(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	e.pullAuths = append(e.pullAuths, r.Header.Get("X-Registry-Auth"))
	e.mu.Unlock()
	img := r.URL.Query().Get("fromImage")
	tag := r.URL.Query().Get("tag")
	e.recordPull(img, tag)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	for _, m := range []map[string]any{
		{"status": "Pulling from " + img, "id": tag},
		{"status": "Downloading", "id": "layer1", "progressDetail": map[string]int{"current": 50, "total": 100}},
		{"status": "Pull complete", "id": "layer1"},
		{"status": "Status: Downloaded newer image for " + img + ":" + tag},
	} {
		_ = enc.Encode(m)
		flush(w)
	}
}

func (e *Engine) load(w http.ResponseWriter, r *http.Request) {
	h := sha256.New()
	n, err := io.Copy(h, r.Body) // streamed: never held in memory
	if err != nil {
		writeJSON(w, 500, map[string]string{"message": err.Error()})
		return
	}
	e.mu.Lock()
	e.loadedSHA, e.loadedBytes = hex.EncodeToString(h.Sum(nil)), n
	e.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_ = json.NewEncoder(w).Encode(map[string]string{"stream": "Loaded image: fake:latest\n"})
}

func (e *Engine) save(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	n := e.SaveSize
	e.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-tar")
	w.WriteHeader(200)
	_, _ = io.Copy(w, SaveData(n))
}

// Auth is a registry login as the engine receives it (POST /auth body,
// X-Registry-Config entries).
type Auth struct {
	Username      string `json:"username"`
	Password      string `json:"password"`
	ServerAddress string `json:"serveraddress"`
}

// Logins returns the bodies of every POST /auth.
func (e *Engine) Logins() []Auth {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Auth(nil), e.logins...)
}

// BuildAuths returns the decoded X-Registry-Config of every POST /build
// (nil when the header was missing or empty).
func (e *Engine) BuildAuths() []map[string]Auth {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]map[string]Auth(nil), e.buildAuths...)
}

// PullAuths returns the raw X-Registry-Auth header of every pull ("" when
// anonymous).
func (e *Engine) PullAuths() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.pullAuths...)
}

func (e *Engine) auth(w http.ResponseWriter, r *http.Request) {
	var a Auth
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&a); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	e.mu.Lock()
	e.logins = append(e.logins, a)
	refuse := e.RefuseLogins
	e.mu.Unlock()
	if refuse {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Get \"https://" + a.ServerAddress + "/v2/\": unauthorized: incorrect username or password"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"Status": "Login Succeeded"})
}

func (e *Engine) build(w http.ResponseWriter, r *http.Request) {
	var auths map[string]Auth
	if h := r.Header.Get("X-Registry-Config"); h != "" {
		raw, err := base64.URLEncoding.DecodeString(h)
		if err == nil {
			_ = json.Unmarshal(raw, &auths)
		}
	}
	_, _ = io.Copy(io.Discard, r.Body)
	e.mu.Lock()
	e.buildAuths = append(e.buildAuths, auths)
	e.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	_ = enc.Encode(map[string]string{"stream": "Step 1/1 : FROM scratch\n"})
	_ = enc.Encode(map[string]any{"aux": map[string]string{"ID": "sha256:" + strings.Repeat("b", 64)}})
}
