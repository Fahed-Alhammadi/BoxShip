package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Container state changes with the events a Docker engine sends for them, in
// its order. The API handlers and the fake compose CLI both use these, so a
// change never happens without its events. Callers hold e.mu.

// stopTime is how long a container takes to end after its stop signal.
const stopTime = 600 * time.Millisecond

func (e *Engine) emitCtr(c *Ctr, action string, kv ...string) {
	a := ctrAttrs(c)
	for i := 0; i+1 < len(kv); i += 2 {
		a[kv[i]] = kv[i+1]
	}
	e.emit("container", action, c.ID, a)
}

func (e *Engine) emitNet(n *Net, action, ctrID string) {
	a := map[string]string{"name": n.Name, "type": n.Driver}
	if ctrID != "" {
		a["container"] = ctrID
	}
	e.emit("network", action, n.ID, a)
}

// emitAttached sends the network and volume events of a start or an end.
func (e *Engine) emitAttached(c *Ctr, netAction, volAction string) {
	for _, name := range sortedKeys(c.Networks) {
		if n := e.findNet(name); n != nil {
			e.emitNet(n, netAction, c.ID)
		}
	}
	for _, m := range c.Mounts {
		if m.Type != "volume" {
			continue
		}
		a := map[string]string{"driver": "local", "container": c.ID}
		if volAction == "mount" {
			a["destination"], a["read/write"], a["propagation"] = m.Dest, strconv.FormatBool(m.RW), ""
		}
		e.emit("volume", volAction, m.Name, a)
	}
}

// startCtr starts a stopped or new container.
func (e *Engine) startCtr(c *Ctr) {
	now := time.Now()
	c.State, c.StartedAt, c.ExitCode = "running", now, 0
	e.allocIPs(c)
	e.emitAttached(c, "connect", "mount")
	e.emitCtr(c, "start")
	if c.Helper {
		// A helper does its one job and ends at once.
		e.endCtr(c, 0)
		return
	}
	if c.Health == "" {
		return
	}
	c.Health = "starting"
	go func() {
		time.Sleep(2 * time.Second)
		e.mu.Lock()
		defer e.mu.Unlock()
		if c.State == "running" && c.StartedAt.Equal(now) && slices.Contains(e.ctrs, c) {
			c.Health = "healthy"
			e.emitCtr(c, "health_status: healthy")
		}
	}()
}

// endCtr is the end of a container's process.
func (e *Engine) endCtr(c *Ctr, code int) {
	now := time.Now()
	c.State, c.FinishedAt, c.ExitCode = "exited", now, code
	e.emitAttached(c, "disconnect", "unmount")
	for _, ep := range c.Networks {
		ep.IP = ""
	}
	e.emitCtr(c, "die", "exitCode", strconv.Itoa(code), "execDuration", strconv.Itoa(int(now.Sub(c.StartedAt).Seconds())))
}

// stopCtr stops a running container. It gives up e.mu while the container
// ends, as an engine keeps answering then; the caller must look again at
// whatever it read before.
func (e *Engine) stopCtr(c *Ctr) {
	e.emitCtr(c, "kill", "signal", "15")
	e.mu.Unlock()
	time.Sleep(stopTime)
	e.mu.Lock()
	if !live(c) || !slices.Contains(e.ctrs, c) {
		return // someone else ended or removed it meanwhile
	}
	e.endCtr(c, 0)
	e.emitCtr(c, "stop")
	if auto, _ := c.HostConfig["AutoRemove"].(bool); auto {
		e.destroyCtr(c, true)
	}
}

// destroyCtr removes a container; a running one is killed first.
func (e *Engine) destroyCtr(c *Ctr, volumes bool) {
	if live(c) {
		e.emitCtr(c, "kill", "signal", "9")
		e.endCtr(c, 137)
	}
	e.ctrs = slices.DeleteFunc(e.ctrs, func(x *Ctr) bool { return x == c })
	e.emitCtr(c, "destroy")
	if !volumes {
		return
	}
	for _, m := range c.Mounts { // anonymous volumes go with it
		if m.Type == "volume" && anonymous.MatchString(m.Name) && e.volUsers(m.Name) == 0 {
			if v := e.findVol(m.Name); v != nil {
				e.destroyVol(v)
			}
		}
	}
}

func live(c *Ctr) bool { return c.State == "running" || c.State == "paused" }

var anonymous = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (e *Engine) destroyVol(v *Vol) {
	e.vols = slices.DeleteFunc(e.vols, func(x *Vol) bool { return x == v })
	e.emit("volume", "destroy", v.Name, map[string]string{"driver": v.Driver})
}

func (e *Engine) destroyNet(n *Net) {
	e.nets = slices.DeleteFunc(e.nets, func(x *Net) bool { return x == n })
	e.emitNet(n, "destroy", "")
}

// newNet adds a network with a free subnet.
func (e *Engine) newNet(n Net) *Net {
	e.seq++
	n.ID = hexID(fmt.Sprintf("net:new:%s:%d:%d", n.Name, e.seq, time.Now().UnixNano()))
	n.Scope, n.Created = "local", time.Now()
	if n.Driver == "" {
		n.Driver = "bridge"
	}
	if n.Labels == nil {
		n.Labels = map[string]string{}
	}
	if n.Options == nil {
		n.Options = map[string]string{}
	}
	for k := 40; n.Subnet == ""; k++ {
		s := fmt.Sprintf("172.%d.0.0/16", k)
		if !slices.ContainsFunc(e.nets, func(x *Net) bool { return x.Subnet == s }) {
			n.Subnet, n.Gateway = s, fmt.Sprintf("172.%d.0.1", k)
		}
	}
	e.nets = append(e.nets, &n)
	e.emitNet(&n, "create", "")
	return &n
}

// netUsers counts the containers attached to a network.
func (e *Engine) netUsers(n *Net, running bool) int {
	k := 0
	for _, c := range e.containers(!running) {
		if _, ok := c.Networks[n.Name]; ok {
			k++
		}
	}
	return k
}

var signals = map[string]int{"HUP": 1, "INT": 2, "QUIT": 3, "KILL": 9, "USR1": 10, "USR2": 12, "TERM": 15}

func (e *Engine) killCtr(c *Ctr, signal string) {
	n, err := strconv.Atoi(signal)
	if err != nil {
		if n = signals[strings.TrimPrefix(strings.ToUpper(signal), "SIG")]; n == 0 {
			n = 9
		}
	}
	e.emitCtr(c, "kill", "signal", strconv.Itoa(n))
	if n == 2 || n == 3 || n == 9 || n == 15 {
		e.endCtr(c, 128+n)
	}
}

// updateContainer is POST /containers/{id}/update: limits and restart policy.
func (e *Engine) updateContainer(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		errJSON(w, 400, err.Error())
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.findCtr(r.PathValue("id"))
	if c == nil {
		errJSON(w, 404, "No such container: "+r.PathValue("id"))
		return
	}
	for k, v := range body {
		c.HostConfig[k] = v
	}
	e.emitCtr(c, "update")
	writeJSON(w, 200, map[string]any{"Warnings": []string{}})
}

// ---------------------------------------------------------------- prune

// pruneFlag reads one boolean filter of a prune request.
func pruneFlag(r *http.Request, key string) (value, set bool) {
	var f map[string]any
	_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &f)
	var vals []string
	switch x := f[key].(type) {
	case map[string]any:
		vals = sortedKeys(x)
	case []any:
		vals = anyStrings(x)
	}
	if len(vals) == 0 {
		return false, false
	}
	return vals[0] == "1" || strings.EqualFold(vals[0], "true"), true
}

func (e *Engine) emitPrune(typ string, reclaimed int64) {
	e.emit(typ, "prune", "", map[string]string{"reclaimed": strconv.FormatInt(reclaimed, 10)})
}

func (e *Engine) pruneContainers(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	del := []string{}
	for _, c := range e.containers(true) {
		if !live(c) {
			del = append(del, c.ID)
			e.destroyCtr(c, false)
		}
	}
	e.emitPrune("container", 0)
	writeJSON(w, 200, map[string]any{"ContainersDeleted": del, "SpaceReclaimed": 0})
}

func (e *Engine) pruneNetworks(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	del := []string{}
	for _, n := range e.networks() {
		if !predefined(n) && e.netUsers(n, false) == 0 {
			del = append(del, n.Name)
			e.destroyNet(n)
		}
	}
	e.emitPrune("network", 0)
	writeJSON(w, 200, map[string]any{"NetworksDeleted": del})
}

func predefined(n *Net) bool { return n.Name == "bridge" || n.Name == "host" || n.Name == "none" }

func (e *Engine) pruneVolumes(w http.ResponseWriter, r *http.Request) {
	all, _ := pruneFlag(r, "all")
	e.mu.Lock()
	defer e.mu.Unlock()
	del := []string{}
	var space int64
	for _, v := range e.volumes() {
		if e.volUsers(v.Name) == 0 && (all || anonymous.MatchString(v.Name)) {
			del = append(del, v.Name)
			space += v.Size
			e.destroyVol(v)
		}
	}
	e.emitPrune("volume", space)
	writeJSON(w, 200, map[string]any{"VolumesDeleted": del, "SpaceReclaimed": space})
}

func (e *Engine) pruneImages(w http.ResponseWriter, r *http.Request) {
	dangling, set := pruneFlag(r, "dangling")
	dangling = dangling || !set
	e.mu.Lock()
	defer e.mu.Unlock()
	del := []map[string]string{}
	var space int64
	for _, i := range e.images() {
		if e.imgUser(i) != nil || (dangling && len(i.Tags) > 0) {
			continue
		}
		del = append(del, e.destroyImg(i)...)
		space += i.Size
	}
	e.emitPrune("image", space)
	writeJSON(w, 200, map[string]any{"ImagesDeleted": del, "SpaceReclaimed": space})
}

// imgUser is a container made from the image, or nil.
func (e *Engine) imgUser(i *Img) *Ctr {
	for _, c := range e.containers(true) {
		if id, ok := c.Config["__imageID"].(string); ok {
			if id == i.ID {
				return c
			}
		} else if e.findImg(c.image()) == i {
			return c
		}
	}
	return nil
}

// destroyImg removes an image with all its names.
func (e *Engine) destroyImg(i *Img) []map[string]string {
	out := []map[string]string{}
	for _, ref := range slices.Concat(i.Tags, i.Digests) {
		out = append(out, map[string]string{"Untagged": ref})
		e.emit("image", "untag", i.ID, map[string]string{"name": i.ID})
	}
	e.imgs = slices.DeleteFunc(e.imgs, func(x *Img) bool { return x == i })
	e.emit("image", "delete", i.ID, map[string]string{"name": i.ID})
	return append(out, map[string]string{"Deleted": i.ID})
}

// addPulled adds the image a pull by tag brings, when it is not there yet,
// and sends the pull event (the engine sends it for an up-to-date image too).
func (e *Engine) addPulled(ref string) *Img {
	repo, tag := repoOf(ref), "latest"
	if repo != ref {
		tag = strings.TrimPrefix(ref, repo+":")
	}
	img := e.findImg(ref)
	if img == nil {
		for _, i := range e.imgs { // known to the profile, not pulled so far
			if i.StackOnly != "" && slices.ContainsFunc(i.Tags, func(t string) bool { return normRef(t) == normRef(ref) }) {
				i.StackOnly, img = "", i
			}
		}
	}
	if img == nil {
		img = newPulledImg(repo, tag, "")
		e.imgs = append(e.imgs, img)
		if _, ok := e.P.Distribution[normRef(ref)]; !ok {
			e.P.Distribution[normRef(ref)] = strings.SplitN(img.Digests[0], "@", 2)[1]
		}
	}
	e.emitPull(repo, ":"+tag, img)
	return img
}

func (e *Engine) emitPull(repo, suffix string, img *Img) {
	repo = strings.TrimPrefix(strings.TrimPrefix(repo, "docker.io/"), "library/")
	a := map[string]string{}
	if img != nil {
		a = copyMap(img.Labels)
	}
	a["name"] = repo
	e.emit("image", "pull", repo+suffix, a)
}
