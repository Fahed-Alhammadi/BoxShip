package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/selfupdate"
)

const (
	b3Ref    = "ghcr.io/fahed-alhammadi/boxship:latest"
	b3Source = "https://github.com/Fahed-Alhammadi/BoxShip"
)

var (
	b3Old    = "sha256:" + strings.Repeat("a", 64)
	b3New    = "sha256:" + strings.Repeat("b", 64)
	b3Target = strings.Repeat("c", 64)
	b3Helper = strings.Repeat("e", 64)
)

func b3Args() selfupdate.Args {
	return selfupdate.Args{
		Kind: selfupdate.KindServer, Target: b3Target, OldImage: b3Old, NewImage: b3New, Ref: b3Ref,
		RollbackTag: "boxship-rollback:server", Job: "0123456789abcdef", Timeout: 30 * time.Second,
	}
}

// b3HelperEngine: the BoxShip server container on b3Old, the new
// image, and the helper's own container (labels as HelperRequest sets).
func b3HelperEngine(helperLabels map[string]string) *dockertest.FakeAPI {
	f := &dockertest.FakeAPI{}
	labels := map[string]string{
		selfupdate.LabelImageTitle: selfupdate.ImageTitle, selfupdate.LabelImageSource: b3Source,
	}
	f.AddImage(dockertest.Image{ID: b3Old, RepoTags: []string{b3Ref}, Labels: labels})
	f.AddImage(dockertest.Image{ID: b3New, Labels: labels})
	f.AddContainer(dockertest.Container{ID: b3Target, Name: "boxship", Image: b3Ref, ImageID: b3Old,
		Req: docker.CreateRequest{Config: &container.Config{Image: b3Ref}, Host: &container.HostConfig{}}})
	f.AddContainer(dockertest.Container{ID: b3Helper, Name: "boxship-updater-1", Image: b3Old, ImageID: b3Old,
		Labels: helperLabels})
	return f
}

func b3GoodLabels() map[string]string {
	return map[string]string{
		docker.HelperLabel: selfupdate.HelperLabelValue, selfupdate.LabelJob: "0123456789abcdef", selfupdate.LabelTarget: b3Target,
	}
}

func TestRunSelfUpdateUsage(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"--kind", "server"},
		append(b3Args().Argv()[1:], "--extra", "1"),
		append(b3Args().Argv()[1:len(b3Args().Argv())-2], "--timeout", "5"),
	} {
		var out, errb bytes.Buffer
		if code := runSelfUpdate(args, &out, &errb); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
		if out.Len() != 0 || errb.Len() == 0 {
			t.Errorf("%v: stdout %q stderr %q", args, out.String(), errb.String())
		}
	}
}

func TestSelfUpdateRefusesWithoutOwnContainer(t *testing.T) {
	cases := map[string]struct {
		labels   map[string]string
		hostname string
	}{
		"no hostname": {b3GoodLabels(), ""},
		"not an ID":   {b3GoodLabels(), "boxship"},
		"unknown":     {b3GoodLabels(), "ffffffffffff"},
		"no helper label": {func() map[string]string {
			l := b3GoodLabels()
			delete(l, docker.HelperLabel)
			return l
		}(), b3Helper[:12]},
		"other job": {func() map[string]string {
			l := b3GoodLabels()
			l[selfupdate.LabelJob] = "ffffffffffffffff"
			return l
		}(), b3Helper[:12]},
		"other target": {func() map[string]string {
			l := b3GoodLabels()
			l[selfupdate.LabelTarget] = strings.Repeat("d", 64)
			return l
		}(), b3Helper[:12]},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := b3HelperEngine(c.labels)
			var out bytes.Buffer
			if code := selfUpdateWith(context.Background(), f, b3Args(), c.hostname, &out); code != 1 {
				t.Fatalf("exit %d", code)
			}
			res, err := selfupdate.ParseResult(out.Bytes())
			if err != nil || res.Outcome != selfupdate.OutcomeRefused || res.Job != "0123456789abcdef" {
				t.Fatalf("result %+v %v (%q)", res, err, out.String())
			}
			for _, call := range f.Recorded() {
				if strings.HasPrefix(call, "tag ") || strings.HasPrefix(call, "create ") {
					t.Fatalf("changed something: %s", call)
				}
			}
		})
	}
}

// The whole helper run through the command: a refused target (the server
// helper must run the server's image) exits 1 with a refused result; a
// good run exits 0 with an updated result. The good run takes a few
// seconds (the helper's start delay and three health checks 2 s apart).
func TestSelfUpdateRuns(t *testing.T) {
	f := b3HelperEngine(b3GoodLabels())
	// The helper's own container runs the new image: a server helper must
	// run the current one.
	f.RemoveContainer(context.Background(), b3Helper, true, false)
	f.AddContainer(dockertest.Container{ID: b3Helper, Name: "boxship-updater-1", ImageID: b3New, Labels: b3GoodLabels()})
	var out bytes.Buffer
	if code := selfUpdateWith(context.Background(), f, b3Args(), b3Helper[:12], &out); code != 1 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	if res, _ := selfupdate.ParseResult(out.Bytes()); res.Outcome != selfupdate.OutcomeRefused {
		t.Fatalf("result %+v", res)
	}

	f = b3HelperEngine(b3GoodLabels())
	out.Reset()
	if code := selfUpdateWith(context.Background(), f, b3Args(), b3Helper[:12], &out); code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	res, err := selfupdate.ParseResult(out.Bytes())
	if err != nil || res.Outcome != selfupdate.OutcomeUpdated || res.NewID == "" {
		t.Fatalf("result %+v %v", res, err)
	}
	if c, ok := f.Container("boxship"); !ok || c.ImageID != b3New || c.State != "running" {
		t.Fatalf("container %+v", c)
	}
}
