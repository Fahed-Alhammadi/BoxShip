package server

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// GPU support per host (Milestone 5, Task B3.2): availability from the
// engine (an "nvidia" runtime or nvidia.com/gpu CDI devices in docker
// info), the GPU list from the host probe (/proc/driver/nvidia). Load and
// temperature come from the GPU helper, see gpu_readings.go.

const (
	gpuCacheTTL     = 5 * time.Minute  // a good answer
	gpuErrorTTL     = 30 * time.Second // the engine did not answer
	gpuRefreshEvery = 10 * time.Second // ?refresh=1 at most this often per host
	gpuCallTimeout  = 10 * time.Second // engine info and probe facts, each
	gpuPruneAfter   = 10 * time.Minute // entries not asked for this long are dropped
	gpuMaxCDI       = 16               // CDI device names kept for display
	gpuMaxReason    = 256              // bytes of an error text shown as the reason

	gpuRuntimeName = "nvidia"

	gpuReasonNoRuntime = "NVIDIA GPUs found, but Docker has no NVIDIA runtime: install the NVIDIA Container Toolkit and restart Docker"
	gpuReasonNone      = "Docker reports no NVIDIA runtime and no NVIDIA CDI devices on this host"
)

// Names from the engine (an agent host's engine is untrusted input).
var (
	reRuntimeName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	reGPUCDIName  = regexp.MustCompile(`^nvidia\.com/gpu=[A-Za-z0-9_.:-]{1,128}$`)
)

// gpuState is the GPU area's server state: the per-host GPUInfo cache.
// Its zero value is ready to use.
type gpuState struct {
	mu      sync.Mutex
	entries map[string]*gpuEntry
}

type gpuEntry struct {
	info      GPUInfo
	at        time.Time     // when info was read; zero = never
	used      time.Time     // last asked for (pruning)
	ttl       time.Duration // how long info stays fresh
	refreshed time.Time     // last forced refresh
	wait      chan struct{} // non-nil while a read runs (closed when done)
}

// gpuInfo returns host h's GPU support (engine info plus the host probe's
// GPU list), cached for 5 minutes per host. api is h's engine (nil or
// failing for an offline host). Callers check host access first.
func (s *server) gpuInfo(ctx context.Context, h hosts.Host, api docker.API) GPUInfo {
	return s.gpuInfoFor(ctx, h, api, false)
}

// gpuInfoFor is gpuInfo; refresh bypasses the cache, at most once per
// gpuRefreshEvery per host (more often answers from the cache). Concurrent
// callers for one host share one read.
func (s *server) gpuInfoFor(ctx context.Context, h hosts.Host, api docker.API, refresh bool) GPUInfo {
	g := &s.gpuState
	g.mu.Lock()
	if g.entries == nil {
		g.entries = map[string]*gpuEntry{}
	}
	now := s.now()
	for id, old := range g.entries { // forget hosts nobody asked about lately (deleted hosts…)
		if old.wait == nil && now.Sub(old.used) > gpuPruneAfter {
			delete(g.entries, id)
		}
	}
	e := g.entries[h.ID]
	if e == nil {
		e = &gpuEntry{}
		g.entries[h.ID] = e
	}
	for e.wait != nil { // a read is running: share it
		wait := e.wait
		g.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return gpuUnknown(ctx.Err())
		}
		g.mu.Lock()
		refresh = false // the read that just finished is fresh
	}
	now = s.now()
	e.used = now
	fresh := !e.at.IsZero() && now.Sub(e.at) < e.ttl
	if refresh && now.Sub(e.refreshed) >= gpuRefreshEvery {
		e.refreshed = now
		fresh = false
	}
	if fresh {
		info := cloneGPUInfo(e.info)
		g.mu.Unlock()
		return info
	}
	e.wait = make(chan struct{})
	g.mu.Unlock()

	// Detached from the caller: a cancelled request must not cache an error
	// for everyone else.
	info, ttl := s.readGPUInfo(context.WithoutCancel(ctx), h, api)

	g.mu.Lock()
	e.info, e.at, e.ttl = info, s.now(), ttl
	close(e.wait)
	e.wait = nil
	g.mu.Unlock()
	return cloneGPUInfo(info)
}

// readGPUInfo asks h's engine and probe; ttl is how long the answer may be
// cached.
func (s *server) readGPUInfo(ctx context.Context, h hosts.Host, api docker.API) (GPUInfo, time.Duration) {
	info := GPUInfo{CDI: []string{}, Devices: []hostprobe.GPU{}}
	ttl := gpuCacheTTL

	var engineErr error
	if api == nil {
		engineErr = errors.New(cmp.Or(h.Error, "the host is offline"))
	} else {
		cctx, cancel := context.WithTimeout(ctx, gpuCallTimeout)
		hi, err := api.Info(cctx)
		cancel()
		if err != nil {
			engineErr = err
		} else {
			info.Runtime = slices.Contains(hi.Runtimes, gpuRuntimeName)
			if reRuntimeName.MatchString(hi.DefaultRuntime) {
				info.DefaultRuntime = hi.DefaultRuntime
			}
			for _, d := range hi.CDIDevices {
				if reGPUCDIName.MatchString(d) && len(info.CDI) < gpuMaxCDI {
					info.CDI = append(info.CDI, d)
				}
			}
		}
	}

	pctx, cancel := context.WithTimeout(ctx, gpuCallTimeout)
	facts, err := s.hostProbe(h).Facts(pctx)
	cancel()
	if err == nil {
		err = facts.Check()
	}
	if err == nil {
		info.Source = hostprobe.SourceHost
		if len(facts.GPUs) > 0 {
			info.Devices = slices.Clone(facts.GPUs)
		}
	} else if !errors.Is(err, hostprobe.ErrNotSupported) && !errors.Is(err, hostprobe.ErrUnavailable) {
		ttl = gpuErrorTTL // a failed read (timeout, bad answer) is retried soon
	}

	info.Available = info.Runtime || len(info.CDI) > 0
	switch {
	case engineErr != nil:
		info.Reason = "could not read Docker's runtimes: " + safeReason(engineErr.Error())
		ttl = gpuErrorTTL
	case info.Available:
	case len(info.Devices) > 0:
		info.Reason = gpuReasonNoRuntime
	default:
		info.Reason = gpuReasonNone
	}
	return info, ttl
}

// safeReason makes an error text (possibly from a compromised agent) fit
// for display: printable characters only, no bidi or other format
// controls, at most gpuMaxReason bytes.
func safeReason(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsPrint(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Bidi_Control, r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > gpuMaxReason {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// gpuUnknown is the answer when the caller gave up waiting.
func gpuUnknown(err error) GPUInfo {
	return GPUInfo{CDI: []string{}, Devices: []hostprobe.GPU{}, Reason: "GPU support not checked: " + err.Error()}
}

func cloneGPUInfo(i GPUInfo) GPUInfo {
	i.CDI = slices.Clone(i.CDI)
	i.Devices = slices.Clone(i.Devices)
	return i
}
