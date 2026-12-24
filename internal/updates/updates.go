// Package updates is BoxShip's image update feature (Milestone 6,
// spec §5.12): the background digest checker (checker.go and its
// helpers), the update and rollback engine (apply*.go) and the update jobs
// (jobs.go) that every update, rollback and self-update runs as.
//
// This file is the contract shared with the HTTP API and the web app: the
// JSON shapes below are what the browser receives.
package updates

import (
	"encoding/json"
	"errors"
	"time"
)

// Status is the update state of one (host, image reference, image ID).
type Status string

// Statuses.
const (
	StatusCurrent      Status = "current"       // the running image is the tag's current image
	StatusAvailable    Status = "available"     // the registry has a newer image for the tag
	StatusPulled       Status = "pulled"        // a newer image for the tag is already on the host; recreate to use it
	StatusNotCheckable Status = "not-checkable" // digest-pinned, image ID, local/built/loaded image, unparseable ref
	StatusError        Status = "error"         // the last check failed (reason; the last good result is kept in LastOK*)
	StatusIgnored      Status = "ignored"       // the remote digest is on the ignore list
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	switch s {
	case StatusCurrent, StatusAvailable, StatusPulled, StatusNotCheckable, StatusError, StatusIgnored:
		return true
	}
	return false
}

// HasUpdate reports whether s offers an update (available or pulled).
func (s Status) HasUpdate() bool { return s == StatusAvailable || s == StatusPulled }

// Sources of a check result.
const (
	SourceHub    = "hub"    // the server asked Docker Hub with HEAD
	SourceEngine = "engine" // the host's engine was asked (GET /distribution/{ref}/json)
)

// Check is the result for one image reference and image ID on a host.
type Check struct {
	HostID       string     `json:"hostId"`
	ImageRef     string     `json:"imageRef"` // as the containers use it, normalised ("docker.io/library/nginx:1.27")
	ImageID      string     `json:"imageId"`  // sha256:… the containers run
	Status       Status     `json:"status"`
	Reason       string     `json:"reason,omitempty"`
	LocalDigest  string     `json:"localDigest,omitempty"`  // the repo digest of ImageID for that repository
	RemoteDigest string     `json:"remoteDigest,omitempty"` // what the tag points to in the registry
	Source       string     `json:"source"`                 // SourceHub | SourceEngine | "" (not checked)
	CheckedAt    time.Time  `json:"checkedAt"`
	LastOKAt     *time.Time `json:"lastOkAt,omitempty"`
}

// Target is one row of GET /api/hosts/{h}/updates.
type Target struct {
	Check
	Containers []ContainerRef `json:"containers"`
	Rollback   *Rollback      `json:"rollback,omitempty"` // a manual rollback is possible
}

// ContainerRef is a container that runs a target's image.
type ContainerRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Stack     string `json:"stack,omitempty"`   // BoxShip stack (managed) or compose project (external)
	Service   string `json:"service,omitempty"` // compose service
	Managed   bool   `json:"managed"`           // Stack is a BoxShip stack
	Protected bool   `json:"protected"`         // BoxShip's own: self-update only
	State     string `json:"state"`
	// Auto: an administrator set this container (or its BoxShip stack)
	// to update automatically. AutoFailedAt: when the automatic update to
	// the offered version failed (it is not tried again for that version).
	Auto         bool       `json:"auto"`
	AutoFailedAt *time.Time `json:"autoFailedAt,omitempty"`
}

// Rollback is a kept previous image that a manual rollback restores.
type Rollback struct {
	ID         int64     `json:"id"`
	OldImageID string    `json:"oldImageId"`
	NewImageID string    `json:"newImageId"`
	Tag        string    `json:"tag"` // boxship-rollback:…
	At         time.Time `json:"at"`
	Expires    time.Time `json:"expires"`
}

// HostSummary is a host's update counts (dashboard, host cards, tab badge).
type HostSummary struct {
	HostID       string     `json:"hostId"`
	Available    int        `json:"available"` // containers (not images) with available or pulled
	Stacks       int        `json:"stacks"`    // stacks with at least one
	NotCheckable int        `json:"notCheckable"`
	Errors       int        `json:"errors"`
	LastRun      *time.Time `json:"lastRun,omitempty"`
	NextRun      *time.Time `json:"nextRun,omitempty"`
	Running      bool       `json:"running"` // a check of this host is in progress
}

// HostUpdates is GET /api/hosts/{h}/updates.
type HostUpdates struct {
	Summary HostSummary `json:"summary"`
	Targets []Target    `json:"targets"`
	// StackRollbacks is what Roll back does to each stack that offers it:
	// its last update, with exactly the services that go back.
	StackRollbacks []StackRollback `json:"stackRollbacks,omitempty"`
}

// Summary is GET /api/updates/summary (only the hosts the caller may use).
type Summary struct {
	Enabled       bool           `json:"enabled"`
	IntervalHours int            `json:"intervalHours"`
	Total         int            `json:"total"` // containers with an update, over Hosts
	Hosts         []HostSummary  `json:"hosts"`
	BoxShip       BoxShipSummary `json:"boxShip"`
}

// BoxShipSummary is the dashboard's view of BoxShip's own
// version: Available is only {version} (details are admin only, in
// selfupdate.SystemUpdate).
type BoxShipSummary struct {
	Current   string            `json:"current"`
	Available *AvailableSummary `json:"available,omitempty"`
}

// AvailableSummary is a newer BoxShip version.
type AvailableSummary struct {
	Version string `json:"version"`
}

// JobKind is what an update job does.
type JobKind string

// Job kinds.
const (
	JobContainer         JobKind = "container"
	JobStack             JobKind = "stack"
	JobHostAll           JobKind = "host-all"
	JobRollbackContainer JobKind = "rollback-container"
	JobRollbackStack     JobKind = "rollback-stack"
	JobServer            JobKind = "server"
	JobAgent             JobKind = "agent"
	JobAgentsAll         JobKind = "agents-all"
	// JobEditContainer is a saved change of a container's settings
	// (Updater.BeginEdit). It is a job only so that recovery and the locks
	// know about it: Jobs.Start refuses the kind, a clean end deletes it,
	// and the history shows it only when something was left to recover.
	JobEditContainer JobKind = "edit-container"
)

// Valid reports whether k is a kind Jobs.Start accepts.
func (k JobKind) Valid() bool {
	switch k {
	case JobContainer, JobStack, JobHostAll, JobRollbackContainer, JobRollbackStack, JobServer, JobAgent, JobAgentsAll:
		return true
	}
	return false
}

// Global reports whether a job of this kind locks every host (BoxShip's
// own updates).
func (k JobKind) Global() bool { return k == JobServer || k == JobAgentsAll }

// JobStatus is the state of a job (or of one item of a job).
type JobStatus string

// Job statuses. JobPending and JobSkipped are for items only.
const (
	JobRunning     JobStatus = "running"
	JobDone        JobStatus = "done"
	JobFailed      JobStatus = "failed"
	JobRolledBack  JobStatus = "rolled-back"
	JobHandedOver  JobStatus = "handed-over" // a server self-update: the updater helper finishes it
	JobInterrupted JobStatus = "interrupted" // the server stopped while it ran
	JobPending     JobStatus = "pending"     // an item not started yet
	JobSkipped     JobStatus = "skipped"     // an item after the first failure (or an offline agent)
)

// Final reports whether s ends a job.
func (s JobStatus) Final() bool {
	switch s {
	case JobDone, JobFailed, JobRolledBack, JobInterrupted:
		return true
	}
	return false
}

// Job is one update, rollback or self-update run on the server.
type Job struct {
	ID        string     `json:"id"` // 16 random hex
	Kind      JobKind    `json:"kind"`
	HostID    string     `json:"hostId,omitempty"`
	Target    string     `json:"target"` // container name, stack name, "boxship"
	Status    JobStatus  `json:"status"`
	Error     string     `json:"error,omitempty"`
	Steps     []Step     `json:"steps"`           // ≤ MaxSteps, each ≤ MaxStepText; pull progress collapsed to a few lines
	Items     []JobItem  `json:"items,omitempty"` // host-all and agents-all: one per target, in order
	StartedBy int64      `json:"startedBy"`       // 0 = unknown (deleted user)
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	// Progress is where a running job is; nil before the first stage and
	// once the job ended. Kept in memory only.
	Progress *Progress `json:"progress,omitempty"`
	// Plan is the update's structured undo plan (tags, pins, containers it
	// will touch), saved before the first change so restart recovery and the
	// sweep never depend on step text. Not sent to clients.
	Plan json.RawMessage `json:"-"`
}

// Progress says how far a running job is: stage Step of Steps (Label says
// what it does) and, for a download, how much of it is done. For a job
// with Items it describes the item that runs now.
type Progress struct {
	Step  int    `json:"step"` // 1-based
	Steps int    `json:"steps"`
	Label string `json:"label"`
	// Percent of this stage, 0-100; nil when the stage cannot be measured
	// (replacing a container, waiting for it to be healthy).
	Percent *int `json:"percent,omitempty"`
	// DoneBytes of TotalBytes downloaded so far (0 when not known).
	DoneBytes  int64 `json:"doneBytes,omitempty"`
	TotalBytes int64 `json:"totalBytes,omitempty"`
}

// Step levels.
const (
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// Step is one line of a job's log.
type Step struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"` // LevelInfo | LevelWarn | LevelError
	Text  string    `json:"text"`
}

// JobItem is one target of a host-all or agents-all job.
type JobItem struct {
	Kind   JobKind   `json:"kind"`
	Target string    `json:"target"`
	HostID string    `json:"hostId,omitempty"`
	Status JobStatus `json:"status"` // pending, running, done, failed, rolled-back, skipped
	Error  string    `json:"error,omitempty"`
	// Digest is what the item installs (a stack: its services' digests,
	// sorted and joined with ",").
	Digest string `json:"digest,omitempty"`
	// PreviousImage is the image ID the container ran before; NewImage the
	// one it runs after (set only when the item is done). Containers only.
	PreviousImage string `json:"previousImage,omitempty"`
	NewImage      string `json:"newImage,omitempty"`
	// Services are a stack's updated services (stacks only).
	Services []JobService `json:"services,omitempty"`
}

// JobService is one updated service of a stack item.
type JobService struct {
	Service       string `json:"service"`
	PreviousImage string `json:"previousImage,omitempty"`
	NewImage      string `json:"newImage,omitempty"` // set only when the item is done
}

// ErrNotBuilt is returned by the parts of Milestone 6 that are still
// stubs (Phase A skeleton).
var ErrNotBuilt = errors.New("not built yet")
