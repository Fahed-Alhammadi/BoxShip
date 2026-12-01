package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// hexID is a deterministic 64-hex ID for a seed string.
func hexID(seed string) string {
	s := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(s[:])
}

// Port is one container port (Pub 0 = exposed only).
type Port struct {
	Priv, Pub uint16
	Proto     string
}

// Mount is one container mount.
type Mount struct {
	Type, Name, Source, Dest string
	RW                       bool
}

// Endpoint is a container's attachment to a network.
type Endpoint struct {
	IP, MAC string
	Aliases []string
}

// Load describes a container's resource use (for stats).
type Load struct {
	CPU        float64 // percent of one CPU
	Mem        uint64  // bytes
	MemLimit   uint64  // 0 = host memory
	NetRx      float64 // bytes/s
	NetTx      float64
	BlkR, BlkW float64
	Pids       int
}

// Ctr is one container.
type Ctr struct {
	ID, Name   string
	Created    time.Time
	StartedAt  time.Time
	FinishedAt time.Time
	State      string // created running exited paused
	Health     string // "" none, healthy, starting, unhealthy
	ExitCode   int
	Restarts   int
	Config     map[string]any // engine-shape Config (Image, Env, Cmd, Labels, …)
	HostConfig map[string]any
	Networks   map[string]*Endpoint
	Mounts     []Mount
	Load       Load
	LogKind    string
	StackOnly  string // visible only when <stacks>/<StackOnly>/.up exists
	Helper     bool
	helperCmd  []string
}

func (c *Ctr) image() string { s, _ := c.Config["Image"].(string); return s }
func (c *Ctr) labels() map[string]string {
	switch l := c.Config["Labels"].(type) {
	case map[string]string:
		return l
	case map[string]any:
		out := map[string]string{}
		for k, v := range l {
			out[k], _ = v.(string)
		}
		return out
	}
	return map[string]string{}
}

// Img is one image.
type Img struct {
	ID         string
	Tags       []string
	Digests    []string
	Size       int64
	Created    time.Time
	Labels     map[string]string
	Env        []string
	Cmd        []string
	Entrypoint []string
	WorkDir    string
	User       string
	Exposed    []string
	Volumes    []string
	History    []Hist
	StackOnly  string
	Platform   string // os/arch
}

// Hist is one history layer.
type Hist struct {
	CreatedBy string
	Size      int64
	Ago       time.Duration
}

// Net is one network.
type Net struct {
	ID, Name, Driver, Scope string
	Subnet, Gateway         string
	Internal, Attachable    bool
	Created                 time.Time
	Labels                  map[string]string
	Options                 map[string]string
	StackOnly               string
}

// Vol is one volume.
type Vol struct {
	Name, Driver string
	Created      time.Time
	Labels       map[string]string
	Size         int64
	StackOnly    string
}

// Event is one engine event in the history.
type Event struct {
	Type, Action, ID string
	Attrs            map[string]string
	At               time.Time
}

// Engine is the fake's state.
type Engine struct {
	mu sync.Mutex
	P  *Profile
	t0 time.Time

	stacksDir string
	sockDest  string

	ctrs  []*Ctr
	imgs  []*Img
	nets  []*Net
	vols  []*Vol
	evts  []Event
	execs map[string]*execState
	subs  map[chan Event]bool
	seq   int
}

// Profile is a host's static data.
type Profile struct {
	Name, EngineID, Version, API, OS, Kernel, Arch string
	NCPU                                           int
	MemTotal                                       uint64
	Runtimes                                       []string
	CDI                                            []string
	GPUs                                           []GPU
	DiskTotal, DiskUsed                            uint64
	HostCPU                                        float64 // percent of all CPUs
	HostMemUsed, SwapTotal, SwapUsed               uint64
	NetRx, NetTx                                   float64 // bytes/s
	Load1                                          float64
	Files                                          map[string]string // host files the bind helper can read
	Distribution                                   map[string]string // ref → registry digest
	Registry                                       map[string]*Img   // digest → image a pull by digest adds
	SelfID                                         string
}

// GPU is one fake NVIDIA GPU.
type GPU struct{ Model, UUID, Bus string }

// visible reports whether a stack-only object exists right now.
func (e *Engine) visible(stack string) bool {
	if stack == "" {
		return true
	}
	if e.stacksDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(e.stacksDir, stack, ".up"))
	return err == nil
}

func (e *Engine) containers(all bool) []*Ctr {
	out := []*Ctr{}
	for _, c := range e.ctrs {
		if !e.visible(c.StackOnly) {
			continue
		}
		if !all && c.State != "running" && c.State != "paused" {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (e *Engine) findCtr(ref string) *Ctr {
	ref = strings.TrimPrefix(ref, "/")
	for _, c := range e.ctrs {
		if !e.visible(c.StackOnly) {
			continue
		}
		if c.ID == ref || c.Name == ref {
			return c
		}
	}
	if len(ref) >= 4 {
		for _, c := range e.ctrs {
			if e.visible(c.StackOnly) && strings.HasPrefix(c.ID, ref) {
				return c
			}
		}
	}
	return nil
}

func (e *Engine) images() []*Img {
	out := []*Img{}
	for _, i := range e.imgs {
		if e.visible(i.StackOnly) {
			out = append(out, i)
		}
	}
	return out
}

// findImg resolves an ID (full, short, with or without sha256:), a tag
// ("x" = "x:latest", docker.io/ and library/ prefixes ignored) or repo@digest.
func (e *Engine) findImg(ref string) *Img {
	norm := normRef(ref)
	for _, i := range e.images() {
		id := strings.TrimPrefix(i.ID, "sha256:")
		r := strings.TrimPrefix(ref, "sha256:")
		if i.ID == ref || id == r || (len(r) >= 6 && strings.HasPrefix(id, r)) {
			return i
		}
		for _, t := range i.Tags {
			if normRef(t) == norm {
				return i
			}
		}
		for _, d := range i.Digests {
			if normRef(d) == norm {
				return i
			}
		}
	}
	return nil
}

// normRef normalises an image reference for comparison.
func normRef(r string) string {
	r = strings.TrimPrefix(r, "docker.io/")
	r = strings.TrimPrefix(r, "library/")
	if !strings.Contains(r, "@") {
		slash := strings.LastIndex(r, "/")
		if strings.LastIndex(r, ":") <= slash {
			r += ":latest"
		}
	}
	return r
}

func (e *Engine) networks() []*Net {
	out := []*Net{}
	for _, n := range e.nets {
		if e.visible(n.StackOnly) {
			out = append(out, n)
		}
	}
	return out
}

func (e *Engine) findNet(ref string) *Net {
	for _, n := range e.networks() {
		if n.ID == ref || n.Name == ref || (len(ref) >= 6 && strings.HasPrefix(n.ID, ref)) {
			return n
		}
	}
	return nil
}

func (e *Engine) volumes() []*Vol {
	out := []*Vol{}
	for _, v := range e.vols {
		if e.visible(v.StackOnly) {
			out = append(out, v)
		}
	}
	return out
}

func (e *Engine) findVol(name string) *Vol {
	for _, v := range e.volumes() {
		if v.Name == name {
			return v
		}
	}
	return nil
}

// emit records an event and sends it to live subscribers. Caller holds e.mu.
func (e *Engine) emit(typ, action, id string, attrs map[string]string) {
	ev := Event{Type: typ, Action: action, ID: id, Attrs: attrs, At: time.Now()}
	e.evts = append(e.evts, ev)
	if len(e.evts) > 5000 {
		e.evts = e.evts[len(e.evts)-5000:]
	}
	for ch := range e.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func ctrAttrs(c *Ctr) map[string]string {
	a := map[string]string{"name": c.Name, "image": c.image()}
	for k, v := range c.labels() {
		if strings.HasPrefix(k, "com.docker.compose.project") && !strings.Contains(k, "config") && !strings.Contains(k, "working") ||
			k == "com.docker.compose.service" || strings.HasPrefix(k, "org.opencontainers.image.title") {
			a[k] = v
		}
	}
	return a
}

// statusText is the list "Status" column.
func statusText(c *Ctr, now time.Time) string {
	switch c.State {
	case "running", "paused":
		s := "Up " + human(now.Sub(c.StartedAt))
		if c.State == "paused" {
			s += " (Paused)"
		} else if c.Health == "healthy" {
			s += " (healthy)"
		} else if c.Health == "starting" {
			s += " (health: starting)"
		} else if c.Health == "unhealthy" {
			s += " (unhealthy)"
		}
		return s
	case "created":
		return "Created"
	}
	return fmt.Sprintf("Exited (%d) %s ago", c.ExitCode, human(now.Sub(c.FinishedAt)))
}

// human is Docker's units.HumanDuration.
func human(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s < 1:
		return "Less than a second"
	case s == 1:
		return "1 second"
	case s < 60:
		return fmt.Sprintf("%d seconds", s)
	}
	m := int(d.Minutes())
	switch {
	case m == 1:
		return "About a minute"
	case m < 60:
		return fmt.Sprintf("%d minutes", m)
	}
	h := int(math.Round(d.Hours()))
	switch {
	case h == 1:
		return "About an hour"
	case h < 48:
		return fmt.Sprintf("%d hours", h)
	case h < 24*7*2:
		return fmt.Sprintf("%d days", h/24)
	case h < 24*30*2:
		return fmt.Sprintf("%d weeks", h/24/7)
	case h < 24*365*2:
		return fmt.Sprintf("%d months", h/24/30)
	}
	return fmt.Sprintf("%d years", h/24/365)
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
