// Package metrics collects host and container resource metrics (Milestone
// 5): a collector samples every online host once per interval and stores
// the samples (internal/store), and a live hub polls a host while a browser
// watches it.
//
// This file holds the JSON types shared with the web app (web/src/api/
// types.ts mirrors them) and the server's handlers. It is part of the
// Phase A contract: fields are not renamed in Phase B.
package metrics

import "errors"

// HostPoint is one host sample (history bucket or live frame). Nil fields
// were not measured (shown as gaps, never as 0).
type HostPoint struct {
	T         int64    `json:"t"`   // unix seconds (start of the bucket)
	CPU       *float64 `json:"cpu"` // % of all CPUs, 0-100
	Load1     *float64 `json:"load1"`
	MemUsed   *int64   `json:"memUsed"` // total − available
	MemTotal  *int64   `json:"memTotal"`
	SwapUsed  *int64   `json:"swapUsed"`
	SwapTotal *int64   `json:"swapTotal"`
	NetRx     *float64 `json:"netRx"` // bytes/s
	NetTx     *float64 `json:"netTx"`
	DiskUsed  *int64   `json:"diskUsed"` // Docker data root's file system (last helper result)
	DiskTotal *int64   `json:"diskTotal"`
	Running   *int     `json:"running"` // running containers
}

// ContainerPoint is one container sample.
type ContainerPoint struct {
	T        int64    `json:"t"`
	CPU      *float64 `json:"cpu"` // 100 = one full CPU (like docker stats)
	MemUsed  *int64   `json:"memUsed"`
	MemLimit *int64   `json:"memLimit"`
	NetRx    *float64 `json:"netRx"` // bytes/s
	NetTx    *float64 `json:"netTx"`
	BlkRead  *float64 `json:"blkRead"` // bytes/s
	BlkWrite *float64 `json:"blkWrite"`
}

// History is a bucketed series.
type History[T any] struct {
	Range  string `json:"range"`  // "1h" | "6h" | "24h" | "72h" | "168h"
	Step   int    `json:"step"`   // seconds per point (max(interval, range/MaxPoints))
	Points []T    `json:"points"` // oldest first; buckets without data are left out
}

// MaxPoints caps the points of one history answer.
const MaxPoints = 360

// Disk is one file system's use, from the disk helper.
type Disk struct {
	Path  string `json:"path"` // "/" or the Docker data root
	Used  int64  `json:"used"`
	Total int64  `json:"total"`
	At    int64  `json:"at"` // unix seconds of the measurement
}

// Live frame types.
const (
	FrameSample = "sample"
	FrameError  = "error"
)

// HostLive is one frame of the live socket: {"type":"sample",…} or
// {"type":"error","message":…}.
type HostLive struct {
	Type string `json:"type"`
	HostPoint
	Source  string   `json:"source"` // "host" | "container"
	Notes   []string `json:"notes,omitempty"`
	Message string   `json:"message,omitempty"` // type "error"
}

// HostSummary is one card on the home dashboard.
type HostSummary struct {
	HostID  string     `json:"hostId"`
	Latest  *HostPoint `json:"latest"` // nil until the first tick
	CPU     []float64  `json:"cpu"`    // last 60 min, one value per tick (sparkline)
	Mem     []float64  `json:"mem"`    // % used
	Disk    []Disk     `json:"disk"`
	Running int        `json:"running"`
	Stopped int        `json:"stopped"`
	GPUs    int        `json:"gpus"` // from the server's gpuInfo; 0 = none or unknown
	Notes   []string   `json:"notes"`
}

// Summary is GET /api/metrics/summary.
type Summary struct {
	Enabled  bool `json:"enabled"`  // history on (settings)
	Interval int  `json:"interval"` // seconds
	// RetentionHours is how long history is kept (settings), so every
	// user's range picker offers only ranges that have data.
	RetentionHours int           `json:"retentionHours"`
	Hosts          []HostSummary `json:"hosts"`
}

// ContainerRow is one row of a host's container table.
type ContainerRow struct {
	Name        string          `json:"name"`
	ContainerID string          `json:"containerId"`
	Latest      *ContainerPoint `json:"latest"`
	CPU         []float64       `json:"cpu"` // last 60 min
}

// HostMetrics is GET /api/hosts/{h}/metrics.
type HostMetrics struct {
	Host   History[HostPoint] `json:"host"`
	Disk   []Disk             `json:"disk"`
	Source string             `json:"source"` // "host" | "container" | "" (no probe answer yet)
	Notes  []string           `json:"notes"`
}

// Limits of the live hub.
const (
	MaxLivePerHost = 32
	MaxLiveTotal   = 256
)

// ErrBusy: too many live views (per host or in total).
var ErrBusy = errors.New("too many live views")
