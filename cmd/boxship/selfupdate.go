package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/selfupdate"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// reShortID is the engine's hostname for a container: its short ID.
var reShortID = regexp.MustCompile(`^[0-9a-f]{12}$`)

// runSelfUpdate runs `boxship self-update <flags>` inside the updater
// helper container (Milestone 6). Hidden from the usage text. It reads its
// arguments with selfupdate.ParseArgv only, talks to the engine through
// the socket mounted at selfupdate.SocketInHelper, finds its own image by
// inspecting its own container (HOSTNAME is the engine's short ID; the
// container must carry the helper labels of this job and target), and
// prints one selfupdate.Result JSON line on stdout. It stops at the hard
// deadline (timeout + selfupdate.DeadlineExtra). Exit codes: 0 updated,
// 1 anything else, 2 usage.
func runSelfUpdate(args []string, stdout, stderr io.Writer) int {
	a, err := selfupdate.ParseArgv(args)
	if err != nil {
		fmt.Fprintf(stderr, "self-update: %v\n", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout+selfupdate.DeadlineExtra)
	defer cancel()
	api, err := docker.NewClient("unix://" + selfupdate.SocketInHelper)
	if err != nil {
		return printRefused(stdout, a, fmt.Errorf("docker client: %w", err))
	}
	return selfUpdateWith(ctx, api, a, os.Getenv("HOSTNAME"), stdout)
}

// selfUpdateWith is runSelfUpdate after the arguments and the client.
func selfUpdateWith(ctx context.Context, api docker.API, a selfupdate.Args, hostname string, stdout io.Writer) int {
	self, err := helperSelfImage(ctx, api, a, hostname)
	if err != nil {
		return printRefused(stdout, a, err)
	}
	if res := selfupdate.RunHelper(ctx, api, a, self, stdout); res.Outcome == selfupdate.OutcomeUpdated {
		return 0
	}
	return 1
}

// helperSelfImage returns the image ID of the helper's own container,
// found by its hostname (the short container ID) and confirmed by the
// helper labels of this job and target.
func helperSelfImage(ctx context.Context, api docker.API, a selfupdate.Args, hostname string) (string, error) {
	if !reShortID.MatchString(hostname) {
		return "", errors.New("the updater must run in its own container (HOSTNAME is not a container ID)")
	}
	d, err := api.InspectContainer(ctx, hostname)
	if err != nil {
		return "", fmt.Errorf("inspect the updater's own container: %w", err)
	}
	l := d.Summary.Labels
	if l[docker.HelperLabel] != selfupdate.HelperLabelValue || l[selfupdate.LabelJob] != a.Job ||
		l[selfupdate.LabelTarget] != a.Target {
		return "", errors.New("the updater's own container does not carry the labels of this update")
	}
	if !validate.FullImageID(d.Summary.ImageID) {
		return "", errors.New("the updater's own image is unknown")
	}
	return d.Summary.ImageID, nil
}

// printRefused prints a refused Result and returns exit code 1.
func printRefused(stdout io.Writer, a selfupdate.Args, err error) int {
	b, _ := json.Marshal(selfupdate.Result{Job: a.Job, Outcome: selfupdate.OutcomeRefused, Error: err.Error(), OldID: a.Target})
	fmt.Fprintf(stdout, "%s\n", b)
	return 1
}
