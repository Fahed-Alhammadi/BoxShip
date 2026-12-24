package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- stats

func phase(s string) float64 {
	h := fnv.New32a()
	h.Write([]byte(s))
	return float64(h.Sum32()%6283) / 1000
}

// integ is ∫0..t rate·(1 + a·sin(w·x + p)) dx, a monotonic counter.
func integ(rate, t, a, w, p float64) float64 {
	return rate * (t - a/w*(math.Cos(w*t+p)-math.Cos(p)))
}

const counterBase = 3 * 86400.0 // seconds of history before the engine started

type counters struct {
	cpu, sys          uint64
	mem, limit, inact uint64
	rx, tx, br, bw    uint64
	pids              int
}

func (e *Engine) countersAt(c *Ctr, at time.Time) counters {
	t := counterBase + at.Sub(e.t0).Seconds()
	p := phase(c.Name)
	l := c.Load
	cpu := integ(l.CPU/100*1e9, t, 0.45, 1/23.0, p) + integ(l.CPU/100*1e9*0.3, t, 0.9, 1/4.1, p*2)
	limit := l.MemLimit
	if limit == 0 {
		limit = e.P.MemTotal
	}
	mem := float64(l.Mem) * (1 + 0.04*math.Sin(t/97+p))
	return counters{
		cpu: uint64(cpu), sys: uint64(t * float64(e.P.NCPU) * 1e9), mem: uint64(mem) + 12*MiB, limit: limit, inact: 12 * MiB,
		rx: uint64(integ(l.NetRx, t, 0.6, 1/31.0, p)), tx: uint64(integ(l.NetTx, t, 0.6, 1/27.0, p+1)),
		br: uint64(integ(l.BlkR, t, 0.8, 1/41.0, p)), bw: uint64(integ(l.BlkW, t, 0.8, 1/37.0, p+2)), pids: l.Pids,
	}
}

func (e *Engine) statsDoc(c *Ctr, cur, pre counters, at, preAt time.Time, one bool) map[string]any {
	cpuStats := func(k counters) map[string]any {
		return map[string]any{"cpu_usage": map[string]any{"total_usage": k.cpu, "usage_in_kernelmode": k.cpu / 5, "usage_in_usermode": k.cpu - k.cpu/5},
			"system_cpu_usage": k.sys, "online_cpus": e.P.NCPU, "throttling_data": map[string]int{"periods": 0, "throttled_periods": 0, "throttled_time": 0}}
	}
	precpu := cpuStats(pre)
	preRead := preAt.UTC().Format(time.RFC3339Nano)
	if one {
		precpu = map[string]any{"cpu_usage": map[string]any{"total_usage": 0, "usage_in_kernelmode": 0, "usage_in_usermode": 0}, "throttling_data": map[string]int{}}
		preRead = "0001-01-01T00:00:00Z"
	}
	if c.State != "running" {
		cur = counters{limit: cur.limit}
	}
	return map[string]any{
		"name": "/" + c.Name, "id": c.ID, "read": at.UTC().Format(time.RFC3339Nano), "preread": preRead,
		"pids_stats": map[string]any{"current": cur.pids, "limit": 4194304},
		"blkio_stats": map[string]any{"io_service_bytes_recursive": []map[string]any{
			{"major": 259, "minor": 0, "op": "read", "value": cur.br}, {"major": 259, "minor": 0, "op": "write", "value": cur.bw}}},
		"num_procs": 0, "storage_stats": map[string]any{},
		"cpu_stats": cpuStats(cur), "precpu_stats": precpu,
		"memory_stats": map[string]any{"usage": cur.mem, "limit": cur.limit, "stats": map[string]any{
			"inactive_file": cur.inact, "active_file": 8 * MiB, "anon": cur.mem - cur.inact, "file": cur.inact + 8*MiB, "kernel": 2 * MiB}},
		"networks": map[string]any{"eth0": map[string]any{"rx_bytes": cur.rx, "rx_packets": cur.rx / 900, "rx_errors": 0, "rx_dropped": 0,
			"tx_bytes": cur.tx, "tx_packets": cur.tx / 700, "tx_errors": 0, "tx_dropped": 0}},
	}
}

func (e *Engine) stats(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	c := e.findCtr(r.PathValue("id"))
	e.mu.Unlock()
	if c == nil {
		errJSON(w, 404, "No such container: "+r.PathValue("id"))
		return
	}
	stream := !(r.URL.Query().Get("stream") == "0" || r.URL.Query().Get("stream") == "false")
	one := qbool(r, "one-shot")
	if one && stream {
		errJSON(w, 400, "cannot have stream=true and one-shot=true")
		return
	}
	now := time.Now()
	if !stream {
		pre := now.Add(-time.Second)
		writeJSON(w, 200, e.statsDoc(c, e.countersAt(c, now), e.countersAt(c, pre), now, pre, one))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	prevAt := now.Add(-time.Second)
	for {
		at := time.Now()
		if enc.Encode(e.statsDoc(c, e.countersAt(c, at), e.countersAt(c, prevAt), at, prevAt, false)) != nil {
			return
		}
		flush(w)
		prevAt = at
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// ---------------------------------------------------------------- top

func (e *Engine) top(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	c := e.findCtr(r.PathValue("id"))
	e.mu.Unlock()
	if c == nil {
		errJSON(w, 404, "No such container")
		return
	}
	if c.State != "running" {
		errJSON(w, 409, "container "+c.ID+" is not running")
		return
	}
	procs := [][]string{}
	pid := 2100 + int(c.ID[1])*17
	start := c.StartedAt.Format("Jan02")
	cmd := strings.Join(append(anyStrings(c.Config["Entrypoint"]), anyStrings(c.Config["Cmd"])...), " ")
	if cmd == "" {
		cmd = "/init"
	}
	add := func(user, cmdline string, d int) {
		procs = append(procs, []string{user, strconv.Itoa(pid), strconv.Itoa(pid - d), "0", start, "?", fmt.Sprintf("00:%02d:%02d", (pid/7)%60, pid%60), cmdline})
		pid += 3
	}
	add("root", cmd, 20)
	for _, p := range topExtra(c.LogKind) {
		add("1000", p, 3)
	}
	writeJSON(w, 200, map[string]any{"Titles": []string{"UID", "PID", "PPID", "C", "STIME", "TTY", "TIME", "CMD"}, "Processes": procs})
}

func topExtra(kind string) []string {
	switch kind {
	case "postgres":
		return []string{"postgres: checkpointer", "postgres: background writer", "postgres: walwriter", "postgres: autovacuum launcher", "postgres: logical replication launcher"}
	case "nginx":
		return []string{"nginx: worker process", "nginx: worker process", "nginx: worker process", "nginx: worker process"}
	case "apache":
		return []string{"apache2 -DFOREGROUND", "apache2 -DFOREGROUND", "apache2 -DFOREGROUND", "apache2 -DFOREGROUND"}
	case "arr", "hass", "pihole":
		return []string{"s6-svscan -t0 /var/run/s6/services", "s6-supervise svc", "/app/bin/main -nobrowser -data=/config"}
	case "ollama":
		return []string{"/usr/lib/ollama/runners/cuda_v12/ollama_llama_server --model /root/.ollama/models/blobs/sha256-6a0746a1ec1a --ctx-size 8192 --n-gpu-layers 33"}
	}
	return nil
}

// ---------------------------------------------------------------- logs

func (e *Engine) logs(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	c := e.findCtr(r.PathValue("id"))
	e.mu.Unlock()
	if c == nil {
		errJSON(w, 404, "No such container: "+r.PathValue("id"))
		return
	}
	q := r.URL.Query()
	ts := qbool(r, "timestamps")
	tail := 300
	if n, err := strconv.Atoi(q.Get("tail")); err == nil && n >= 0 {
		tail = min(n, 2000)
	}
	var since time.Time
	if s := q.Get("since"); s != "" && s != "0" {
		f, _ := strconv.ParseFloat(s, 64)
		since = time.Unix(int64(f), 0)
	}
	w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
	w.WriteHeader(200)
	rng := rand.New(rand.NewPCG(uint64(phase(c.Name)*1000), 7))
	end := time.Now()
	if c.State != "running" {
		end = c.FinishedAt
	}
	// History: one line every ~20 s back from now.
	n := tail
	lines := make([]string, 0, n)
	times := make([]time.Time, 0, n)
	t := end
	for i := 0; i < n; i++ {
		t = t.Add(-time.Duration(8+rng.IntN(30)) * time.Second)
		if t.Before(c.StartedAt) {
			break
		}
		times = append(times, t)
	}
	if len(times) < n && !c.StartedAt.IsZero() {
		// The start banner.
		for _, l := range startLines(c) {
			lines = append(lines, l)
		}
	}
	startN := len(lines)
	for i := len(times) - 1; i >= 0; i-- {
		lines = append(lines, logLine(c, times[i], rng))
	}
	stamp := func(at time.Time, l string) string {
		if ts {
			return at.UTC().Format("2006-01-02T15:04:05.000000000Z") + " " + l + "\n"
		}
		return l + "\n"
	}
	var all []struct {
		at time.Time
		l  string
	}
	for i, l := range lines {
		at := c.StartedAt.Add(time.Duration(i) * 40 * time.Millisecond)
		if i >= startN {
			at = times[len(times)-1-(i-startN)]
		}
		all = append(all, struct {
			at time.Time
			l  string
		}{at, l})
	}
	if len(all) > tail {
		all = all[len(all)-tail:]
	}
	for _, x := range all {
		if !since.IsZero() && x.at.Before(since) {
			continue
		}
		stream := byte(1)
		if strings.Contains(x.l, "WARN") || strings.Contains(x.l, "level=warn") {
			stream = 2
		}
		if frame(w, stream, stamp(x.at, x.l)) != nil {
			return
		}
	}
	flush(w)
	if !qbool(r, "follow") || c.State != "running" {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Duration(700+rng.IntN(2200)) * time.Millisecond):
		}
		now := time.Now()
		if frame(w, 1, stamp(now, logLine(c, now, rng))) != nil {
			return
		}
		flush(w)
	}
}

func startLines(c *Ctr) []string {
	switch c.LogKind {
	case "boxship":
		return []string{`time=` + c.StartedAt.UTC().Format(time.RFC3339) + ` level=INFO msg="BoxShip starting" version=` + *flagVersion,
			`time=` + c.StartedAt.UTC().Format(time.RFC3339) + ` level=INFO msg="database ready" path=/data/boxship.db migrations=5`,
			`time=` + c.StartedAt.UTC().Format(time.RFC3339) + ` level=INFO msg="listening" addr=:8080`}
	case "postgres":
		return []string{"PostgreSQL Database directory appears to contain a database; Skipping initialization", "",
			c.StartedAt.UTC().Format("2006-01-02 15:04:05.000 MST") + " [1] LOG:  starting PostgreSQL 16.6 on x86_64-pc-linux-musl, compiled by gcc (Alpine 13.2.1_git20240309) 13.2.1 20240309, 64-bit",
			c.StartedAt.UTC().Format("2006-01-02 15:04:05.000 MST") + " [1] LOG:  listening on IPv4 address \"0.0.0.0\", port 5432",
			c.StartedAt.UTC().Format("2006-01-02 15:04:05.000 MST") + " [1] LOG:  database system is ready to accept connections"}
	case "nginx":
		return []string{"/docker-entrypoint.sh: /docker-entrypoint.d/ is not empty, will attempt to perform configuration",
			"/docker-entrypoint.sh: Launching /docker-entrypoint.d/10-listen-on-ipv6-by-default.sh", "/docker-entrypoint.sh: Configuration complete; ready for start up"}
	case "redis":
		return []string{"1:C " + c.StartedAt.UTC().Format("02 Jan 2006 15:04:05.000") + " # Redis version=7.4.1, bits=64, commit=00000000, modified=0, pid=1, just started",
			"1:M " + c.StartedAt.UTC().Format("02 Jan 2006 15:04:05.000") + " * Server initialized", "1:M " + c.StartedAt.UTC().Format("02 Jan 2006 15:04:05.000") + " * Ready to accept connections tcp"}
	case "arr":
		return []string{"[migrations] started", "[migrations] no migrations found", "───────────────────────────────────────", "      ██╗     ███████╗██╗ ██████╗", "   Brought to you by linuxserver.io", "───────────────────────────────────────", "User UID:    1000", "User GID:    1000", "[custom-init] No custom files found, skipping...", "[ls.io-init] done."}
	}
	return nil
}

var paths = []string{"/", "/index.php/apps/files/", "/ocs/v2.php/apps/notifications/api/v2/notifications", "/remote.php/dav/files/lina/Photos", "/api/v1/status", "/status.php", "/apps/dashboard/", "/index.php/apps/photos/api/v1/preview/91234"}
var ips = []string{"192.168.1.23", "192.168.1.42", "192.168.1.17", "10.8.0.3", "172.18.0.1"}
var agents = []string{"Mozilla/5.0 (Macintosh; Intel Mac OS X 15_1) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15", "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Nextcloud-iOS/6.1.2", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"}

func pick[T any](r *rand.Rand, s []T) T { return s[r.IntN(len(s))] }

func logLine(c *Ctr, t time.Time, r *rand.Rand) string {
	u := t.UTC()
	switch c.LogKind {
	case "boxship":
		return pick(r, []string{
			fmt.Sprintf(`time=%s level=INFO msg="metrics tick" hosts=2 containers=%d took=%dms`, u.Format(time.RFC3339), 26+r.IntN(3), 40+r.IntN(90)),
			fmt.Sprintf(`time=%s level=INFO msg=request method=GET path=/api/hosts status=200 dur=%dms user=admin`, u.Format(time.RFC3339), 2+r.IntN(20)),
			fmt.Sprintf(`time=%s level=INFO msg=request method=GET path=/api/hosts/local/containers status=200 dur=%dms user=admin`, u.Format(time.RFC3339), 5+r.IntN(30)),
			fmt.Sprintf(`time=%s level=INFO msg="agent ping" host=media-nas rtt=%dms`, u.Format(time.RFC3339), 1+r.IntN(6)),
		})
	case "nginx", "apache":
		code := pick(r, []int{200, 200, 200, 200, 304, 207, 200, 404})
		return fmt.Sprintf(`%s - - [%s] "%s %s HTTP/1.1" %d %d "-" "%s"`, pick(r, ips), u.Format("02/Jan/2006:15:04:05 -0700"),
			pick(r, []string{"GET", "GET", "GET", "PROPFIND", "POST"}), pick(r, paths), code, 200+r.IntN(48000), pick(r, agents))
	case "postgres":
		return pick(r, []string{
			fmt.Sprintf("%s [%d] LOG:  checkpoint starting: time", u.Format("2006-01-02 15:04:05.000 MST"), 27),
			fmt.Sprintf("%s [%d] LOG:  checkpoint complete: wrote %d buffers (%.1f%%); 0 WAL file(s) added, 0 removed, 0 recycled; write=%.3f s, sync=0.004 s, total=%.3f s; sync files=%d, longest=0.002 s, average=0.001 s; distance=%d kB, estimate=%d kB; lsn=0/3A1B2C8, redo lsn=0/3A1A1F0", u.Format("2006-01-02 15:04:05.000 MST"), 27, 20+r.IntN(200), r.Float64(), 2+r.Float64()*20, 2+r.Float64()*20, 5+r.IntN(20), 100+r.IntN(900), 400+r.IntN(900)),
		})
	case "redis":
		return fmt.Sprintf("1:M %s * %s", u.Format("02 Jan 2006 15:04:05.000"), pick(r, []string{"100 changes in 300 seconds. Saving...", "Background saving started by pid 412", "DB saved on disk", "Background saving terminated with success"}))
	case "grafana":
		return fmt.Sprintf(`logger=context userId=1 orgId=1 uname=admin t=%s level=info msg="Request Completed" method=GET path=%s status=200 remote_addr=192.168.1.23 time_ms=%d duration=%dms size=%d referer= handler=%s`,
			u.Format(time.RFC3339Nano), pick(r, []string{"/api/ds/query", "/api/dashboards/uid/node-full", "/api/search", "/api/live/ws"}), 3+r.IntN(80), 3+r.IntN(80), 100+r.IntN(30000), "/api/ds/query/")
	case "prometheus":
		return pick(r, []string{
			fmt.Sprintf(`ts=%s caller=compact.go:576 level=info component=tsdb msg="write block" mint=%d maxt=%d ulid=01JE%X duration=%dms`, u.Format(time.RFC3339Nano), u.UnixMilli()-7200000, u.UnixMilli(), r.Uint64()%0xFFFFFFFFFF, 300+r.IntN(900)),
			fmt.Sprintf(`ts=%s caller=head.go:1356 level=info component=tsdb msg="Head GC completed" caller=truncateMemory duration=%.3fms`, u.Format(time.RFC3339Nano), 5+r.Float64()*40),
			fmt.Sprintf(`ts=%s caller=checkpoint.go:101 level=info component=tsdb msg="Creating checkpoint" from_segment=%d to_segment=%d mint=%d`, u.Format(time.RFC3339Nano), 40+r.IntN(5), 46, u.UnixMilli()),
		})
	case "nodeexp":
		return fmt.Sprintf(`ts=%s caller=node_exporter.go:111 level=info collector=%s`, u.Format(time.RFC3339Nano), pick(r, []string{"cpu", "diskstats", "filesystem", "meminfo", "netdev", "hwmon"}))
	case "vaultwarden":
		return fmt.Sprintf("[%s][request][INFO] %s", u.Format("2006-01-02 15:04:05.000"), pick(r, []string{"GET /api/sync", "POST /identity/connect/token", "GET /notifications/hub", "GET /api/devices/knowndevice", "GET /alive"}))
	case "homepage":
		return fmt.Sprintf("[%s] info: %s", u.Format(time.RFC3339), pick(r, []string{"docker status for nextcloud: running", "docker stats for grafana fetched", "widget pihole: 13.4% blocked", "widget nextcloud refreshed"}))
	case "hass":
		return fmt.Sprintf("%s %s", u.Format("2006-01-02 15:04:05.000"), pick(r, []string{
			"INFO (MainThread) [homeassistant.components.automation.motion_hallway] Motion hallway: Running automation actions",
			"INFO (MainThread) [homeassistant.components.automation.sunset_lights] Sunset lights: Executing step call service",
			"WARNING (MainThread) [homeassistant.components.mqtt] Device zigbee2mqtt/livingroom_plug did not respond in time",
			"INFO (SyncWorker_3) [homeassistant.components.recorder] Purging old states"}))
	case "pihole":
		return fmt.Sprintf("%s query[A] %s from 192.168.1.%d", u.Format("Jan  2 15:04:05 dnsmasq[312]:"), pick(r, []string{"api.github.com", "cloud.home.example", "time.apple.com", "connectivity-check.ubuntu.com", "registry-1.docker.io", "ghcr.io"}), 10+r.IntN(80))
	case "ollama":
		return pick(r, []string{
			fmt.Sprintf(`[GIN] %s | 200 | %8.3fs |    172.21.0.3 | POST     "/api/chat"`, u.Format("2006/01/02 - 15:04:05"), 0.4+r.Float64()*6),
			fmt.Sprintf(`[GIN] %s | 200 |    %4dµs |    172.21.0.3 | GET      "/api/tags"`, u.Format("2006/01/02 - 15:04:05"), 300+r.IntN(900)),
			fmt.Sprintf(`time=%s level=INFO source=server.go:615 msg="llama runner started in %.2f seconds"`, u.Format(time.RFC3339Nano), 1+r.Float64()*3),
		})
	case "openwebui":
		return fmt.Sprintf(`INFO:     172.21.0.1:%d - "%s HTTP/1.1" 200 OK`, 40000+r.IntN(20000), pick(r, []string{"GET /api/v1/chats/?page=1", "POST /api/chat/completions", "GET /api/models", "GET /ws/socket.io/?EIO=4&transport=polling"}))
	case "gitea":
		return fmt.Sprintf("%s ...eb/routing/logger.go:102:func1() [I] router: completed %s for 192.168.1.23:%d, 200 OK in %.1fms @ %s", u.Format("2006/01/02 15:04:05"), pick(r, []string{"GET /user/events", "GET /fahed/homelab", "GET /api/v1/repos/fahed/homelab/commits", "POST /fahed/homelab.git/git-upload-pack"}), 50000+r.IntN(9999), r.Float64()*30, "web/repo/view.go:812(repo.Home)")
	case "wiki":
		return fmt.Sprintf("%s [JOB] Rebuilding page tree: [ COMPLETED ]", u.Format("2006-01-02T15:04:05.000Z"))
	case "arr":
		return fmt.Sprintf("[Info] %s: %s", pick(r, []string{"RssSyncService", "DownloadDecisionMaker", "ImportListSyncService", "Housekeeping"}), pick(r, []string{"RSS Sync Completed. Reports found: 100, Reports grabbed: 0", "Processing 100 releases", "Starting Import List Sync", "Running housekeeping tasks"}))
	case "syncthing":
		return fmt.Sprintf("[ZQ4XY] %s INFO: %s", u.Format("2006/01/02 15:04:05"), pick(r, []string{"Completed initial scan of sendreceive folder \"Documents\" (docs-2x9k)", "Device 7QF2LMT established secure connection", "Puller (folder \"Photos\" (pho-91aa), item \"2026/12/IMG_4412.HEIC\"): synced"}))
	case "immich":
		return fmt.Sprintf("[Nest] 7  - %s     LOG [Api:LoggingInterceptor] %s", u.Format("01/02/2006, 3:04:05 PM"), pick(r, []string{"GET /api/server/ping 200 1.02ms ::ffff:192.168.1.42", "GET /api/assets?updatedAfter=… 200 12.3ms", "POST /api/assets 201 211ms"}))
	case "agent":
		return fmt.Sprintf(`time=%s level=INFO msg="tunnel healthy" server=https://boxship.home.example rtt=%dms streams=%d`, u.Format(time.RFC3339), 1+r.IntN(5), 2+r.IntN(6))
	case "restic":
		return "snapshot 4f2a91c3 saved"
	}
	return fmt.Sprintf("%s INFO ready", u.Format(time.RFC3339))
}

// ---------------------------------------------------------------- shell

// runShell is a tiny interactive shell over a TTY exec.
func runShell(c *Ctr, e *Engine, conn net.Conn, rd *bufio.Reader) {
	host := c.ID[:12]
	if hn, ok := c.Config["Hostname"].(string); ok && hn != "" {
		host = hn
	}
	user, home := "root", "/root"
	if u, _ := c.Config["User"].(string); u != "" && u != "0" && u != "root" {
		user, home = "app", "/app"
	}
	cwd := "/"
	if wd, _ := c.Config["WorkingDir"].(string); wd != "" {
		cwd = wd
	}
	prompt := func() string {
		sign := "#"
		if user != "root" {
			sign = "$"
		}
		return fmt.Sprintf("%s@%s:%s%s ", user, host, cwd, sign)
	}
	write := func(s string) bool { _, err := io.WriteString(conn, s); return err == nil }
	if !write(prompt()) {
		return
	}
	var line []rune
	for {
		ch, _, err := rd.ReadRune()
		if err != nil {
			return
		}
		switch ch {
		case '\r', '\n':
			cmd := strings.TrimSpace(string(line))
			line = line[:0]
			write("\r\n")
			if cmd == "exit" || cmd == "logout" {
				return
			}
			out := shellCmd(c, e, cmd, &cwd, home, user)
			if out != "" {
				write(strings.ReplaceAll(out, "\n", "\r\n") + "\r\n")
			}
			write(prompt())
		case 0x7f, 0x08:
			if len(line) > 0 {
				line = line[:len(line)-1]
				write("\b \b")
			}
		case 0x03:
			line = line[:0]
			write("^C\r\n" + prompt())
		case 0x04:
			if len(line) == 0 {
				write("exit\r\n")
				return
			}
		case 0x1b:
			// Swallow escape sequences (arrows).
			if b, _ := rd.Peek(1); len(b) == 1 && b[0] == '[' {
				_, _ = rd.ReadByte()
				_, _ = rd.ReadByte()
			}
		default:
			if ch >= 0x20 {
				line = append(line, ch)
				write(string(ch))
			}
		}
	}
}

func shellCmd(c *Ctr, e *Engine, cmd string, cwd *string, home, user string) string {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return ""
	}
	switch f[0] {
	case "pwd":
		return *cwd
	case "cd":
		if len(f) == 1 {
			*cwd = home
		} else if strings.HasPrefix(f[1], "/") {
			*cwd = f[1]
		} else if f[1] == ".." {
			*cwd = filepath.Dir(*cwd)
		} else {
			*cwd = filepath.Join(*cwd, f[1])
		}
		return ""
	case "whoami":
		return user
	case "id":
		if user == "root" {
			return "uid=0(root) gid=0(root) groups=0(root),1(bin),2(daemon),3(sys),4(adm),6(disk),10(wheel),11(floppy),20(dialout),26(tape),27(video)"
		}
		return "uid=1000(app) gid=1000(app) groups=1000(app)"
	case "hostname":
		return c.Config["Hostname"].(string)
	case "uname":
		return "Linux " + c.Config["Hostname"].(string) + " " + e.P.Kernel + " #49-Ubuntu SMP PREEMPT_DYNAMIC Mon Nov  4 02:06:24 UTC 2024 x86_64 Linux"
	case "ls":
		if *cwd == "/" {
			return "\x1b[1;34mbin\x1b[0m    \x1b[1;34mdev\x1b[0m    \x1b[1;34metc\x1b[0m    \x1b[1;34mhome\x1b[0m   \x1b[1;34mlib\x1b[0m    \x1b[1;34mmedia\x1b[0m  \x1b[1;34mmnt\x1b[0m    \x1b[1;34mopt\x1b[0m    \x1b[1;34mproc\x1b[0m   \x1b[1;34mroot\x1b[0m   \x1b[1;34mrun\x1b[0m    \x1b[1;34msbin\x1b[0m   \x1b[1;34msrv\x1b[0m    \x1b[1;34msys\x1b[0m    \x1b[1;36mtmp\x1b[0m    \x1b[1;34musr\x1b[0m    \x1b[1;34mvar\x1b[0m"
		}
		if strings.Contains(cmd, "-l") {
			return "total 48\n" +
				"drwxr-xr-x    5 root     root          4096 Nov 28 09:12 \x1b[1;34mconfig\x1b[0m\n" +
				"drwxr-xr-x    2 root     root          4096 Dec  1 14:03 \x1b[1;34mdata\x1b[0m\n" +
				"-rw-r--r--    1 root     root          2318 Nov 30 22:41 settings.yaml\n" +
				"-rwxr-xr-x    1 root     root          1204 Oct 14 08:00 \x1b[1;32mentrypoint.sh\x1b[0m\n" +
				"drwxr-xr-x    2 root     root          4096 Dec  1 16:20 \x1b[1;34mlogs\x1b[0m"
		}
		return "\x1b[1;34mconfig\x1b[0m         \x1b[1;34mdata\x1b[0m           \x1b[1;32mentrypoint.sh\x1b[0m  \x1b[1;34mlogs\x1b[0m           settings.yaml"
	case "df":
		return "Filesystem                Size      Used Available Use% Mounted on\n" +
			"overlay                   1.8T    704.2G      1.0T  41% /\n" +
			"tmpfs                    64.0M         0     64.0M   0% /dev\n" +
			"shm                      64.0M         0     64.0M   0% /dev/shm\n" +
			"/dev/nvme0n1p2            1.8T    704.2G      1.0T  41% /etc/hosts\n" +
			"tank/appdata             3.6T      1.2T      2.4T  33% /data"
	case "ps":
		out := "PID   USER     TIME  COMMAND\n    1 root      0:12 " + strings.Join(append(anyStrings(c.Config["Entrypoint"]), anyStrings(c.Config["Cmd"])...), " ")
		for i, p := range topExtra(c.LogKind) {
			out += fmt.Sprintf("\n   %2d %-8s  0:%02d %s", 20+i*3, "app", i*7%60, p)
		}
		return out + "\n  311 root      0:00 /bin/sh\n  318 root      0:00 ps aux"
	case "uptime":
		d := time.Since(c.StartedAt)
		return fmt.Sprintf(" %s up %d days, %2d:%02d,  0 users,  load average: 1.02, 0.97, 0.91", time.Now().Format("15:04:05"), int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60)
	case "free":
		return "              total        used        free      shared  buff/cache   available\nMem:          31810       13702        2361         412       15746       17521\nSwap:          4095        1229        2866"
	case "cat":
		if len(f) > 1 && f[1] == "/etc/os-release" {
			return "NAME=\"Alpine Linux\"\nID=alpine\nVERSION_ID=3.20.3\nPRETTY_NAME=\"Alpine Linux v3.20\"\nHOME_URL=\"https://alpinelinux.org/\"\nBUG_REPORT_URL=\"https://gitlab.alpinelinux.org/alpine/aports/-/issues\""
		}
		if len(f) > 1 {
			return "cat: can't open '" + f[1] + "': No such file or directory"
		}
		return ""
	case "env":
		return strings.Join(anyStrings(c.Config["Env"]), "\n") + "\nHOSTNAME=" + c.Config["Hostname"].(string) + "\nTERM=xterm-256color\nHOME=" + home
	case "echo":
		return strings.Join(f[1:], " ")
	case "clear":
		return "\x1b[H\x1b[2J"
	case "date":
		return time.Now().UTC().Format("Mon Jan  2 15:04:05 UTC 2006")
	}
	return "sh: " + f[0] + ": not found"
}

// ---------------------------------------------------------------- host /proc

func writeMountinfo(path, selfID string) error {
	if selfID == "" {
		return fmt.Errorf("no self container")
	}
	s := fmt.Sprintf(`1271 1062 0:331 / / rw,relatime master:509 - overlay overlay rw,lowerdir=/var/lib/docker/overlay2/l/ABC:/var/lib/docker/overlay2/l/DEF,upperdir=/var/lib/docker/overlay2/%[2]s/diff,workdir=/var/lib/docker/overlay2/%[2]s/work
1272 1271 0:334 / /proc rw,nosuid,nodev,noexec,relatime - proc proc rw
1273 1271 0:335 / /dev rw,nosuid - tmpfs tmpfs rw,size=65536k,mode=755,inode64
1285 1271 259:2 /var/lib/docker/containers/%[1]s/resolv.conf /etc/resolv.conf rw,relatime - ext4 /dev/nvme0n1p2 rw
1286 1271 259:2 /var/lib/docker/containers/%[1]s/hostname /etc/hostname rw,relatime - ext4 /dev/nvme0n1p2 rw
1287 1271 259:2 /var/lib/docker/containers/%[1]s/hosts /etc/hosts rw,relatime - ext4 /dev/nvme0n1p2 rw
1288 1271 0:26 /docker.sock /var/run/docker.sock rw,nosuid,nodev,noexec,relatime - tmpfs tmpfs rw,size=3257296k,mode=755,inode64
`, selfID, hexID("ov:"+selfID))
	return os.WriteFile(path, []byte(s), 0o644)
}

func atomicWrite(path, data string) {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, []byte(data), 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}

// procLoop keeps the host's fake /proc tree moving: CPU jiffies, memory,
// load and network counters (USER_HZ 100), plus the NVIDIA GPU list.
func (e *Engine) procLoop(dir string) {
	p := e.P
	atomicWrite(filepath.Join(dir, "sys/kernel/random/boot_id"), "3c9e7a14-58b2-4f0d-9e61-"+hexID("boot:" + p.Name)[:12]+"\n")
	for i, g := range p.GPUs {
		atomicWrite(filepath.Join(dir, "driver/nvidia/gpus", strings.ReplaceAll(g.Bus, ":", "_"), "information"),
			fmt.Sprintf("Model: \t\t %s\nIRQ:   \t\t 151\nGPU UUID: \t %s\nVideo BIOS: \t 94.06.2f.00.9a\nBus Type: \t PCIe\nDMA Size: \t 47 bits\nDMA Mask: \t 0x7fffffffffff\nBus Location: \t %s\nDevice Minor: \t %d\nGPU Firmware: \t N/A\nGPU Excluded:\t No\n", g.Model, g.UUID, g.Bus, i))
	}
	if len(p.GPUs) > 0 {
		atomicWrite(filepath.Join(dir, "driver/nvidia/version"), "NVRM version: NVIDIA UNIX x86_64 Kernel Module  560.35.03  Fri Aug 16 21:39:15 UTC 2024\n")
	}
	ph := phase(p.Name)
	for {
		t := counterBase*4 + time.Since(e.t0).Seconds()
		busyFrac := p.HostCPU / 100
		hz := 100.0 * float64(p.NCPU)
		busy := integ(busyFrac*hz, t, 0.5, 1/29.0, ph) + integ(busyFrac*hz*0.25, t, 0.95, 1/5.3, ph)
		total := hz * t
		idle := total - busy
		user, sys := busy*0.72, busy*0.28
		var b strings.Builder
		fmt.Fprintf(&b, "cpu  %d %d %d %d %d 0 %d 0 0 0\n", int64(user), int64(t*2), int64(sys), int64(idle), int64(t*3), int64(t))
		for i := 0; i < p.NCPU; i++ {
			k := float64(p.NCPU)
			fmt.Fprintf(&b, "cpu%d %d %d %d %d %d 0 %d 0 0 0\n", i, int64(user/k), int64(t*2/k), int64(sys/k), int64(idle/k), int64(t*3/k), int64(t/k))
		}
		fmt.Fprintf(&b, "intr 1462898 0 0\nctxt %d\nbtime %d\nprocesses %d\nprocs_running 3\nprocs_blocked 0\n", int64(t*4200), e.t0.Unix()-int64(counterBase*4), int64(t*2))
		atomicWrite(filepath.Join(dir, "stat"), b.String())

		memUsed := float64(p.HostMemUsed) * (1 + 0.02*math.Sin(t/300+ph))
		totalKB := p.MemTotal / 1024
		availKB := uint64(float64(p.MemTotal)-memUsed) / 1024
		atomicWrite(filepath.Join(dir, "meminfo"), fmt.Sprintf("MemTotal:       %d kB\nMemFree:        %d kB\nMemAvailable:   %d kB\nBuffers:          436136 kB\nCached:         %d kB\nSwapCached:         1024 kB\nSwapTotal:      %d kB\nSwapFree:       %d kB\n",
			totalKB, availKB/3, availKB, availKB/2, p.SwapTotal/1024, (p.SwapTotal-p.SwapUsed)/1024))
		l1 := p.Load1 * (1 + 0.15*math.Sin(t/60+ph))
		atomicWrite(filepath.Join(dir, "loadavg"), fmt.Sprintf("%.2f %.2f %.2f 3/1214 %d\n", l1, p.Load1*0.95, p.Load1*0.9, int64(t)%400000))
		rx := uint64(integ(p.NetRx, t, 0.5, 1/45.0, ph))
		tx := uint64(integ(p.NetTx, t, 0.5, 1/39.0, ph+1))
		atomicWrite(filepath.Join(dir, "1/net/dev"), fmt.Sprintf("Inter-|   Receive                                                |  Transmit\n face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n    lo: 92340112  381002    0    0    0     0          0         0 92340112  381002    0    0    0     0       0          0\n  eno1: %d %d    0   12    0     0          0     10240 %d %d    0    0    0     0       0          0\ndocker0: 123456789  98765    0    0    0     0          0         0 987654321  87654    0    0    0     0       0          0\nveth1a2b: 55555555   4444    0    0    0     0          0         0 66666666    3333    0    0    0     0       0          0\n",
			rx, rx/1100, tx, tx/900))
		time.Sleep(time.Second)
	}
}

// ---------------------------------------------------------------- event history

// history fills two hours of plausible past events.
func (e *Engine) history() {
	r := rand.New(rand.NewPCG(42, uint64(len(e.P.Name))))
	now := time.Now()
	var evs []Event
	add := func(at time.Time, typ, action, id string, attrs map[string]string) {
		evs = append(evs, Event{Type: typ, Action: action, ID: id, Attrs: attrs, At: at})
	}
	for _, c := range e.ctrs {
		if c.StackOnly != "" {
			continue
		}
		a := ctrAttrs(c)
		if now.Sub(c.StartedAt) < 3*time.Hour {
			add(c.StartedAt.Add(-4*time.Second), "container", "kill", c.ID, merge(a, "signal", "15"))
			add(c.StartedAt.Add(-3*time.Second), "container", "die", c.ID, merge(a, "exitCode", "0"))
			add(c.StartedAt.Add(-2*time.Second), "network", "disconnect", hexID("net:"+e.P.Name+firstKey(c.Networks)), map[string]string{"name": firstKey(c.Networks), "type": "bridge", "container": c.ID})
			add(c.StartedAt.Add(-1*time.Second), "network", "connect", hexID("net:"+e.P.Name+firstKey(c.Networks)), map[string]string{"name": firstKey(c.Networks), "type": "bridge", "container": c.ID})
			add(c.StartedAt, "container", "start", c.ID, a)
			add(c.StartedAt.Add(200*time.Millisecond), "container", "restart", c.ID, a)
		}
		if !c.FinishedAt.IsZero() && now.Sub(c.FinishedAt) < 4*time.Hour {
			add(c.StartedAt, "container", "start", c.ID, a)
			add(c.FinishedAt, "container", "die", c.ID, merge(a, "exitCode", "0"))
		}
	}
	healthy := []*Ctr{}
	for _, c := range e.ctrs {
		if c.Health != "" && c.StackOnly == "" {
			healthy = append(healthy, c)
		}
	}
	for t := now.Add(-2 * time.Hour); t.Before(now); t = t.Add(time.Duration(40+r.IntN(200)) * time.Second) {
		switch k := r.IntN(10); {
		case k < 5 && len(healthy) > 0:
			c := pick(r, healthy)
			add(t, "container", "exec_create: "+healthCmd(c.Name), c.ID, ctrAttrs(c))
			add(t.Add(10*time.Millisecond), "container", "exec_start: "+healthCmd(c.Name), c.ID, ctrAttrs(c))
			add(t.Add(180*time.Millisecond), "container", "exec_die", c.ID, merge(ctrAttrs(c), "exitCode", "0"))
		case k < 7:
			ref := pick(r, e.imgs).Tags
			if len(ref) > 0 {
				add(t, "image", "pull", ref[0], map[string]string{"name": ref[0]})
			}
		case k < 8:
			v := pick(r, e.vols)
			add(t, "volume", "mount", v.Name, map[string]string{"driver": "local", "container": e.ctrs[0].ID, "destination": "/data", "read/write": "true", "propagation": ""})
		default:
			c := pick(r, e.ctrs)
			if c.State == "running" && c.StackOnly == "" {
				add(t, "container", "top", c.ID, ctrAttrs(c))
			}
		}
	}
	sortEvents(evs)
	e.evts = evs
}

func firstKey[V any](m map[string]V) string {
	for _, k := range sortedKeys(m) {
		return k
	}
	return ""
}

func sortEvents(evs []Event) {
	for i := 1; i < len(evs); i++ {
		for j := i; j > 0 && evs[j].At.Before(evs[j-1].At); j-- {
			evs[j], evs[j-1] = evs[j-1], evs[j]
		}
	}
}

// liveEvents runs a health probe every few seconds, so the event stream moves
// as on a real host. Probes change nothing: only real changes may send the
// events that make a page refresh.
func (e *Engine) liveEvents() {
	r := rand.New(rand.NewPCG(7, 9))
	for {
		time.Sleep(time.Duration(3+r.IntN(5)) * time.Second)
		e.mu.Lock()
		var hs []*Ctr
		for _, c := range e.containers(false) {
			if c.Health != "" && c.State == "running" {
				hs = append(hs, c)
			}
		}
		if len(hs) > 0 {
			e.probe(pick(r, hs))
		}
		e.mu.Unlock()
	}
}

// probe sends the events of one health check. Caller holds e.mu.
func (e *Engine) probe(c *Ctr) {
	e.seq++
	id := hexID(fmt.Sprintf("probe:%d", e.seq))
	e.emitCtr(c, "health_status: running")
	e.emitCtr(c, "exec_create: "+healthCmd(c.Name), "execID", id)
	e.emitCtr(c, "exec_start: "+healthCmd(c.Name), "execID", id)
	e.emitCtr(c, "exec_die", "execID", id, "exitCode", "0")
}
