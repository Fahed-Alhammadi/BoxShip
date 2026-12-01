package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// A handed-over server update is recorded in DataDir/self-update/<job>.json
// before the helper starts: the helper's container ID and its argv. Collect
// (in the new or the restored server) reads results only from that
// container, and uses the argv to check the tag when the helper left no
// result.

// handOver is the record of one handed-over server update.
type handOver struct {
	Helper string   `json:"helper"` // the helper's full container ID
	Argv   []string `json:"argv"`   // Args.Argv()
}

var reFullContainerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// reKeptAs is a container name as a helper may report it in KeptAs.
var reKeptAs = regexp.MustCompile(`^/?[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$`)

// checkResult applies the rules the callers add to ParseResult: KeptAs
// must be a plain container name (it goes into recovery text).
func checkResult(r Result) error {
	if r.KeptAs != "" && !reKeptAs.MatchString(r.KeptAs) {
		return errors.New("invalid container name in the updater's result")
	}
	return nil
}

func (o *Orchestrator) handOverPath(job string) (string, error) {
	if !validate.JobID(job) || !filepath.IsAbs(o.cfg.DataDir) {
		return "", errors.New("no place to record the update")
	}
	return filepath.Join(o.cfg.DataDir, "self-update", job+".json"), nil
}

// saveHandOver writes the record (mode 0600).
func (o *Orchestrator) saveHandOver(helperID string, a Args) error {
	p, err := o.handOverPath(a.Job)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(handOver{Helper: helperID, Argv: a.Argv()})
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// loadHandOver reads and checks the record of job.
func (o *Orchestrator) loadHandOver(job string) (handOver, Args, error) {
	p, err := o.handOverPath(job)
	if err != nil {
		return handOver{}, Args{}, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return handOver{}, Args{}, err
	}
	var h handOver
	if len(b) > 16<<10 || json.Unmarshal(b, &h) != nil || !reFullContainerID.MatchString(h.Helper) ||
		len(h.Argv) < 1 || h.Argv[0] != Subcommand {
		return handOver{}, Args{}, errors.New("invalid update record")
	}
	a, err := ParseArgv(h.Argv[1:])
	if err != nil || a.Job != job || a.Kind != KindServer {
		return handOver{}, Args{}, errors.New("invalid update record")
	}
	return h, a, nil
}

// dropHandOver removes the record of job.
func (o *Orchestrator) dropHandOver(job string) {
	if p, err := o.handOverPath(job); err == nil {
		_ = os.Remove(p)
	}
}

// ensureTag makes sure a.Ref points to a.OldImage after an update that did
// not succeed (a helper that died after moving the tag would otherwise
// leave the tag on an image that was never verified, which a later
// `docker compose up -d` would start). It returns a note for the job's
// error, or "" when nothing had to be done.
func ensureTag(ctx context.Context, api docker.API, a Args) string {
	ctx = context.WithoutCancel(ctx)
	if m, err := api.ImageMeta(ctx, a.Ref); err == nil && m.ID == a.OldImage {
		return ""
	}
	if err := api.TagImage(ctx, a.OldImage, a.Ref); err != nil {
		return fmt.Sprintf("; %s may point to the new image: run `docker tag %s %s` before `docker compose up -d`",
			a.Ref, a.OldImage, a.Ref)
	}
	return fmt.Sprintf("; %s was moved back to the previous image", a.Ref)
}
