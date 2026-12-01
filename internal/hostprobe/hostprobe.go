// Package hostprobe reads a host's own resource counters (CPU, load,
// memory, swap, network) and facts (GPUs) from its /proc. It runs on the
// host: in process for the server's local host, and inside the agent for
// agent hosts, where Handler serves it at AgentPath over the tunnel's
// agent streams and the server reads it with NewRemote.
//
// The probe returns raw cumulative counters only; the server turns two
// consecutive reads into rates, so the agent stays stateless. Everything a
// probe returns is checked with Counters.Check / Facts.Check before the
// server uses it: an agent is not trusted beyond its own host.
//
// This file is the contract shared by the server, the agent and the
// metrics collector (Milestone 5, Phase A). local.go, remote.go,
// handler.go (Area B1) and gpu.go (Area B3) implement it.
package hostprobe

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"time"
	"unicode"
	"unicode/utf8"
)

// CPUTimes are cumulative CPU times in jiffies (USER_HZ ticks), all CPUs
// together: the first "cpu" line of /proc/stat.
type CPUTimes struct {
	User    uint64 `json:"user"`
	Nice    uint64 `json:"nice"`
	System  uint64 `json:"system"`
	Idle    uint64 `json:"idle"`
	IOWait  uint64 `json:"iowait"`
	IRQ     uint64 `json:"irq"`
	SoftIRQ uint64 `json:"softirq"`
	Steal   uint64 `json:"steal"`
}

// Total is the sum of all fields (saturating at MaxUint64).
func (c CPUTimes) Total() uint64 {
	var t uint64
	for _, v := range []uint64{c.User, c.Nice, c.System, c.Idle, c.IOWait, c.IRQ, c.SoftIRQ, c.Steal} {
		if t+v < t {
			return math.MaxUint64
		}
		t += v
	}
	return t
}

// IdleAll is the not-busy time: Idle plus IOWait (saturating).
func (c CPUTimes) IdleAll() uint64 {
	if c.Idle+c.IOWait < c.Idle {
		return math.MaxUint64
	}
	return c.Idle + c.IOWait
}

// NetIf is one network interface's byte counters since boot.
type NetIf struct {
	Name string `json:"name"` // ^[A-Za-z0-9_.:@-]{1,15}$
	Rx   uint64 `json:"rx"`
	Tx   uint64 `json:"tx"`
}

// Counter sources.
const (
	SourceHost      = "host"      // the host's /proc, mounted at /host/proc
	SourceContainer = "container" // the container's own /proc (no mount)
)

// Counters are one read of a host's counters.
type Counters struct {
	Time      time.Time `json:"time"`   // the host's clock; informational only (the server uses its own)
	Source    string    `json:"source"` // SourceHost | SourceContainer
	BootID    string    `json:"bootId"` // /proc/sys/kernel/random/boot_id: a change means "counters reset"
	CPUs      int       `json:"cpus"`
	CPU       CPUTimes  `json:"cpu"`
	Load1     float64   `json:"load1"`
	Load5     float64   `json:"load5"`
	Load15    float64   `json:"load15"`
	MemTotal  uint64    `json:"memTotal"` // bytes
	MemAvail  uint64    `json:"memAvailable"`
	SwapTotal uint64    `json:"swapTotal"`
	SwapFree  uint64    `json:"swapFree"`
	// Net lists the physical-looking interfaces of the host's network
	// namespace; nil means unavailable (see Notes).
	Net []NetIf `json:"net"`
	// Notes say why something is missing, with the fix ("add
	// - /proc:/host/proc:ro …").
	Notes []string `json:"notes"`
}

// GPU is one NVIDIA GPU the host's driver lists.
type GPU struct {
	Index int    `json:"index"` // order of the PCI bus address (nvidia-smi's default order)
	UUID  string `json:"uuid"`  // ^GPU-[0-9a-f-]{36}$
	Model string `json:"model"` // ≤ 128 printable characters
	BusID string `json:"busId"` // ^[0-9a-fA-F:.]{1,32}$
}

// Facts are a host's slowly changing properties.
type Facts struct {
	ProcMounted bool  `json:"procMounted"` // /host/proc is the host's /proc
	GPUs        []GPU `json:"gpus"`        // from /proc/driver/nvidia; empty = none seen
}

// Probe reads one host.
type Probe interface {
	Counters(ctx context.Context) (Counters, error)
	Facts(ctx context.Context) (Facts, error)
}

const (
	// FeatureHost is listed in the agent's /agent/v1/info "features".
	FeatureHost = "host"
	// AgentPath is the agent's host API prefix: GET AgentPath+"/counters"
	// and GET AgentPath+"/facts" (reached only through agent streams).
	AgentPath = "/agent/v1/host"
	// HostProcPath is where the optional compose line
	// "- /proc:/host/proc:ro" mounts the host's /proc (fixed, no env).
	HostProcPath = "/host/proc"
	// OwnProcPath is the container's own /proc (the fallback).
	OwnProcPath = "/proc"
	// ComposeLine is the volume line the notes ask for.
	ComposeLine = "- /proc:/host/proc:ro"
)

// Limits on what a probe may answer (Check) and read.
const (
	MaxAnswerBytes   = 64 << 10  // one JSON answer from an agent
	MaxProcFileBytes = 256 << 10 // one /proc file read by the local probe
	MaxCPUs          = 1024
	MaxLoad          = 1e6
	MaxMemBytes      = 1 << 50
	MaxNetIfs        = 32
	MaxNotes         = 8
	MaxNoteBytes     = 256
	MaxBootID        = 64
	MaxGPUs          = 16
	MaxGPUModel      = 128
)

var (
	// ErrNotSupported: the agent predates host metrics (0.4 answers 404).
	ErrNotSupported = errors.New("host metrics need agent 0.5 or later: update the agent")
	// ErrUnavailable is matched by every error of an Unsupported probe.
	ErrUnavailable = errors.New("host metrics are not available")
)

var (
	reNetIf  = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,15}$`)
	reGPUID  = regexp.MustCompile(`^GPU-[0-9a-fA-F-]{36}$`)
	reBusID  = regexp.MustCompile(`^[0-9a-fA-F:.]{1,32}$`)
	reBootID = regexp.MustCompile(`^[0-9a-fA-F-]*$`)
)

// ValidNetIfName reports whether s is an acceptable interface name.
func ValidNetIfName(s string) bool { return reNetIf.MatchString(s) }

// UnavailableError is the error of an Unsupported probe; its text is the
// reason shown to the user.
type UnavailableError struct{ Reason string }

func (e *UnavailableError) Error() string { return e.Reason }

// Is makes errors.Is(err, ErrUnavailable) true.
func (e *UnavailableError) Is(target error) bool { return target == ErrUnavailable }

// Unsupported returns a probe whose calls fail with reason (an
// *UnavailableError).
func Unsupported(reason string) Probe {
	if reason == "" {
		reason = ErrUnavailable.Error()
	}
	return unsupported{reason}
}

type unsupported struct{ reason string }

func (u unsupported) Counters(context.Context) (Counters, error) {
	return Counters{}, &UnavailableError{u.reason}
}

func (u unsupported) Facts(context.Context) (Facts, error) {
	return Facts{}, &UnavailableError{u.reason}
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

func printableText(s string, max int) bool {
	if len(s) > max || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// Check bounds every field. The server calls it on every answer, local or
// remote, before using the numbers.
func (c Counters) Check() error {
	if c.Source != SourceHost && c.Source != SourceContainer {
		return fmt.Errorf("unknown source %q", c.Source)
	}
	if len(c.BootID) > MaxBootID || !reBootID.MatchString(c.BootID) {
		return errors.New("invalid boot id")
	}
	if c.CPUs < 1 || c.CPUs > MaxCPUs {
		return fmt.Errorf("cpus %d out of range 1-%d", c.CPUs, MaxCPUs)
	}
	for _, l := range []float64{c.Load1, c.Load5, c.Load15} {
		if !finite(l) || l < 0 || l > MaxLoad {
			return errors.New("load average out of range")
		}
	}
	for _, v := range []uint64{c.MemTotal, c.MemAvail, c.SwapTotal, c.SwapFree} {
		if v > MaxMemBytes {
			return errors.New("memory value out of range")
		}
	}
	if c.MemAvail > c.MemTotal {
		return errors.New("available memory larger than total")
	}
	if c.SwapFree > c.SwapTotal {
		return errors.New("free swap larger than total")
	}
	if len(c.Net) > MaxNetIfs {
		return fmt.Errorf("more than %d network interfaces", MaxNetIfs)
	}
	seen := make(map[string]bool, len(c.Net))
	for _, n := range c.Net {
		if !ValidNetIfName(n.Name) {
			return fmt.Errorf("invalid interface name %q", n.Name)
		}
		if seen[n.Name] {
			return fmt.Errorf("interface %q listed twice", n.Name)
		}
		seen[n.Name] = true
	}
	if len(c.Notes) > MaxNotes {
		return fmt.Errorf("more than %d notes", MaxNotes)
	}
	for _, n := range c.Notes {
		if !printableText(n, MaxNoteBytes) {
			return errors.New("invalid note")
		}
	}
	return nil
}

// Check bounds the facts: at most MaxGPUs GPUs with valid UUIDs, bus IDs,
// models and indexes.
func (f Facts) Check() error {
	if len(f.GPUs) > MaxGPUs {
		return fmt.Errorf("more than %d GPUs", MaxGPUs)
	}
	for _, g := range f.GPUs {
		if g.Index < 0 || g.Index >= MaxGPUs {
			return fmt.Errorf("GPU index %d out of range", g.Index)
		}
		if !reGPUID.MatchString(g.UUID) {
			return errors.New("invalid GPU UUID")
		}
		if !reBusID.MatchString(g.BusID) {
			return errors.New("invalid GPU bus ID")
		}
		if !printableText(g.Model, MaxGPUModel) {
			return errors.New("invalid GPU model")
		}
	}
	return nil
}
