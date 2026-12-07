package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// GPU readings per host (load, temperature, memory, power, fan): read with
// the GPU helper (docker.RunGPUHelper: the host's nvidia-smi in a locked
// container from BoxShip's own image on that host), only when somebody
// asks, and cached for a few seconds per host. Nothing is stored.

const (
	gpuReadingsTTL      = 8 * time.Second  // a good answer (the page asks every 10 s)
	gpuReadingsErrorTTL = 30 * time.Second // a failed read is not repeated sooner
	gpuReadingsTimeout  = 25 * time.Second // one helper run
	gpuReadingsPrune    = 10 * time.Minute

	gpuNoteOffline     = "the host is offline"
	gpuNoteNoAccess    = "Docker on this host cannot give a container a GPU, so BoxShip cannot read the GPUs either"
	gpuNoteNoContainer = "GPU readings need BoxShip to run in a container on this host"
	gpuNoteNoSMI       = "nvidia-smi could not be started on this host. BoxShip 1.11 or later is needed there (update the agent), with the NVIDIA Container Toolkit"
)

// GPUReadings is GET /api/hosts/{h}/gpus/readings.
type GPUReadings struct {
	Readings []docker.GPUReading `json:"readings"`
	At       int64               `json:"at"`             // Unix seconds of the reading; 0: none
	Note     string              `json:"note,omitempty"` // why there are no readings
}

type gpuReadingsState struct {
	mu      sync.Mutex
	entries map[string]*gpuReadingsEntry
}

type gpuReadingsEntry struct {
	r    GPUReadings
	at   time.Time
	used time.Time
	ttl  time.Duration
	wait chan struct{} // non-nil while a read runs
}

// handleHostGPUReadings answers the host's GPUReadings. A host without
// readings is not an error: the note says why.
func (s *server) handleHostGPUReadings(w http.ResponseWriter, r *http.Request) {
	h, api, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.gpuReadings(r.Context(), h, api))
}

// gpuReadings returns host h's GPU readings, at most gpuReadingsTTL old.
// Concurrent callers for one host share one helper run.
func (s *server) gpuReadings(ctx context.Context, h hosts.Host, api docker.API) GPUReadings {
	g := &s.gpuReadingsState
	g.mu.Lock()
	if g.entries == nil {
		g.entries = map[string]*gpuReadingsEntry{}
	}
	now := s.now()
	for id, old := range g.entries {
		if old.wait == nil && now.Sub(old.used) > gpuReadingsPrune {
			delete(g.entries, id)
		}
	}
	e := g.entries[h.ID]
	if e == nil {
		e = &gpuReadingsEntry{}
		g.entries[h.ID] = e
	}
	for e.wait != nil {
		wait := e.wait
		g.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return GPUReadings{Readings: []docker.GPUReading{}, Note: "GPU readings not taken: " + ctx.Err().Error()}
		}
		g.mu.Lock()
	}
	now = s.now()
	e.used = now
	if !e.at.IsZero() && now.Sub(e.at) < e.ttl {
		r := cloneGPUReadings(e.r)
		g.mu.Unlock()
		return r
	}
	e.wait = make(chan struct{})
	g.mu.Unlock()

	// Detached from the caller: one closed tab must not fail the read for
	// the others, and the helper is always removed.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gpuReadingsTimeout)
	r := s.readGPUReadings(rctx, h, api)
	cancel()
	ttl := gpuReadingsTTL
	if r.Note != "" {
		ttl = gpuReadingsErrorTTL
	}

	g.mu.Lock()
	e.r, e.at, e.ttl = r, s.now(), ttl
	close(e.wait)
	e.wait = nil
	g.mu.Unlock()
	return cloneGPUReadings(r)
}

func (s *server) readGPUReadings(ctx context.Context, h hosts.Host, api docker.API) GPUReadings {
	none := func(note string) GPUReadings {
		return GPUReadings{Readings: []docker.GPUReading{}, Note: note}
	}
	if api == nil {
		return none(gpuNoteOffline)
	}
	if !s.gpuInfo(ctx, h, api).Available {
		return none(gpuNoteNoAccess)
	}
	if h.SelfContainerID == "" {
		return none(gpuNoteNoContainer)
	}
	self, err := api.InspectContainer(ctx, h.SelfContainerID)
	if err != nil || self.Summary.ImageID == "" {
		return none(gpuNoteNoContainer)
	}
	readings, err := docker.RunGPUHelper(ctx, api, self.Summary.ImageID)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("GPU readings", "host", h.ID, "err", err)
		}
		if errors.Is(err, docker.ErrGPUHelperFailed) {
			return none(safeReason(err.Error()))
		}
		if docker.IsExecMissing(err) {
			return none(gpuNoteNoSMI)
		}
		return none(safeReason("GPU readings could not be taken: " + engineCause(err.Error())))
	}
	return GPUReadings{Readings: readings, At: s.now().Unix()}
}

// engineCause drops the engine's long lead-in to a container start error
// ("…: runc create failed: unable to start container process: error
// during container init: "), so the cause fits in the note.
func engineCause(msg string) string {
	const lead = "error during container init: "
	if i := strings.LastIndex(msg, lead); i >= 0 {
		return msg[i+len(lead):]
	}
	return msg
}

func cloneGPUReadings(r GPUReadings) GPUReadings {
	r.Readings = slices.Clone(r.Readings)
	return r
}
