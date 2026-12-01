package metrics

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// reContainerID: a container ID as the engine lists it.
var reContainerID = regexp.MustCompile(`^[0-9a-fA-F]{12,64}$`)

// Disk use is measured every metricsDiskMinutes per host with the disk
// helper (docker.RunStatfsHelper): BoxShip's own image on that host,
// run as nobody with the engine's data root and "/" bound read-only. The
// last result is cached per host; a failure keeps the previous result and
// sets a note.

// Disk helper notes.
const (
	NoteDiskNoContainer = "disk usage needs BoxShip to run in a container on this host"
	NoteDiskOldAgent    = "disk usage needs agent 0.5 or later: update the agent"
)

type diskState struct {
	disks   []Disk // data root first, then "/"
	lastTry time.Time
	running bool
	note    string
}

// Disk returns the last disk helper result of a host (nil: none yet).
func (c *Collector) Disk(hostID string) []Disk {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := c.disk[hostID]; d != nil && len(d.disks) > 0 {
		return append([]Disk(nil), d.disks...)
	}
	return nil
}

// dataRootDisk is the first disk of the host's last result (the Docker
// data root's file system), or nil.
func (c *Collector) dataRootDisk(hostID string) *Disk {
	if d := c.Disk(hostID); len(d) > 0 {
		return &d[0]
	}
	return nil
}

// maybeDisk starts the disk helper for h in the background when it is due.
func (c *Collector) maybeDisk(h hosts.Host, api docker.API, s settings.Server, now time.Time) {
	every := s.MetricsDiskEvery()
	if every <= 0 || c.base.Err() != nil {
		return
	}
	c.mu.Lock()
	st := c.disk[h.ID]
	if st == nil {
		st = &diskState{}
		c.disk[h.ID] = st
	}
	if st.running || (!st.lastTry.IsZero() && now.Sub(st.lastTry) < every) {
		c.mu.Unlock()
		return
	}
	st.running, st.lastTry = true, now
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		ctx, cancel := context.WithTimeout(c.base, diskTimeout)
		defer cancel()
		disks, note := c.measureDisk(ctx, h, api, now)
		c.mu.Lock()
		defer c.mu.Unlock()
		st.running = false
		st.note = note
		if note == "" {
			st.disks = disks
		}
	}()
}

// measureDisk runs the helper once: the data root and "/" of h.
func (c *Collector) measureDisk(ctx context.Context, h hosts.Host, api docker.API, now time.Time) ([]Disk, string) {
	if h.SelfContainerID == "" {
		return nil, NoteDiskNoContainer
	}
	self, err := api.InspectContainer(ctx, h.SelfContainerID)
	if err != nil || self.Summary.ImageID == "" {
		return nil, NoteDiskNoContainer
	}
	paths := []string{"/"}
	if info, err := api.Info(ctx); err == nil && validate.DockerDataRoot(info.DockerRootDir) {
		paths = []string{info.DockerRootDir, "/"}
	}
	res, err := docker.RunStatfsHelper(ctx, api, self.Summary.ImageID, paths)
	if err != nil {
		if ctx.Err() == nil {
			c.cfg.Logger.Warn("metrics: disk helper", "host", h.ID, "err", err)
		}
		if h.Kind == hosts.KindAgent && errors.Is(err, docker.ErrStatfsFailed) {
			// An older agent image has no "statfs" helper.
			return nil, NoteDiskOldAgent
		}
		return nil, cleanNote("disk usage could not be measured: " + err.Error())
	}
	out := make([]Disk, 0, len(res))
	for _, r := range res {
		out = append(out, Disk{Path: r.Path, Used: r.Used, Total: r.Total, At: now.Unix()})
	}
	return out, ""
}
