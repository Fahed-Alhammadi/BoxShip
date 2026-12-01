package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// The helper reads the container's configuration before it moves the tag:
// a failure there leaves the tag untouched.
func TestHelperReadsConfigBeforeMovingTheTag(t *testing.T) {
	b3Fast(t)
	f := b3Engine(t, "1.1.0")
	f.Errs = map[string]error{"CreateRequestOf": errors.New("boom")}
	res := RunHelper(context.Background(), f, b3Args(KindServer), b3OldID, &bytes.Buffer{})
	if res.Outcome != OutcomeRefused {
		t.Fatalf("result %+v", res)
	}
	if slices.Contains(f.Recorded(), "tag "+b3NewID+" "+b3Ref) {
		t.Fatal("the tag moved before the configuration was read")
	}
	if b3Tag(f, b3Ref) != b3OldID {
		t.Fatal("tag moved")
	}
}

// An agent is only ever moved to a newer version; development agents get
// a warning instead of the comparison.
func TestAgentUpdateNeedsNewerVersion(t *testing.T) {
	ctx := context.Background()
	t.Run("not newer", func(t *testing.T) {
		b3AgentFast(t)
		e := newB3Env(t, b3Engine(t, "1.1.0"), func(c *Config) { c.Version = "1.1.0" })
		a := e.addB3Agent("bbbbbbbbbbbb", "nas", "1.0.0")
		a.sim.RegistryImages[b3OldDigest] = dockertest.Image{ID: b3AgentNew, Labels: b3Labels("1.0.0")}
		j, _ := e.jobs.Start(ctx, updates.JobAgent, a.id, "agent", 0)
		_ = e.o.UpdateAgent(ctx, j, a.id, "")
		got := e.waitJob(j.ID())
		if got.Status != updates.JobFailed || !strings.Contains(got.Error, "not newer than the agent's 1.0.0") {
			t.Fatalf("job %+v", got)
		}
		if len(a.sim.helpers()) != 0 {
			t.Fatal("helper started")
		}
	})
	t.Run("dev agent", func(t *testing.T) {
		b3AgentFast(t)
		e := newB3Env(t, b3Engine(t, "1.1.0"), nil)
		a := e.addB3Agent("bbbbbbbbbbbb", "nas", "dev")
		j, _ := e.jobs.Start(ctx, updates.JobAgent, a.id, "agent", 0)
		_ = e.o.UpdateAgent(ctx, j, a.id, "")
		a.sim.wg.Wait()
		got := e.waitJob(j.ID())
		if got.Status != updates.JobDone {
			t.Fatalf("job %+v", got)
		}
		warned := false
		for _, s := range got.Steps {
			warned = warned || (s.Level == updates.LevelWarn && strings.Contains(s.Text, "without a version comparison"))
		}
		if !warned {
			t.Fatalf("no warning: %+v", got.Steps)
		}
	})
}

// After an agent helper that left no usable result, the tag on the agent
// host is moved back to the previous image.
func TestAgentNoResultRestoresTag(t *testing.T) {
	b3AgentFast(t)
	ctx := context.Background()
	e := newB3Env(t, b3Engine(t, "1.1.0"), nil)
	a := e.addB3Agent("bbbbbbbbbbbb", "nas", "0.9.0")
	a.sim.onStart = func(s *b3Sim, c dockertest.Container) {
		_ = a.sim.TagImage(ctx, b3AgentNew, b3Ref) // died after moving the tag
		out := "killed\n"
		e.agentRestarts(a, c, &out)
	}
	j, _ := e.jobs.Start(ctx, updates.JobAgent, a.id, "agent", 0)
	_ = e.o.UpdateAgent(ctx, j, a.id, "")
	a.sim.wg.Wait()
	got := e.waitJob(j.ID())
	if got.Status != updates.JobFailed || !strings.Contains(got.Error, "moved back") {
		t.Fatalf("job %+v", got)
	}
	if b3Tag(a.sim.FakeAPI, b3Ref) != b3AgentOld {
		t.Fatal("tag not restored on the agent host")
	}
}
