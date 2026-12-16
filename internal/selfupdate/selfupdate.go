// Package selfupdate updates BoxShip itself (Milestone 6, spec §5.5b):
// the server and its agents, from the UI, through a short-lived updater
// helper container that recreates the BoxShip container and rolls
// back when the new one is not healthy.
//
// This file is the contract between the server (which builds the helper),
// the helper (`boxship self-update …`, which parses it) and the web
// app (the JSON types).
//
// STABILITY PROMISE: the helper argv flags (Argv / ParseArgv), the Result
// JSON line, the labels and the `boxship healthcheck [--connected]`
// command are a contract between versions: a 1.0 helper updates to 1.x
// images, so every later 1.x version must keep them as they are.
package selfupdate

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/updates"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Helper identity and fixed paths.
const (
	// HelperLabelValue marks updater helpers: docker.HelperLabel=self-update.
	HelperLabelValue = "self-update"
	// LabelJob carries the update job's ID; LabelTarget the target
	// container's ID.
	LabelJob    = "boxship.update.job"
	LabelTarget = "boxship.update.target"
	// Subcommand is the hidden `boxship` subcommand the helper runs.
	Subcommand = "self-update"
	// SocketInHelper is where the helper sees the host's Docker socket.
	SocketInHelper = "/var/run/docker.sock"
	// HelperNamePrefix starts every helper container's name.
	HelperNamePrefix = "boxship-updater-"

	// Image labels the helper and the server check.
	LabelImageTitle   = "org.opencontainers.image.title"
	LabelImageSource  = "org.opencontainers.image.source"
	LabelImageVersion = "org.opencontainers.image.version"
	// ImageTitle is the title label of every BoxShip image.
	ImageTitle = "BoxShip"
	// ComposeImageLabel is rewritten for the new image when the target
	// has it (docker.ComposeImageValue), so a later `docker compose up -d`
	// sees nothing to change.
	ComposeImageLabel = docker.ComposeImageLabel

	// Kinds.
	KindServer = "server"
	KindAgent  = "agent"

	// MinTimeout and MaxTimeout bound the health wait of the new container.
	MinTimeout = 30 * time.Second
	MaxTimeout = 600 * time.Second
	// DeadlineExtra is added to the timeout for the helper's hard deadline.
	DeadlineExtra = 120 * time.Second

	helperMemory = 64 << 20
	helperPids   = 32
	helperTmpfs  = 1 << 20
)

var reContainerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Args are the helper's arguments. The server builds them, Argv turns them
// into the helper's command line, and the helper reads them back with
// ParseArgv only.
type Args struct {
	Kind        string        // KindServer | KindAgent
	Target      string        // 64-hex container ID
	OldImage    string        // sha256:… the target runs now (and, for 1.x, the helper runs)
	NewImage    string        // sha256:… already on the host, pulled by digest and checked by the caller
	Ref         string        // the normalised tag to move ("ghcr.io/fahed-alhammadi/boxship:latest")
	RollbackTag string        // "boxship-rollback:server" | "boxship-rollback:agent"
	Job         string        // 16 hex
	Timeout     time.Duration // health wait, MinTimeout–MaxTimeout, whole seconds
}

// Validate checks every field.
func (a Args) Validate() error {
	switch {
	case a.Kind != KindServer && a.Kind != KindAgent:
		return fmt.Errorf("kind must be %s or %s", KindServer, KindAgent)
	case !reContainerID.MatchString(a.Target):
		return errors.New("target must be a full container ID")
	case !validate.FullImageID(a.OldImage):
		return errors.New("old image must be a full image ID")
	case !validate.FullImageID(a.NewImage):
		return errors.New("new image must be a full image ID")
	case a.OldImage == a.NewImage:
		return errors.New("the new image is the image that runs now")
	case !validate.JobID(a.Job):
		return errors.New("invalid job ID")
	case a.Timeout < MinTimeout || a.Timeout > MaxTimeout || a.Timeout%time.Second != 0:
		return fmt.Errorf("timeout must be %d-%d whole seconds", int(MinTimeout.Seconds()), int(MaxTimeout.Seconds()))
	case a.RollbackTag != validate.RollbackTag(a.Kind, "", ""):
		return errors.New("invalid rollback tag")
	}
	ref, err := validate.UpdateRef(a.Ref)
	if err != nil {
		return fmt.Errorf("ref: %w", err)
	}
	if ref.String() != a.Ref {
		return errors.New("ref must be a normalised reference (" + ref.String() + ")")
	}
	return nil
}

// flagNames are the helper's flags, in Argv order.
var flagNames = []string{"--kind", "--target", "--old-image", "--new-image", "--ref", "--rollback-tag", "--job", "--timeout"}

// Argv is the helper's command line: Subcommand, then each flag and its
// value. It is the only way the server builds the command.
func (a Args) Argv() []string {
	vals := []string{a.Kind, a.Target, a.OldImage, a.NewImage, a.Ref, a.RollbackTag, a.Job,
		strconv.Itoa(int(a.Timeout / time.Second))}
	out := make([]string, 0, 1+2*len(flagNames))
	out = append(out, Subcommand)
	for i, f := range flagNames {
		out = append(out, f, vals[i])
	}
	return out
}

// ParseArgv reads the helper's arguments (what follows Subcommand): every
// flag exactly once as "--flag value"; unknown, repeated or missing flags
// and invalid values are errors. It is the only way the helper reads them.
func ParseArgv(argv []string) (Args, error) {
	if len(argv) != 2*len(flagNames) {
		return Args{}, fmt.Errorf("expected %d arguments, got %d", 2*len(flagNames), len(argv))
	}
	vals := map[string]string{}
	for i := 0; i < len(argv); i += 2 {
		f, v := argv[i], argv[i+1]
		known := false
		for _, n := range flagNames {
			if f == n {
				known = true
			}
		}
		if !known {
			return Args{}, fmt.Errorf("unknown flag %q", f)
		}
		if _, dup := vals[f]; dup {
			return Args{}, fmt.Errorf("flag %s given twice", f)
		}
		vals[f] = v
	}
	secs, err := strconv.Atoi(vals["--timeout"])
	if err != nil || secs < 0 || vals["--timeout"] != strconv.Itoa(secs) {
		return Args{}, errors.New("timeout must be whole seconds")
	}
	a := Args{
		Kind: vals["--kind"], Target: vals["--target"], OldImage: vals["--old-image"], NewImage: vals["--new-image"],
		Ref: vals["--ref"], RollbackTag: vals["--rollback-tag"], Job: vals["--job"], Timeout: time.Duration(secs) * time.Second,
	}
	if err := a.Validate(); err != nil {
		return Args{}, err
	}
	return a, nil
}

// Outcomes of a helper run.
const (
	OutcomeUpdated    = "updated"     // the new container runs and is healthy; the old one is removed
	OutcomeRolledBack = "rolled-back" // the new one failed; the old container runs again
	OutcomeFailed     = "failed"      // something failed and restoring did too (KeptAs says where the old one is)
	OutcomeRefused    = "refused"     // a check failed before anything changed
)

// Result is the one JSON line the helper prints on stdout.
type Result struct {
	Job     string `json:"job"`
	Outcome string `json:"outcome"` // OutcomeUpdated | OutcomeRolledBack | OutcomeFailed | OutcomeRefused
	Error   string `json:"error,omitempty"`
	NewID   string `json:"newContainerId,omitempty"`
	OldID   string `json:"oldContainerId"`
	KeptAs  string `json:"keptAs,omitempty"` // when restoring failed: where the old container is
}

// MaxResultLog caps how much of a helper's log is read for its result.
const MaxResultLog = 64 << 10

// ParseResult reads the last JSON line of a helper's output (at most
// MaxResultLog bytes) as its Result, and checks it: a known outcome, a
// valid job ID, container IDs when present.
func ParseResult(out []byte) (Result, error) {
	if len(out) > MaxResultLog {
		out = out[len(out)-MaxResultLog:]
	}
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var r Result
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if dec.Decode(&r) != nil {
			continue
		}
		switch r.Outcome {
		case OutcomeUpdated, OutcomeRolledBack, OutcomeFailed, OutcomeRefused:
		default:
			return Result{}, fmt.Errorf("unknown outcome %q", r.Outcome)
		}
		if !validate.JobID(r.Job) || (r.NewID != "" && !reContainerID.MatchString(r.NewID)) ||
			(r.OldID != "" && !reContainerID.MatchString(r.OldID)) || len(r.Error) > 4<<10 ||
			(r.KeptAs != "" && !reKeptAs.MatchString(r.KeptAs)) {
			return Result{}, errors.New("invalid result")
		}
		return r, nil
	}
	return Result{}, errors.New("the updater printed no result")
}

// CheckHelperInputs checks what HelperRequest takes besides Args: the
// helper image must be an image ID (never a tag) and the socket an
// absolute host path.
func CheckHelperInputs(helperImage, hostSocket string, socketGID int) error {
	switch {
	case !validate.FullImageID(helperImage):
		return errors.New("the helper image must be a full image ID")
	case !validate.AbsPath(hostSocket):
		return errors.New("the Docker socket must be an absolute path")
	case socketGID < 0:
		return errors.New("invalid socket group")
	}
	return nil
}

// HelperRequest is the create request of the updater helper on the target
// host: it runs helperImage (an image ID: BoxShip's current image, or
// the new one for a 0.x agent) with a.Argv(), bypassing entrypoint.sh, as
// root with no capabilities, no network, a read-only root file system and
// the host's Docker socket (hostSocket) as its only bind mount. socketGID
// (> 0) is added as a supplementary group so a group-owned socket works.
// Call a.Validate and CheckHelperInputs first.
func HelperRequest(a Args, helperImage, hostSocket string, socketGID int) docker.CreateRequest {
	pids := int64(helperPids)
	var groups []string
	if socketGID > 0 {
		groups = []string{strconv.Itoa(socketGID)}
	}
	return docker.CreateRequest{
		Name: HelperNamePrefix + randomHex(4),
		Config: &container.Config{
			Image:      helperImage,
			Entrypoint: []string{docker.HelperBinary},
			Cmd:        a.Argv(),
			User:       "0:0",
			Env:        []string{},
			WorkingDir: "/",
			Labels: map[string]string{
				docker.HelperLabel: HelperLabelValue,
				LabelJob:           a.Job,
				LabelTarget:        a.Target,
			},
			NetworkDisabled: true,
			AttachStdout:    false,
			AttachStderr:    false,
			Healthcheck:     &container.HealthConfig{Test: []string{"NONE"}},
		},
		Host: &container.HostConfig{
			NetworkMode:    "none",
			ReadonlyRootfs: true,
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges:true"},
			GroupAdd:       groups,
			RestartPolicy:  container.RestartPolicy{Name: container.RestartPolicyDisabled},
			AutoRemove:     false, // its log carries the result
			LogConfig:      container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "1m", "max-file": "1"}},
			Resources:      container.Resources{Memory: helperMemory, PidsLimit: &pids},
			Mounts: []mount.Mount{
				{Type: mount.TypeBind, Source: hostSocket, Target: SocketInHelper,
					BindOptions: &mount.BindOptions{CreateMountpoint: false}},
				// The image declares VOLUME /data: a tmpfs keeps the engine
				// from creating an anonymous volume for the helper.
				{Type: mount.TypeTmpfs, Target: docker.HelperDataDir,
					TmpfsOptions: &mount.TmpfsOptions{SizeBytes: helperTmpfs}},
				{Type: mount.TypeTmpfs, Target: "/tmp",
					TmpfsOptions: &mount.TmpfsOptions{SizeBytes: helperTmpfs}},
			},
		},
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}

// SystemUpdate is GET /api/system/update (admins).
type SystemUpdate struct {
	Supported bool              `json:"supported"`
	Reason    string            `json:"reason,omitempty"` // why self-update is not available here
	Current   CurrentVersion    `json:"current"`
	Available *AvailableVersion `json:"available,omitempty"`
	// Download is the failed background download of the available
	// image; omitted when there is no failure.
	Download *DownloadState `json:"download,omitempty"`
	LastJob  *updates.Job   `json:"lastJob,omitempty"`
	Agents   []AgentUpdate  `json:"agents"`
}

// CurrentVersion is the running server.
type CurrentVersion struct {
	Version  string `json:"version"`
	ImageRef string `json:"imageRef,omitempty"`
	ImageID  string `json:"imageId,omitempty"`
	Digest   string `json:"digest,omitempty"`
}

// AvailableVersion is a newer BoxShip image for the server's tag.
type AvailableVersion struct {
	Version      string `json:"version"` // the image's version label, or "unknown"
	Digest       string `json:"digest"`
	Downloaded   bool   `json:"downloaded"`
	ChangelogURL string `json:"changelogUrl,omitempty"`
	ImageID      string `json:"imageId,omitempty"`
}

// DownloadFailed is DownloadState.State after a failed background download.
const DownloadFailed = "failed"

// DownloadState is the background download of the available image when
// it failed: the last error, how many tries failed and when the next
// check tries again.
type DownloadState struct {
	State       string    `json:"state"` // DownloadFailed
	Error       string    `json:"error"`
	Failures    int       `json:"failures"`
	NextAttempt time.Time `json:"nextAttempt"`
}

// AgentUpdate is one agent row of SystemUpdate.
type AgentUpdate struct {
	HostID        string       `json:"hostId"`
	Name          string       `json:"name"`
	Status        string       `json:"status"` // the host's status
	Version       string       `json:"version"`
	ImageID       string       `json:"imageId,omitempty"`
	TargetImageID string       `json:"targetImageId,omitempty"`
	CanUpdate     bool         `json:"canUpdate"`
	Reason        string       `json:"reason,omitempty"`
	LastJob       *updates.Job `json:"lastJob,omitempty"`
}
