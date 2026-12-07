package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func errJSON(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"message": msg})
}

func flush(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// frame writes one stdcopy frame (1 stdout, 2 stderr).
func frame(w io.Writer, stream byte, s string) error {
	var hdr [8]byte
	hdr[0] = stream
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(s)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := io.WriteString(w, s)
	return err
}

func qbool(r *http.Request, k string) bool {
	v := r.URL.Query().Get(k)
	return v == "1" || v == "true" || v == "True"
}

func (e *Engine) routes() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("/_ping", e.ping)
	m.HandleFunc("GET /version", e.version)
	m.HandleFunc("GET /info", e.info)
	m.HandleFunc("GET /system/df", e.df)
	m.HandleFunc("GET /events", e.events)
	m.HandleFunc("POST /auth", e.auth)

	m.HandleFunc("GET /containers/json", e.listContainers)
	m.HandleFunc("POST /containers/create", e.createContainer)
	m.HandleFunc("POST /containers/prune", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"ContainersDeleted": []string{}, "SpaceReclaimed": 0})
	})
	m.HandleFunc("GET /containers/{id}/json", e.inspectContainer)
	m.HandleFunc("GET /containers/{id}/logs", e.logs)
	m.HandleFunc("GET /containers/{id}/stats", e.stats)
	m.HandleFunc("GET /containers/{id}/top", e.top)
	m.HandleFunc("POST /containers/{id}/exec", e.execCreate)
	m.HandleFunc("POST /containers/{id}/attach", e.attach)
	m.HandleFunc("POST /containers/{id}/{action}", e.containerAction)
	m.HandleFunc("DELETE /containers/{id}", e.removeContainer)
	m.HandleFunc("POST /exec/{id}/start", e.execStart)
	m.HandleFunc("GET /exec/{id}/json", e.execInspect)
	m.HandleFunc("POST /exec/{id}/resize", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })

	m.HandleFunc("GET /images/json", e.listImages)
	m.HandleFunc("POST /images/create", e.pull)
	m.HandleFunc("POST /images/load", e.load)
	m.HandleFunc("GET /images/get", e.save)
	m.HandleFunc("POST /images/prune", e.pruneImages)
	m.HandleFunc("GET /images/{rest...}", e.imageGet)
	m.HandleFunc("POST /images/{rest...}", e.imageTag)
	m.HandleFunc("DELETE /images/{rest...}", e.removeImage)
	m.HandleFunc("POST /build", e.build)
	m.HandleFunc("GET /distribution/{rest...}", e.distribution)

	m.HandleFunc("GET /networks", e.listNetworks)
	m.HandleFunc("POST /networks/create", e.createNetwork)
	m.HandleFunc("POST /networks/prune", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"NetworksDeleted": []string{}})
	})
	m.HandleFunc("GET /networks/{id}", e.inspectNetwork)
	m.HandleFunc("DELETE /networks/{id}", e.removeNetwork)
	m.HandleFunc("POST /networks/{id}/connect", e.connectNetwork)
	m.HandleFunc("POST /networks/{id}/disconnect", e.disconnectNetwork)

	m.HandleFunc("GET /volumes", e.listVolumes)
	m.HandleFunc("POST /volumes/create", e.createVolume)
	m.HandleFunc("POST /volumes/prune", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"VolumesDeleted": []string{}, "SpaceReclaimed": 0})
	})
	m.HandleFunc("GET /volumes/{name}", e.inspectVolume)
	m.HandleFunc("DELETE /volumes/{name}", e.removeVolume)
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		errJSON(w, 404, "page not found: "+r.Method+" "+r.URL.Path)
	})
	return m
}

// ---------------------------------------------------------------- system

func (e *Engine) ping(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Api-Version", e.P.API)
	h.Set("Builder-Version", "2")
	h.Set("Docker-Experimental", "false")
	h.Set("Ostype", "linux")
	h.Set("Swarm", "inactive")
	h.Set("Server", "Docker/"+e.P.Version+" (linux)")
	h.Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("OK"))
}

func (e *Engine) version(w http.ResponseWriter, _ *http.Request) {
	p := e.P
	writeJSON(w, 200, map[string]any{
		"Platform": map[string]string{"Name": "Docker Engine - Community"},
		"Components": []map[string]any{
			{"Name": "Engine", "Version": p.Version, "Details": map[string]string{"ApiVersion": p.API, "Arch": "amd64", "BuildTime": "2026-11-11T12:41:09.000000000+00:00", "Experimental": "false", "GitCommit": "de45c2a", "GoVersion": "go1.25.4", "KernelVersion": p.Kernel, "MinAPIVersion": "1.44", "Os": "linux"}},
			{"Name": "containerd", "Version": "v2.2.0", "Details": map[string]string{"GitCommit": "1c4457e00facac03ce1d75f7b6777a7a851e5c41"}},
			{"Name": "runc", "Version": "1.3.3", "Details": map[string]string{"GitCommit": "v1.3.3-0-gd842d771"}},
			{"Name": "docker-init", "Version": "0.19.0", "Details": map[string]string{"GitCommit": "de40ad0"}},
		},
		"Version": p.Version, "ApiVersion": p.API, "MinAPIVersion": "1.44", "GitCommit": "de45c2a", "GoVersion": "go1.25.4",
		"Os": "linux", "Arch": "amd64", "KernelVersion": p.Kernel, "BuildTime": "2026-11-11T12:41:09.000000000+00:00",
	})
}

func (e *Engine) info(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	cs := e.containers(true)
	run, paused, stopped := 0, 0, 0
	for _, c := range cs {
		switch c.State {
		case "running":
			run++
		case "paused":
			paused++
		default:
			stopped++
		}
	}
	nImg := len(e.images())
	e.mu.Unlock()
	p := e.P
	runtimes := map[string]any{}
	for _, r := range p.Runtimes {
		path := r
		if r == "nvidia" {
			path = "nvidia-container-runtime"
		}
		runtimes[r] = map[string]any{"path": path, "status": map[string]string{}}
	}
	devices := []map[string]string{}
	for _, d := range p.CDI {
		devices = append(devices, map[string]string{"Source": "cdi", "ID": d})
	}
	writeJSON(w, 200, map[string]any{
		"ID": p.EngineID, "Name": p.Name, "Containers": len(cs), "ContainersRunning": run, "ContainersPaused": paused, "ContainersStopped": stopped,
		"Images": nImg, "Driver": "overlay2", "DriverStatus": [][]string{{"Backing Filesystem", "extfs"}, {"Supports d_type", "true"}, {"Using metacopy", "false"}, {"Native Overlay Diff", "true"}, {"userxattr", "false"}},
		"Plugins":     map[string]any{"Volume": []string{"local"}, "Network": []string{"bridge", "host", "ipvlan", "macvlan", "null", "overlay"}, "Log": []string{"awslogs", "fluentd", "gcplogs", "gelf", "journald", "json-file", "local", "splunk", "syslog"}},
		"MemoryLimit": true, "SwapLimit": true, "CpuCfsPeriod": true, "CpuCfsQuota": true, "CPUShares": true, "CPUSet": true, "PidsLimit": true, "IPv4Forwarding": true,
		"Debug": false, "NFd": 112, "OomKillDisable": false, "NGoroutines": 168, "SystemTime": time.Now().Format(time.RFC3339Nano), "LoggingDriver": "json-file",
		"CgroupDriver": "systemd", "CgroupVersion": "2", "NEventsListener": 1, "KernelVersion": p.Kernel, "OperatingSystem": p.OS, "OSVersion": "24.04", "OSType": "linux",
		"Architecture": p.Arch, "IndexServerAddress": "https://index.docker.io/v1/", "RegistryConfig": map[string]any{"IndexConfigs": map[string]any{}, "InsecureRegistryCIDRs": []string{"::1/128", "127.0.0.0/8"}, "Mirrors": []string{}},
		"NCPU": p.NCPU, "MemTotal": p.MemTotal, "GenericResources": nil, "DockerRootDir": "/var/lib/docker", "HttpProxy": "", "HttpsProxy": "", "NoProxy": "",
		"Labels": []string{}, "ExperimentalBuild": false, "ServerVersion": p.Version, "Runtimes": runtimes, "DefaultRuntime": "runc",
		"Swarm":              map[string]any{"NodeID": "", "NodeAddr": "", "LocalNodeState": "inactive", "ControlAvailable": false, "Error": "", "RemoteManagers": nil},
		"LiveRestoreEnabled": false, "Isolation": "", "InitBinary": "docker-init",
		"ContainerdCommit": map[string]string{"ID": "1c4457e00facac03ce1d75f7b6777a7a851e5c41"}, "RuncCommit": map[string]string{"ID": "v1.3.3-0-gd842d771"}, "InitCommit": map[string]string{"ID": "de40ad0"},
		"SecurityOptions": []string{"name=apparmor", "name=seccomp,profile=builtin", "name=cgroupns"}, "CDISpecDirs": []string{"/etc/cdi", "/var/run/cdi"},
		"DiscoveredDevices": devices, "Warnings": nil,
	})
}

func (e *Engine) df(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	used := map[string]bool{}
	cs := e.containers(true)
	active := 0
	var ctrSize int64
	for _, c := range cs {
		if img := e.findImg(c.image()); img != nil {
			used[img.ID] = true
		}
		if c.State == "running" {
			active++
		}
		ctrSize += int64(len(c.Name)) * 3 * MiB
	}
	var total, recl int64
	imgs := e.images()
	for _, i := range imgs {
		total += i.Size
		if !used[i.ID] {
			recl += i.Size
		}
	}
	vols := e.volumes()
	var vsize, vrecl int64
	vact := 0
	for _, v := range vols {
		vsize += v.Size
		if e.volUsers(v.Name) > 0 {
			vact++
		} else {
			vrecl += v.Size
		}
	}
	writeJSON(w, 200, map[string]any{
		"ImageUsage":      map[string]any{"ActiveCount": len(used), "TotalCount": len(imgs), "TotalSize": total, "Reclaimable": recl},
		"ContainerUsage":  map[string]any{"ActiveCount": active, "TotalCount": len(cs), "TotalSize": ctrSize, "Reclaimable": 48 * MiB},
		"VolumeUsage":     map[string]any{"ActiveCount": vact, "TotalCount": len(vols), "TotalSize": vsize, "Reclaimable": vrecl},
		"BuildCacheUsage": map[string]any{"ActiveCount": 0, "TotalCount": 37, "TotalSize": 2_310 * MiB, "Reclaimable": 2_310 * MiB},
	})
}

func (e *Engine) volUsers(name string) int {
	n := 0
	for _, c := range e.containers(true) {
		for _, m := range c.Mounts {
			if m.Type == "volume" && m.Name == name {
				n++
			}
		}
	}
	return n
}

func (e *Engine) auth(w http.ResponseWriter, r *http.Request) {
	var a struct {
		Username, Password, ServerAddress string
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&a)
	if strings.Contains(a.Password, "wrong") {
		errJSON(w, 401, "Get \"https://"+a.ServerAddress+"/v2/\": unauthorized: incorrect username or password")
		return
	}
	writeJSON(w, 200, map[string]string{"Status": "Login Succeeded", "IdentityToken": ""})
}

// ---------------------------------------------------------------- containers

func (e *Engine) summary(c *Ctr, now time.Time) map[string]any {
	ports := []map[string]any{}
	exposed, _ := c.Config["ExposedPorts"].(map[string]any)
	pb, _ := c.HostConfig["PortBindings"].(map[string]any)
	netMode, _ := c.HostConfig["NetworkMode"].(string)
	if netMode != "host" {
		for _, k := range sortedKeys(exposed) {
			num, proto, _ := strings.Cut(k, "/")
			priv, _ := strconv.Atoi(num)
			bs := bindingsOf(pb[k])
			if len(bs) == 0 || c.State != "running" {
				if c.State == "running" {
					ports = append(ports, map[string]any{"PrivatePort": priv, "Type": proto})
				}
				continue
			}
			for _, b := range bs {
				pub, _ := strconv.Atoi(b)
				ports = append(ports, map[string]any{"IP": "0.0.0.0", "PrivatePort": priv, "PublicPort": pub, "Type": proto})
			}
		}
	}
	mounts := []map[string]any{}
	for _, m := range c.Mounts {
		mm := map[string]any{"Type": m.Type, "Source": m.Source, "Destination": m.Dest, "Mode": "", "RW": m.RW, "Propagation": ""}
		if m.Type == "volume" {
			mm["Name"], mm["Driver"], mm["Mode"] = m.Name, "local", "z"
		} else {
			mm["Propagation"] = "rprivate"
			if !m.RW {
				mm["Mode"] = "ro"
			}
		}
		mounts = append(mounts, mm)
	}
	img := e.findImg(c.image())
	imgID := "sha256:" + hexID("gone:"+c.image())
	if img != nil {
		imgID = img.ID
	}
	if id, ok := c.Config["__imageID"].(string); ok {
		imgID = id
	}
	cmd := strings.Join(append(anyStrings(c.Config["Entrypoint"]), anyStrings(c.Config["Cmd"])...), " ")
	s := map[string]any{
		"Id": c.ID, "Names": []string{"/" + c.Name}, "Image": c.image(), "ImageID": imgID, "Command": cmd,
		"Created": c.Created.Unix(), "Ports": ports, "Labels": c.labels(), "State": c.State, "Status": statusText(c, now),
		"HostConfig": map[string]any{"NetworkMode": netMode}, "NetworkSettings": map[string]any{"Networks": e.netSettings(c)},
		"Mounts": mounts,
	}
	if c.Health != "" && c.State == "running" {
		s["Health"] = map[string]any{"Status": c.Health, "FailingStreak": 0}
	}
	return s
}

func bindingsOf(v any) []string {
	out := []string{}
	switch b := v.(type) {
	case []map[string]string:
		for _, x := range b {
			out = append(out, x["HostPort"])
		}
	case []any:
		for _, x := range b {
			if m, ok := x.(map[string]any); ok {
				hp, _ := m["HostPort"].(string)
				out = append(out, hp)
			}
		}
	}
	return out
}

func anyStrings(v any) []string {
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		out := []string{}
		for _, x := range s {
			if str, ok := x.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

func (e *Engine) netSettings(c *Ctr) map[string]any {
	out := map[string]any{}
	for name, ep := range c.Networks {
		n := e.findNet(name)
		id := ""
		gw := ""
		if n != nil {
			id, gw = n.ID, n.Gateway
		}
		prefix := 0
		ip := ep.IP
		mac := ep.MAC
		if ip != "" {
			prefix = 16
		} else {
			gw, mac = "", ""
		}
		out[name] = map[string]any{
			"IPAMConfig": nil, "Links": nil, "Aliases": ep.Aliases, "MacAddress": mac, "DriverOpts": nil, "GwPriority": 0,
			"NetworkID": id, "EndpointID": hexID("ep:" + c.ID + name), "Gateway": gw, "IPAddress": ip, "IPPrefixLen": prefix,
			"IPv6Gateway": "", "GlobalIPv6Address": "", "GlobalIPv6PrefixLen": 0, "DNSNames": ep.Aliases,
		}
	}
	return out
}

func (e *Engine) listContainers(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	var f map[string]map[string]bool
	if fs := r.URL.Query().Get("filters"); fs != "" {
		_ = json.Unmarshal([]byte(fs), &f)
	}
	out := []map[string]any{}
	for _, c := range e.containers(qbool(r, "all")) {
		if !matchLabels(c.labels(), f["label"]) {
			continue
		}
		out = append(out, e.summary(c, now))
	}
	writeJSON(w, 200, out)
}

func matchLabels(l map[string]string, want map[string]bool) bool {
	for k := range want {
		key, val, hasVal := strings.Cut(k, "=")
		v, ok := l[key]
		if !ok || (hasVal && v != val) {
			return false
		}
	}
	return true
}

func (e *Engine) inspectDoc(c *Ctr) map[string]any {
	now := time.Now()
	sum := e.summary(c, now)
	state := map[string]any{
		"Status": c.State, "Running": c.State == "running" || c.State == "paused", "Paused": c.State == "paused", "Restarting": false,
		"OOMKilled": false, "Dead": false, "Pid": 0, "ExitCode": c.ExitCode, "Error": "",
		"StartedAt": c.StartedAt.UTC().Format(time.RFC3339Nano), "FinishedAt": "0001-01-01T00:00:00Z",
	}
	if c.State == "running" {
		state["Pid"] = 1000 + int(c.ID[0])*13
	}
	if !c.FinishedAt.IsZero() {
		state["FinishedAt"] = c.FinishedAt.UTC().Format(time.RFC3339Nano)
	}
	if c.State == "created" {
		state["StartedAt"] = "0001-01-01T00:00:00Z"
	}
	if c.Health != "" {
		logs := []map[string]any{}
		for i := 4; i >= 0; i-- {
			t := now.Add(-time.Duration(i*30+7) * time.Second)
			logs = append(logs, map[string]any{"Start": t.UTC().Format(time.RFC3339Nano), "End": t.Add(180 * time.Millisecond).UTC().Format(time.RFC3339Nano), "ExitCode": 0, "Output": ""})
		}
		state["Health"] = map[string]any{"Status": c.Health, "FailingStreak": 0, "Log": logs}
	}
	ports := map[string]any{}
	exposed, _ := c.Config["ExposedPorts"].(map[string]any)
	pb, _ := c.HostConfig["PortBindings"].(map[string]any)
	if c.State == "running" && c.HostConfig["NetworkMode"] != "host" {
		for k := range exposed {
			bs := bindingsOf(pb[k])
			if len(bs) == 0 {
				ports[k] = nil
				continue
			}
			list := []map[string]string{}
			for _, b := range bs {
				list = append(list, map[string]string{"HostIp": "0.0.0.0", "HostPort": b}, map[string]string{"HostIp": "::", "HostPort": b})
			}
			ports[k] = list
		}
	}
	mounts := sum["Mounts"]
	cfg := map[string]any{}
	for k, v := range c.Config {
		if !strings.HasPrefix(k, "__") {
			cfg[k] = v
		}
	}
	return map[string]any{
		"Id": c.ID, "Created": c.Created.UTC().Format(time.RFC3339Nano), "Path": firstOr(anyStrings(c.Config["Entrypoint"]), anyStrings(c.Config["Cmd"])),
		"Args": restArgs(c), "State": state, "Image": sum["ImageID"], "ResolvConfPath": "/var/lib/docker/containers/" + c.ID + "/resolv.conf",
		"HostnamePath": "/var/lib/docker/containers/" + c.ID + "/hostname", "HostsPath": "/var/lib/docker/containers/" + c.ID + "/hosts",
		"LogPath": "/var/lib/docker/containers/" + c.ID + "/" + c.ID + "-json.log", "Name": "/" + c.Name, "RestartCount": c.Restarts,
		"Driver": "overlay2", "Platform": "linux", "MountLabel": "", "ProcessLabel": "", "AppArmorProfile": "docker-default", "ExecIDs": nil,
		"HostConfig": c.HostConfig, "GraphDriver": map[string]any{"Name": "overlay2", "Data": map[string]string{
			"MergedDir": "/var/lib/docker/overlay2/" + hexID("ov:"+c.ID) + "/merged", "UpperDir": "/var/lib/docker/overlay2/" + hexID("ov:"+c.ID) + "/diff",
			"WorkDir": "/var/lib/docker/overlay2/" + hexID("ov:"+c.ID) + "/work"}},
		"Mounts": mounts, "Config": cfg,
		"NetworkSettings": map[string]any{"SandboxID": hexID("sb:" + c.ID), "SandboxKey": "/var/run/docker/netns/" + c.ID[:12], "Ports": ports, "Networks": e.netSettings(c)},
	}
}

func firstOr(a, b []string) string {
	if len(a) > 0 {
		return a[0]
	}
	if len(b) > 0 {
		return b[0]
	}
	return ""
}

func restArgs(c *Ctr) []string {
	all := append(append([]string{}, anyStrings(c.Config["Entrypoint"])...), anyStrings(c.Config["Cmd"])...)
	if len(all) <= 1 {
		return []string{}
	}
	return all[1:]
}

func (e *Engine) inspectContainer(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.findCtr(r.PathValue("id"))
	if c == nil {
		errJSON(w, 404, "No such container: "+r.PathValue("id"))
		return
	}
	writeJSON(w, 200, e.inspectDoc(c))
}

func (e *Engine) createContainer(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&body); err != nil {
		errJSON(w, 400, err.Error())
		return
	}
	name := strings.TrimPrefix(r.URL.Query().Get("name"), "/")
	hc, _ := body["HostConfig"].(map[string]any)
	nc, _ := body["NetworkingConfig"].(map[string]any)
	delete(body, "HostConfig")
	delete(body, "NetworkingConfig")
	if hc == nil {
		hc = map[string]any{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	imgRef, _ := body["Image"].(string)
	img := e.findImg(imgRef)
	if img == nil {
		errJSON(w, 404, "No such image: "+imgRef)
		return
	}
	if name != "" && e.findCtr(name) != nil && e.findCtr(name).Name == name {
		errJSON(w, 409, fmt.Sprintf("Conflict. The container name \"/%s\" is already in use by container \"%s\". You have to remove (or rename) that container to be able to reuse that name.", name, e.findCtr(name).ID))
		return
	}
	e.seq++
	id := hexID(fmt.Sprintf("new:%s:%d:%d", name, e.seq, time.Now().UnixNano()))
	if name == "" {
		name = "c" + id[:8]
	}
	// Image defaults fill what the request leaves out (as the engine does).
	env := anyStrings(body["Env"])
	if len(env) == 0 {
		env = img.Env
	} else {
		have := map[string]bool{}
		for _, x := range env {
			k, _, _ := strings.Cut(x, "=")
			have[k] = true
		}
		for _, x := range img.Env {
			k, _, _ := strings.Cut(x, "=")
			if !have[k] {
				env = append([]string{x}, env...)
			}
		}
	}
	body["Env"] = env
	if body["Cmd"] == nil && body["Entrypoint"] == nil {
		body["Cmd"] = nilIfEmpty(img.Cmd)
	}
	if body["Entrypoint"] == nil {
		body["Entrypoint"] = nilIfEmpty(img.Entrypoint)
	}
	if body["Hostname"] == nil || body["Hostname"] == "" {
		body["Hostname"] = id[:12]
	}
	labels := map[string]any{}
	for k, v := range img.Labels {
		labels[k] = v
	}
	if l, ok := body["Labels"].(map[string]any); ok {
		for k, v := range l {
			labels[k] = v
		}
	}
	body["Labels"] = labels
	exposed, _ := body["ExposedPorts"].(map[string]any)
	if exposed == nil {
		exposed = map[string]any{}
	}
	for _, x := range img.Exposed {
		exposed[x] = map[string]any{}
	}
	if pb, ok := hc["PortBindings"].(map[string]any); ok {
		for k := range pb {
			exposed[k] = map[string]any{}
		}
	}
	body["ExposedPorts"] = exposed
	body["__imageID"] = img.ID
	if hc["NetworkMode"] == nil || hc["NetworkMode"] == "" || hc["NetworkMode"] == "default" {
		hc["NetworkMode"] = "bridge"
	}
	c := &Ctr{ID: id, Name: name, Created: time.Now(), State: "created", Config: body, HostConfig: hc, Networks: map[string]*Endpoint{},
		Load: Load{CPU: 0.4, Mem: 64 * MiB, NetRx: 2e3, NetTx: 1e3, Pids: 6}, LogKind: "generic"}
	if old := e.byImageRepo(img); old != nil {
		c.Load, c.LogKind = old.Load, old.LogKind
	}
	if hcfg, ok := body["Healthcheck"].(map[string]any); ok {
		if t := anyStrings(hcfg["Test"]); len(t) > 0 && t[0] != "NONE" {
			c.Health = "starting"
		}
	} else if img.Labels["org.opencontainers.image.title"] == "BoxShip" {
		c.Health = "starting"
	}
	args := anyStrings(body["Cmd"])
	if len(args) > 0 && args[0] == "volume-helper" {
		c.Helper, c.helperCmd = true, args
		c.Health = ""
	}
	// The GPU readings helper runs the host's nvidia-smi instead of boxship.
	if ep := anyStrings(body["Entrypoint"]); len(ep) == 1 && strings.HasSuffix(ep[0], "/nvidia-smi") {
		c.Helper, c.helperCmd = true, []string{"nvidia-smi", "query"}
		c.Health = ""
	}
	// Mounts from Binds and Mounts.
	for _, b := range anyStrings(hc["Binds"]) {
		parts := strings.Split(b, ":")
		if len(parts) < 2 {
			continue
		}
		rw := !(len(parts) > 2 && strings.Contains(parts[2], "ro"))
		if strings.HasPrefix(parts[0], "/") {
			c.Mounts = append(c.Mounts, Mount{Type: "bind", Source: parts[0], Dest: parts[1], RW: rw})
		} else {
			e.ensureVol(parts[0])
			c.Mounts = append(c.Mounts, Mount{Type: "volume", Name: parts[0], Source: "/var/lib/docker/volumes/" + parts[0] + "/_data", Dest: parts[1], RW: rw})
		}
	}
	if ms, ok := hc["Mounts"].([]any); ok {
		for _, x := range ms {
			m, _ := x.(map[string]any)
			typ, _ := m["Type"].(string)
			src, _ := m["Source"].(string)
			dst, _ := m["Target"].(string)
			ro, _ := m["ReadOnly"].(bool)
			switch typ {
			case "volume":
				if src == "" {
					src = hexID("anon:" + id + dst)
				}
				if !c.Helper {
					e.ensureVol(src)
				}
				c.Mounts = append(c.Mounts, Mount{Type: "volume", Name: src, Source: "/var/lib/docker/volumes/" + src + "/_data", Dest: dst, RW: !ro})
			case "bind":
				if !c.Helper && !strings.HasPrefix(src, "/") {
					errJSON(w, 400, "invalid mount config for type \"bind\": invalid mount path: '"+src+"' mount path must be absolute")
					return
				}
				c.Mounts = append(c.Mounts, Mount{Type: "bind", Source: src, Dest: dst, RW: !ro})
			default:
				c.Mounts = append(c.Mounts, Mount{Type: typ, Dest: dst, RW: !ro})
			}
		}
	}
	// Networks.
	nm, _ := hc["NetworkMode"].(string)
	eps, _ := nc["EndpointsConfig"].(map[string]any)
	if nm != "host" && nm != "none" && !strings.HasPrefix(nm, "container:") {
		if len(eps) == 0 {
			eps = map[string]any{nm: map[string]any{}}
		}
		for name, v := range eps {
			n := e.findNet(name)
			if n == nil {
				errJSON(w, 404, "network "+name+" not found")
				return
			}
			var aliases []string
			if m, ok := v.(map[string]any); ok {
				aliases = anyStrings(m["Aliases"])
			}
			c.Networks[n.Name] = &Endpoint{MAC: macOf(id + n.Name), Aliases: aliases}
		}
	} else if nm != "" {
		c.Networks[nm] = &Endpoint{}
	}
	e.ctrs = append(e.ctrs, c)
	if !c.Helper {
		e.emit("container", "create", c.ID, ctrAttrs(c))
	}
	writeJSON(w, 201, map[string]any{"Id": id, "Warnings": []string{}})
}

// byImageRepo finds an existing container of the same repository (so a
// recreated container keeps its load and log style).
func (e *Engine) byImageRepo(img *Img) *Ctr {
	for _, c := range e.ctrs {
		ci := e.findImg(c.image())
		if ci == nil {
			continue
		}
		for _, t := range ci.Tags {
			for _, d := range img.Digests {
				if repoOf(normRef(t)) == repoOf(normRef(d)) {
					return c
				}
			}
			for _, t2 := range img.Tags {
				if repoOf(normRef(t)) == repoOf(normRef(t2)) {
					return c
				}
			}
		}
	}
	return nil
}

func (e *Engine) ensureVol(name string) {
	if e.findVol(name) == nil {
		e.vols = append(e.vols, &Vol{Name: name, Driver: "local", Created: time.Now(), Labels: map[string]string{}, Size: 4096})
		e.emit("volume", "create", name, map[string]string{"driver": "local"})
	}
}

func (e *Engine) allocIPs(c *Ctr) {
	for name, ep := range c.Networks {
		n := e.findNet(name)
		if n == nil || n.Subnet == "" {
			continue
		}
		used := map[string]bool{}
		for _, o := range e.ctrs {
			if oe := o.Networks[name]; oe != nil && oe.IP != "" {
				used[oe.IP] = true
			}
		}
		base := strings.TrimSuffix(n.Subnet, ".0.0/16")
		for i := 2; i < 250; i++ {
			ip := fmt.Sprintf("%s.0.%d", base, i)
			if !used[ip] {
				ep.IP = ip
				break
			}
		}
		if ep.MAC == "" {
			ep.MAC = macOf(c.ID + name)
		}
	}
}

func (e *Engine) containerAction(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.findCtr(r.PathValue("id"))
	if c == nil {
		errJSON(w, 404, "No such container: "+r.PathValue("id"))
		return
	}
	attrs := ctrAttrs(c)
	now := time.Now()
	switch a := r.PathValue("action"); a {
	case "start":
		if c.State == "running" {
			w.WriteHeader(304)
			return
		}
		c.State, c.StartedAt, c.ExitCode = "running", now, 0
		e.allocIPs(c)
		if c.Helper {
			c.State = "exited"
			c.FinishedAt = now
		} else {
			e.emit("container", "start", c.ID, attrs)
			if c.Health != "" {
				c.Health = "starting"
				go func(id string) {
					time.Sleep(2 * time.Second)
					e.mu.Lock()
					if x := e.findCtr(id); x != nil && x.State == "running" {
						x.Health = "healthy"
						a := ctrAttrs(x)
						e.emit("container", "health_status: healthy", x.ID, a)
					}
					e.mu.Unlock()
				}(c.ID)
			}
		}
	case "stop", "kill":
		if c.State != "running" && c.State != "paused" {
			w.WriteHeader(304)
			return
		}
		if a == "kill" {
			e.emit("container", "kill", c.ID, merge(attrs, "signal", "9"))
			c.ExitCode = 137
		} else {
			e.emit("container", "kill", c.ID, merge(attrs, "signal", "15"))
			c.ExitCode = 0
		}
		c.State, c.FinishedAt = "exited", now
		e.emit("container", "die", c.ID, merge(attrs, "exitCode", strconv.Itoa(c.ExitCode)))
		e.emit("container", "stop", c.ID, attrs)
		for _, ep := range c.Networks {
			ep.IP = ""
		}
	case "restart":
		e.emit("container", "kill", c.ID, merge(attrs, "signal", "15"))
		e.emit("container", "die", c.ID, merge(attrs, "exitCode", "0"))
		c.State, c.StartedAt = "running", now
		e.allocIPs(c)
		e.emit("container", "start", c.ID, attrs)
		e.emit("container", "restart", c.ID, attrs)
	case "pause":
		c.State = "paused"
		e.emit("container", "pause", c.ID, attrs)
	case "unpause":
		c.State = "running"
		e.emit("container", "unpause", c.ID, attrs)
	case "rename":
		old := c.Name
		c.Name = strings.TrimPrefix(r.URL.Query().Get("name"), "/")
		e.emit("container", "rename", c.ID, merge(ctrAttrs(c), "oldName", "/"+old))
	case "wait":
		writeJSON(w, 200, map[string]any{"StatusCode": c.ExitCode})
		return
	case "resize", "update":
	default:
		errJSON(w, 404, "page not found")
		return
	}
	w.WriteHeader(204)
}

func merge(m map[string]string, k, v string) map[string]string {
	out := copyMap(m)
	out[k] = v
	return out
}

func (e *Engine) removeContainer(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.findCtr(r.PathValue("id"))
	if c == nil {
		errJSON(w, 404, "No such container: "+r.PathValue("id"))
		return
	}
	if c.State == "running" && !qbool(r, "force") {
		errJSON(w, 409, "cannot remove container \"/"+c.Name+"\": container is running: stop the container before removing or force remove")
		return
	}
	e.ctrs = slices.DeleteFunc(e.ctrs, func(x *Ctr) bool { return x == c })
	if !c.Helper {
		e.emit("container", "destroy", c.ID, ctrAttrs(c))
	}
	w.WriteHeader(204)
}

// attach serves the helper containers (volume-helper statfs/read/list) and
// any other attach with an empty stream.
func (e *Engine) attach(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	c := e.findCtr(r.PathValue("id"))
	var cmd []string
	var mounts []Mount
	if c != nil {
		cmd, mounts = c.helperCmd, c.Mounts
	}
	e.mu.Unlock()
	if c == nil {
		errJSON(w, 404, "No such container")
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		errJSON(w, 500, "no hijack")
		return
	}
	_, _ = io.Copy(io.Discard, r.Body)
	conn, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = buf.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.multiplexed-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	out, errOut, code := e.helperOutput(cmd, mounts)
	if out != "" {
		_ = frame(buf, 1, out)
	}
	if errOut != "" {
		_ = frame(buf, 2, errOut)
	}
	_ = buf.Flush()
	e.mu.Lock()
	c.ExitCode = code
	e.mu.Unlock()
	// Give the client time to start the container before the stream ends.
	time.Sleep(150 * time.Millisecond)
}

func (e *Engine) helperOutput(cmd []string, mounts []Mount) (string, string, int) {
	if len(cmd) < 2 {
		return "", "", 0
	}
	switch cmd[1] {
	case "query": // nvidia-smi --query-gpu=index,uuid,utilization.gpu,temperature.gpu,memory.used,memory.total,power.draw,fan.speed
		if len(e.P.GPUs) == 0 {
			return "No devices were found\n", "", 6
		}
		var b strings.Builder
		for i, g := range e.P.GPUs {
			// A model at work: values move a little with the clock.
			t := time.Now().Unix() / 10
			fmt.Fprintf(&b, "%d, %s, %d, %d, %d, 12288, %.2f, %d\n", i, g.UUID, 62+t%9, 64+t%3, 7412+t%40, 118.4+float64(t%7), 46+t%4)
		}
		return b.String(), "", 0
	case "statfs":
		type ans struct {
			Total uint64 `json:"total"`
			Free  uint64 `json:"free"`
			Avail uint64 `json:"avail"`
		}
		out := []ans{}
		for range cmd[2:] {
			free := e.P.DiskTotal - e.P.DiskUsed
			out = append(out, ans{Total: e.P.DiskTotal, Free: free, Avail: free - e.P.DiskTotal/20})
		}
		b, _ := json.Marshal(out)
		return string(b) + "\n", "", 0
	case "read":
		if len(mounts) == 0 || len(cmd) < 4 {
			return "", "usage", 2
		}
		path := mounts[0].Source + "/" + cmd[2]
		text, ok := e.P.Files[path]
		if !ok {
			return "", "open " + cmd[2] + ": no such file or directory", 3
		}
		return fmt.Sprintf("{\"size\":%d}\n%s", len(text), text), "", 0
	case "list":
		return volumeListing(cmd[2]), "", 0
	}
	return "", "unknown operation", 2
}

// volumeListing is a plausible directory listing for the volume browser.
func volumeListing(rel string) string {
	type entry struct {
		Name    string    `json:"name"`
		Type    string    `json:"type"`
		Size    int64     `json:"size"`
		Mode    string    `json:"mode"`
		ModTime time.Time `json:"modTime"`
	}
	t := time.Now().Add(-26 * time.Hour).UTC().Truncate(time.Second)
	es := []entry{
		{"config", "dir", 4096, "drwxr-xr-x", t}, {"data", "dir", 4096, "drwxr-xr-x", t.Add(-3 * day)}, {"logs", "dir", 4096, "drwxr-xr-x", t},
		{"config.yaml", "file", 2318, "-rw-r--r--", t.Add(-50 * time.Hour)}, {"database.sqlite", "file", 48_234_496, "-rw-r--r--", t.Add(25 * time.Hour)},
		{"database.sqlite-wal", "file", 4_120_032, "-rw-r--r--", t.Add(25 * time.Hour)}, {"README.md", "file", 811, "-rw-r--r--", t.Add(-40 * day)},
	}
	if rel != "" && rel != "." {
		es = []entry{{"2026-11-30.log", "file", 182_004, "-rw-r--r--", t}, {"2026-12-01.log", "file", 64_310, "-rw-r--r--", t.Add(20 * time.Hour)}, {"settings.json", "file", 1290, "-rw-r--r--", t}}
	}
	b, _ := json.Marshal(map[string]any{"entries": es, "truncated": false})
	return string(b) + "\n"
}

// ---------------------------------------------------------------- images

func (e *Engine) imgSummary(i *Img, uses int) map[string]any {
	tags := i.Tags
	if len(tags) == 0 {
		tags = []string{}
	}
	return map[string]any{"Id": i.ID, "ParentId": "", "RepoTags": tags, "RepoDigests": orEmpty(i.Digests), "Created": i.Created.Unix(),
		"Size": i.Size, "SharedSize": -1, "Labels": i.Labels, "Containers": uses,
		"Descriptor": map[string]any{"mediaType": "application/vnd.oci.image.index.v1+json", "digest": "sha256:" + hexID("desc:"+i.ID), "size": 856}}
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (e *Engine) listImages(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	uses := map[string]int{}
	for _, c := range e.containers(true) {
		if id, ok := c.Config["__imageID"].(string); ok {
			uses[id]++
		} else if img := e.findImg(c.image()); img != nil {
			uses[img.ID]++
		}
	}
	out := []map[string]any{}
	for _, i := range e.images() {
		out = append(out, e.imgSummary(i, uses[i.ID]))
	}
	writeJSON(w, 200, out)
}

func (e *Engine) imageGet(w http.ResponseWriter, r *http.Request) {
	rest := r.PathValue("rest")
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case strings.HasSuffix(rest, "/json"):
		i := e.findImg(strings.TrimSuffix(rest, "/json"))
		if i == nil {
			errJSON(w, 404, "No such image: "+strings.TrimSuffix(rest, "/json"))
			return
		}
		writeJSON(w, 200, imgInspect(i))
	case strings.HasSuffix(rest, "/history"):
		i := e.findImg(strings.TrimSuffix(rest, "/history"))
		if i == nil {
			errJSON(w, 404, "No such image")
			return
		}
		out := []map[string]any{}
		for k := len(i.History) - 1; k >= 0; k-- {
			h := i.History[k]
			id := "<missing>"
			tags := []string{}
			if k == len(i.History)-1 {
				id, tags = i.ID, orEmpty(i.Tags)
			}
			out = append(out, map[string]any{"Id": id, "Created": i.Created.Add(-h.Ago + time.Duration(k)*time.Second).Unix(), "CreatedBy": h.CreatedBy, "Tags": tags, "Size": h.Size, "Comment": "buildkit.dockerfile.v0"})
		}
		writeJSON(w, 200, out)
	case strings.HasSuffix(rest, "/get"):
		w.Header().Set("Content-Type", "application/x-tar")
		_, _ = io.Copy(w, io.LimitReader(zeroReader{}, 1<<20))
	default:
		errJSON(w, 404, "page not found")
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func imgInspect(i *Img) map[string]any {
	exposed := map[string]any{}
	for _, x := range i.Exposed {
		exposed[x] = map[string]any{}
	}
	vols := map[string]any{}
	for _, v := range i.Volumes {
		vols[v] = map[string]any{}
	}
	layers := []string{}
	for k, h := range i.History {
		if h.Size > 0 {
			layers = append(layers, "sha256:"+hexID(fmt.Sprintf("layer:%s:%d", i.ID, k)))
		}
	}
	os, arch, _ := strings.Cut(i.Platform, "/")
	return map[string]any{
		"Id": i.ID, "RepoTags": orEmpty(i.Tags), "RepoDigests": orEmpty(i.Digests), "Parent": "", "Comment": "buildkit.dockerfile.v0",
		"Created": i.Created.UTC().Format(time.RFC3339Nano), "DockerVersion": "", "Author": "",
		"Config": map[string]any{"User": i.User, "ExposedPorts": exposed, "Env": i.Env, "Cmd": nilIfEmpty(i.Cmd), "Entrypoint": nilIfEmpty(i.Entrypoint),
			"Volumes": vols, "WorkingDir": i.WorkDir, "Labels": i.Labels, "ArgsEscaped": true, "OnBuild": nil},
		"Architecture": arch, "Os": os, "Size": i.Size,
		"GraphDriver": map[string]any{"Name": "overlay2", "Data": map[string]string{"MergedDir": "/var/lib/docker/overlay2/" + hexID("m:"+i.ID) + "/merged"}},
		"RootFS":      map[string]any{"Type": "layers", "Layers": layers},
		"Metadata":    map[string]any{"LastTagTime": i.Created.UTC().Format(time.RFC3339Nano)},
		"Descriptor":  map[string]any{"mediaType": "application/vnd.oci.image.index.v1+json", "digest": "sha256:" + hexID("desc:"+i.ID), "size": 856},
	}
}

func (e *Engine) imageTag(w http.ResponseWriter, r *http.Request) {
	ref, ok := strings.CutSuffix(r.PathValue("rest"), "/tag")
	if !ok {
		errJSON(w, 404, "page not found")
		return
	}
	q := r.URL.Query()
	tag := q.Get("repo") + ":" + q.Get("tag")
	if q.Get("tag") == "" {
		tag = q.Get("repo") + ":latest"
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.findImg(ref)
	if i == nil {
		errJSON(w, 404, "No such image: "+ref)
		return
	}
	for _, o := range e.imgs {
		o.Tags = slices.DeleteFunc(o.Tags, func(t string) bool { return normRef(t) == normRef(tag) })
	}
	i.Tags = append(i.Tags, tag)
	e.emit("image", "tag", i.ID, map[string]string{"name": tag})
	w.WriteHeader(201)
}

func (e *Engine) removeImage(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("rest")
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.findImg(ref)
	if i == nil {
		errJSON(w, 404, "No such image: "+ref)
		return
	}
	out := []map[string]string{}
	// Removing by tag or digest with other references left only untags.
	n := normRef(ref)
	for _, t := range i.Tags {
		if normRef(t) == n && len(i.Tags)+len(i.Digests) > 1 {
			i.Tags = slices.DeleteFunc(i.Tags, func(x string) bool { return x == t })
			e.emit("image", "untag", i.ID, map[string]string{"name": t})
			writeJSON(w, 200, []map[string]string{{"Untagged": t}})
			return
		}
	}
	for _, d := range i.Digests {
		if normRef(d) == n && len(i.Tags)+len(i.Digests) > 1 {
			i.Digests = slices.DeleteFunc(i.Digests, func(x string) bool { return x == d })
			writeJSON(w, 200, []map[string]string{{"Untagged": d}})
			return
		}
	}
	for _, c := range e.containers(true) {
		if c.Config["__imageID"] == i.ID || e.findImg(c.image()) == i {
			errJSON(w, 409, fmt.Sprintf("conflict: unable to delete %s (cannot be forced) - image is being used by running container %s", strings.TrimPrefix(i.ID, "sha256:")[:12], c.ID[:12]))
			return
		}
	}
	for _, t := range i.Tags {
		out = append(out, map[string]string{"Untagged": t})
	}
	out = append(out, map[string]string{"Deleted": i.ID})
	e.imgs = slices.DeleteFunc(e.imgs, func(x *Img) bool { return x == i })
	e.emit("image", "delete", i.ID, map[string]string{"name": i.ID})
	writeJSON(w, 200, out)
}

func (e *Engine) pruneImages(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	del := []map[string]string{}
	var space int64
	e.imgs = slices.DeleteFunc(e.imgs, func(i *Img) bool {
		if len(i.Tags) == 0 && strings.HasPrefix(i.ID, "sha256:"+hexID("dangling:" + e.P.Name)[:4]) {
			del = append(del, map[string]string{"Deleted": i.ID})
			space += i.Size
			return true
		}
		return false
	})
	writeJSON(w, 200, map[string]any{"ImagesDeleted": del, "SpaceReclaimed": space})
}

func (e *Engine) pull(w http.ResponseWriter, r *http.Request) {
	from := r.URL.Query().Get("fromImage")
	tag := r.URL.Query().Get("tag")
	if tag == "" {
		tag = "latest"
	}
	ref := from + ":" + tag
	isDigest := strings.HasPrefix(tag, "sha256:")
	if isDigest {
		ref = from + "@" + tag
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	send := func(m map[string]any) {
		_ = enc.Encode(m)
		flush(w)
	}
	e.mu.Lock()
	existing := e.findImg(ref)
	e.mu.Unlock()
	if existing != nil && !isDigest {
		send(map[string]any{"status": "Pulling from " + strings.TrimPrefix(from, "docker.io/"), "id": tag})
		send(map[string]any{"status": "Digest: " + strings.SplitN(firstStr(existing.Digests), "@", 2)[len(strings.SplitN(firstStr(existing.Digests), "@", 2))-1]})
		send(map[string]any{"status": "Status: Image is up to date for " + ref})
		return
	}
	layers := []string{hexID("l1:" + ref)[:12], hexID("l2:" + ref)[:12], hexID("l3:" + ref)[:12], hexID("l4:" + ref)[:12]}
	if isDigest {
		send(map[string]any{"status": "Pulling from " + strings.TrimPrefix(from, "docker.io/"), "id": tag})
	} else {
		send(map[string]any{"status": "Pulling from " + strings.TrimPrefix(from, "docker.io/"), "id": tag})
	}
	for _, l := range layers {
		send(map[string]any{"status": "Pulling fs layer", "progressDetail": map[string]any{}, "id": l})
	}
	sizes := []int64{3_620_000, 29_150_000, 1_202_000, 512}
	for k, l := range layers {
		for p := int64(1); p <= 4; p++ {
			cur := sizes[k] * p / 4
			send(map[string]any{"status": "Downloading", "progressDetail": map[string]any{"current": cur, "total": sizes[k]}, "progress": fmt.Sprintf("[%s>%s] %.1fMB/%.1fMB", strings.Repeat("=", int(p*12)), strings.Repeat(" ", int(48-p*12)), float64(cur)/1e6, float64(sizes[k])/1e6), "id": l})
			// An update pulls by digest: slow enough for shot 59 to catch the
			// progress bar part-way.
			if isDigest {
				time.Sleep(350 * time.Millisecond)
			} else {
				time.Sleep(60 * time.Millisecond)
			}
		}
		send(map[string]any{"status": "Download complete", "progressDetail": map[string]any{}, "id": l})
	}
	for _, l := range layers {
		send(map[string]any{"status": "Extracting", "progressDetail": map[string]any{"current": 1, "total": 1}, "id": l})
		send(map[string]any{"status": "Pull complete", "progressDetail": map[string]any{}, "id": l})
	}
	e.mu.Lock()
	var digest string
	if isDigest {
		digest = tag
		if img, ok := e.P.Registry[tag]; ok {
			if i := e.findImg(img.ID); i != nil {
				if !slices.Contains(i.Digests, fullRepo(from)+"@"+tag) {
					i.Digests = append(i.Digests, fullRepo(from)+"@"+tag)
				}
			} else {
				cp := *img
				cp.Tags = nil
				cp.Digests = []string{fullRepo(from) + "@" + tag}
				cp.StackOnly = ""
				e.imgs = append(e.imgs, &cp)
			}
		} else if e.findImg(ref) == nil {
			e.imgs = append(e.imgs, newPulledImg(from, "", tag))
		}
	} else {
		digest = "sha256:" + hexID("digest:"+ref)
		// A stack image pulled by tag before it is "deployed".
		found := false
		for _, i := range e.imgs {
			for _, t := range i.Tags {
				if normRef(t) == normRef(ref) {
					found = true
				}
			}
		}
		if !found {
			e.imgs = append(e.imgs, newPulledImg(from, tag, digest))
		}
	}
	e.emit("image", "pull", ref, map[string]string{"name": ref})
	e.mu.Unlock()
	send(map[string]any{"status": "Digest: " + digest})
	send(map[string]any{"status": "Status: Downloaded newer image for " + strings.TrimPrefix(ref, "docker.io/")})
}

func firstStr(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func newPulledImg(from, tag, digest string) *Img {
	ref := from
	if tag != "" {
		ref = from + ":" + tag
	}
	img := makeImg(imgSpec{Ref: ref, MB: 64 + int64(len(ref)*5), Ago: 4 * day, Exposed: []string{"8080/tcp"}, Cmd: []string{"/app/start"}}, "pulled:", "digest:")
	if tag == "" {
		img.Tags = nil
		img.Digests = []string{fullRepo(from) + "@" + digest}
	}
	return img
}

func (e *Engine) load(w http.ResponseWriter, r *http.Request) {
	n, _ := io.Copy(io.Discard, r.Body)
	e.mu.Lock()
	img := makeImg(imgSpec{Ref: "backup-tools:local", MB: max(1, n/MiB), Ago: 2 * day}, "loaded:", "loaded:")
	img.Digests = nil
	e.imgs = append(e.imgs, img)
	e.emit("image", "load", img.ID, map[string]string{"name": "backup-tools:local"})
	e.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	writeJSON(w, 200, map[string]string{"stream": "Loaded image: backup-tools:local\n"})
}

func (e *Engine) save(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/x-tar")
	_, _ = io.Copy(w, io.LimitReader(zeroReader{}, 4<<20))
}

// build reads the Dockerfile from the context and streams classic builder
// output.
func (e *Engine) build(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := q.Get("dockerfile")
	if name == "" {
		name = "Dockerfile"
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	var rd io.Reader = bytes.NewReader(raw)
	if gz, err := gzip.NewReader(bytes.NewReader(raw)); err == nil {
		rd = gz
	}
	df := "FROM alpine:3.20\nCMD [\"/bin/sh\"]\n"
	tr := tar.NewReader(rd)
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		if strings.TrimPrefix(h.Name, "./") == name {
			b, _ := io.ReadAll(io.LimitReader(tr, 1<<20))
			df = string(b)
		}
	}
	tags := q["t"]
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	send := func(m map[string]any) {
		_ = enc.Encode(m)
		flush(w)
		time.Sleep(120 * time.Millisecond)
	}
	var steps []string
	sc := bufio.NewScanner(strings.NewReader(df))
	cont := ""
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if strings.HasSuffix(ln, "\\") {
			cont += strings.TrimSuffix(ln, "\\") + " "
			continue
		}
		steps = append(steps, cont+ln)
		cont = ""
	}
	send(map[string]any{"stream": fmt.Sprintf("Sending build context to Docker daemon  %.2fkB\r\r\n", float64(len(raw))/1000)})
	prev := ""
	for k, s := range steps {
		send(map[string]any{"stream": fmt.Sprintf("Step %d/%d : %s\n", k+1, len(steps), s)})
		upper := strings.ToUpper(strings.SplitN(s, " ", 2)[0])
		switch upper {
		case "FROM":
			from := strings.Fields(s)[1]
			send(map[string]any{"stream": fmt.Sprintf(" ---> %s\n", hexID("from:" + from)[:12])})
			prev = hexID("from:" + from)[:12]
			continue
		case "RUN":
			send(map[string]any{"stream": fmt.Sprintf(" ---> Running in %s\n", hexID(fmt.Sprintf("run:%d", k))[:12])})
			for _, l := range buildOutput(s) {
				send(map[string]any{"stream": l + "\n"})
			}
			send(map[string]any{"stream": fmt.Sprintf(" ---> Removed intermediate container %s\n", hexID(fmt.Sprintf("run:%d", k))[:12])})
		default:
			if upper != "COPY" && upper != "ADD" {
				send(map[string]any{"stream": fmt.Sprintf(" ---> Running in %s\n", hexID(fmt.Sprintf("meta:%d", k))[:12])})
				send(map[string]any{"stream": fmt.Sprintf(" ---> Removed intermediate container %s\n", hexID(fmt.Sprintf("meta:%d", k))[:12])})
			}
		}
		prev = hexID(fmt.Sprintf("step:%d:%s", k, s))[:12]
		send(map[string]any{"stream": fmt.Sprintf(" ---> %s\n", prev)})
	}
	id := "sha256:" + hexID("built:"+df+strings.Join(tags, ","))
	send(map[string]any{"aux": map[string]string{"ID": id}})
	send(map[string]any{"stream": fmt.Sprintf("Successfully built %s\n", prev)})
	e.mu.Lock()
	img := makeImg(imgSpec{Ref: firstStr(tags), MB: 58, Ago: 0}, "built:", "built:")
	img.ID, img.Digests, img.Tags = id, nil, tags
	e.imgs = append(e.imgs, img)
	e.mu.Unlock()
	for _, t := range tags {
		send(map[string]any{"stream": fmt.Sprintf("Successfully tagged %s\n", t)})
	}
}

func buildOutput(step string) []string {
	switch {
	case strings.Contains(step, "apk add"):
		return []string{"fetch https://dl-cdn.alpinelinux.org/alpine/v3.20/main/x86_64/APKINDEX.tar.gz", "fetch https://dl-cdn.alpinelinux.org/alpine/v3.20/community/x86_64/APKINDEX.tar.gz",
			"(1/6) Installing ca-certificates (20240705-r0)", "(2/6) Installing brotli-libs (1.1.0-r2)", "(3/6) Installing c-ares (1.33.1-r0)", "(4/6) Installing libcurl (8.11.0-r2)",
			"(5/6) Installing curl (8.11.0-r2)", "(6/6) Installing tzdata (2024b-r0)", "Executing busybox-1.36.1-r29.trigger", "Executing ca-certificates-20240705-r0.trigger", "OK: 13 MiB in 21 packages"}
	case strings.Contains(step, "npm"):
		return []string{"added 312 packages, and audited 313 packages in 9s", "found 0 vulnerabilities"}
	case strings.Contains(step, "go build"):
		return []string{"go: downloading github.com/go-chi/chi/v5 v5.2.1"}
	}
	return nil
}

func (e *Engine) distribution(w http.ResponseWriter, r *http.Request) {
	ref, ok := strings.CutSuffix(r.PathValue("rest"), "/json")
	if !ok {
		errJSON(w, 404, "page not found")
		return
	}
	d, ok := e.P.Distribution[normRef(ref)]
	if !ok {
		errJSON(w, 404, "manifest unknown: manifest unknown")
		return
	}
	writeJSON(w, 200, map[string]any{
		"Descriptor": map[string]any{"mediaType": "application/vnd.oci.image.index.v1+json", "digest": d, "size": 1609},
		"Platforms":  []map[string]string{{"architecture": "amd64", "os": "linux"}, {"architecture": "arm64", "os": "linux", "variant": "v8"}},
	})
}

// ---------------------------------------------------------------- networks

func (e *Engine) netDoc(n *Net, withCtrs bool) map[string]any {
	cfg := []map[string]string{}
	if n.Subnet != "" {
		cfg = append(cfg, map[string]string{"Subnet": n.Subnet, "Gateway": n.Gateway})
	}
	d := map[string]any{"Name": n.Name, "Id": n.ID, "Created": n.Created.UTC().Format(time.RFC3339Nano), "Scope": n.Scope, "Driver": n.Driver,
		"EnableIPv4": true, "EnableIPv6": false, "IPAM": map[string]any{"Driver": "default", "Options": nil, "Config": cfg},
		"Internal": n.Internal, "Attachable": n.Attachable, "Ingress": false, "ConfigFrom": map[string]string{"Network": ""}, "ConfigOnly": false,
		"Options": n.Options, "Labels": n.Labels, "Containers": map[string]any{}}
	if withCtrs {
		cs := map[string]any{}
		for _, c := range e.containers(false) {
			if ep, ok := c.Networks[n.Name]; ok {
				v4 := ""
				if ep.IP != "" {
					v4 = ep.IP + "/16"
				}
				cs[c.ID] = map[string]any{"Name": c.Name, "EndpointID": hexID("ep:" + c.ID + n.Name), "MacAddress": ep.MAC, "IPv4Address": v4, "IPv6Address": ""}
			}
		}
		d["Containers"] = cs
	}
	return d
}

func (e *Engine) listNetworks(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []map[string]any{}
	for _, n := range e.networks() {
		out = append(out, e.netDoc(n, false))
	}
	writeJSON(w, 200, out)
}

func (e *Engine) inspectNetwork(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := e.findNet(r.PathValue("id"))
	if n == nil {
		errJSON(w, 404, "network "+r.PathValue("id")+" not found")
		return
	}
	writeJSON(w, 200, e.netDoc(n, true))
}

func (e *Engine) createNetwork(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name       string
		Driver     string
		Internal   bool
		Attachable bool
		Labels     map[string]string
		Options    map[string]string
		IPAM       struct {
			Config []struct{ Subnet, Gateway string }
		}
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.findNet(body.Name) != nil {
		errJSON(w, 409, "network with name "+body.Name+" already exists")
		return
	}
	n := &Net{ID: hexID("net:new:" + body.Name), Name: body.Name, Driver: body.Driver, Scope: "local", Internal: body.Internal, Attachable: body.Attachable,
		Created: time.Now(), Labels: body.Labels, Options: body.Options}
	if n.Driver == "" {
		n.Driver = "bridge"
	}
	if len(body.IPAM.Config) > 0 {
		n.Subnet, n.Gateway = body.IPAM.Config[0].Subnet, body.IPAM.Config[0].Gateway
	} else {
		k := 40 + len(e.nets)
		n.Subnet, n.Gateway = fmt.Sprintf("172.%d.0.0/16", k), fmt.Sprintf("172.%d.0.1", k)
	}
	if n.Labels == nil {
		n.Labels = map[string]string{}
	}
	if n.Options == nil {
		n.Options = map[string]string{}
	}
	e.nets = append(e.nets, n)
	e.emit("network", "create", n.ID, map[string]string{"name": n.Name, "type": n.Driver})
	writeJSON(w, 201, map[string]string{"Id": n.ID, "Warning": ""})
}

func (e *Engine) removeNetwork(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := e.findNet(r.PathValue("id"))
	if n == nil {
		errJSON(w, 404, "network not found")
		return
	}
	e.nets = slices.DeleteFunc(e.nets, func(x *Net) bool { return x == n })
	e.emit("network", "destroy", n.ID, map[string]string{"name": n.Name, "type": n.Driver})
	w.WriteHeader(204)
}

func (e *Engine) connectNetwork(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Container      string
		EndpointConfig map[string]any
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
	e.mu.Lock()
	defer e.mu.Unlock()
	n := e.findNet(r.PathValue("id"))
	c := e.findCtr(body.Container)
	if n == nil || c == nil {
		errJSON(w, 404, "not found")
		return
	}
	c.Networks[n.Name] = &Endpoint{MAC: macOf(c.ID + n.Name), Aliases: anyStrings(body.EndpointConfig["Aliases"])}
	if c.State == "running" {
		e.allocIPs(c)
	}
	e.emit("network", "connect", n.ID, map[string]string{"name": n.Name, "type": n.Driver, "container": c.ID})
	w.WriteHeader(200)
}

func (e *Engine) disconnectNetwork(w http.ResponseWriter, r *http.Request) {
	var body struct{ Container string }
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
	e.mu.Lock()
	defer e.mu.Unlock()
	n := e.findNet(r.PathValue("id"))
	c := e.findCtr(body.Container)
	if n == nil || c == nil {
		errJSON(w, 404, "not found")
		return
	}
	delete(c.Networks, n.Name)
	e.emit("network", "disconnect", n.ID, map[string]string{"name": n.Name, "type": n.Driver, "container": c.ID})
	w.WriteHeader(200)
}

// ---------------------------------------------------------------- volumes

func volDoc(v *Vol) map[string]any {
	return map[string]any{"CreatedAt": v.Created.UTC().Format(time.RFC3339), "Driver": v.Driver, "Labels": v.Labels,
		"Mountpoint": "/var/lib/docker/volumes/" + v.Name + "/_data", "Name": v.Name, "Options": nil, "Scope": "local"}
}

func (e *Engine) listVolumes(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []map[string]any{}
	for _, v := range e.volumes() {
		out = append(out, volDoc(v))
	}
	writeJSON(w, 200, map[string]any{"Volumes": out, "Warnings": nil})
}

func (e *Engine) inspectVolume(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.findVol(r.PathValue("name"))
	if v == nil {
		errJSON(w, 404, "get "+r.PathValue("name")+": no such volume")
		return
	}
	writeJSON(w, 200, volDoc(v))
}

func (e *Engine) createVolume(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name, Driver string
		Labels       map[string]string
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
	e.mu.Lock()
	defer e.mu.Unlock()
	if body.Name == "" {
		body.Name = hexID(fmt.Sprintf("vol:%d", time.Now().UnixNano()))
	}
	v := e.findVol(body.Name)
	if v == nil {
		v = &Vol{Name: body.Name, Driver: "local", Created: time.Now(), Labels: body.Labels}
		if v.Labels == nil {
			v.Labels = map[string]string{}
		}
		e.vols = append(e.vols, v)
		e.emit("volume", "create", v.Name, map[string]string{"driver": "local"})
	}
	writeJSON(w, 201, volDoc(v))
}

func (e *Engine) removeVolume(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.findVol(r.PathValue("name"))
	if v == nil {
		errJSON(w, 404, "no such volume")
		return
	}
	if e.volUsers(v.Name) > 0 && !qbool(r, "force") {
		errJSON(w, 409, "remove "+v.Name+": volume is in use")
		return
	}
	e.vols = slices.DeleteFunc(e.vols, func(x *Vol) bool { return x == v })
	e.emit("volume", "destroy", v.Name, map[string]string{"driver": "local"})
	w.WriteHeader(204)
}

// ---------------------------------------------------------------- exec

type execState struct {
	ctr     string
	cmd     []string
	tty     bool
	running bool
	exit    int
}

func (e *Engine) execCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Cmd []string
		Tty bool
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.findCtr(r.PathValue("id"))
	if c == nil {
		errJSON(w, 404, "No such container")
		return
	}
	if c.State != "running" {
		errJSON(w, 409, "container "+c.ID+" is not running")
		return
	}
	e.seq++
	id := hexID(fmt.Sprintf("exec:%d:%d", e.seq, time.Now().UnixNano()))
	e.execs[id] = &execState{ctr: c.ID, cmd: body.Cmd, tty: body.Tty}
	if body.Tty {
		e.emit("container", "exec_create: "+strings.Join(body.Cmd, " "), c.ID, merge(ctrAttrs(c), "execID", id))
	}
	writeJSON(w, 201, map[string]string{"Id": id})
}

func (e *Engine) execStart(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	ex := e.execs[r.PathValue("id")]
	e.mu.Unlock()
	if ex == nil {
		errJSON(w, 404, "No such exec instance")
		return
	}
	var opts struct{ Detach bool }
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&opts)
	if opts.Detach || r.Header.Get("Upgrade") == "" {
		ex.exit = 0
		w.WriteHeader(200)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		errJSON(w, 500, "no hijack")
		return
	}
	conn, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = buf.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	_ = buf.Flush()
	e.mu.Lock()
	ex.running = true
	c := e.findCtr(ex.ctr)
	e.mu.Unlock()
	defer func() { e.mu.Lock(); ex.running = false; e.mu.Unlock() }()
	if c == nil {
		return
	}
	runShell(c, e, conn, bufio.NewReader(io.MultiReader(buf.Reader, conn)))
}

func (e *Engine) execInspect(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ex := e.execs[r.PathValue("id")]
	if ex == nil {
		errJSON(w, 404, "No such exec instance")
		return
	}
	writeJSON(w, 200, map[string]any{"ID": r.PathValue("id"), "Running": ex.running, "ExitCode": ex.exit, "Pid": 4242, "ContainerID": ex.ctr,
		"ProcessConfig": map[string]any{"tty": ex.tty, "entrypoint": firstStr(ex.cmd), "arguments": []string{}, "privileged": false}, "OpenStdin": true, "OpenStdout": true, "OpenStderr": true})
}

// ---------------------------------------------------------------- events

func (e *Engine) events(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f map[string]map[string]bool
	if fs := q.Get("filters"); fs != "" {
		_ = json.Unmarshal([]byte(fs), &f)
	}
	match := func(ev Event) bool {
		if t := f["type"]; len(t) > 0 && !t[ev.Type] {
			return false
		}
		if cs := f["container"]; len(cs) > 0 {
			if ev.Type != "container" || !(cs[ev.ID] || cs[ev.Attrs["name"]]) {
				return false
			}
		}
		return true
	}
	ch := make(chan Event, 256)
	e.mu.Lock()
	var hist []Event
	if s := q.Get("since"); s != "" {
		sec, _ := strconv.ParseFloat(s, 64)
		since := time.Unix(int64(sec), 0)
		for _, ev := range e.evts {
			if !ev.At.Before(since) {
				hist = append(hist, ev)
			}
		}
	}
	e.subs[ch] = true
	e.mu.Unlock()
	defer func() { e.mu.Lock(); delete(e.subs, ch); e.mu.Unlock() }()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	flush(w)
	enc := json.NewEncoder(w)
	send := func(ev Event) error {
		if !match(ev) {
			return nil
		}
		m := map[string]any{"Type": ev.Type, "Action": ev.Action, "Actor": map[string]any{"ID": ev.ID, "Attributes": ev.Attrs},
			"scope": "local", "time": ev.At.Unix(), "timeNano": ev.At.UnixNano()}
		if ev.Type == "container" {
			m["status"], m["id"], m["from"] = ev.Action, ev.ID, ev.Attrs["image"]
		}
		if err := enc.Encode(m); err != nil {
			return err
		}
		flush(w)
		return nil
	}
	for _, ev := range hist {
		if send(ev) != nil {
			return
		}
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			if send(ev) != nil {
				return
			}
		}
	}
}

var _ = base64.StdEncoding
