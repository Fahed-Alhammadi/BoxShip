package updates

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/stacks"
)

// b2AllEnv is a stack env plus five standalone containers c1…c5 (images
// img1:1…img5:1, all with an update), a protected container and a stopped
// one with updates too.
func b2NewAllEnv(t *testing.T) (*b2StackEnv, map[string]string) {
	e := b2NewStackEnv(t, nil)
	e.result(b2AppRef, b2O, StatusAvailable, b2AppD2)
	news := map[string]string{}
	for i := 1; i <= 5; i++ {
		name := fmt.Sprintf("c%d", i)
		ref := fmt.Sprintf("img%d:1", i)
		oldID := "sha256:" + strings.Repeat(fmt.Sprint(i), 63) + "0"
		newID := "sha256:" + strings.Repeat(fmt.Sprint(i), 63) + "f"
		d1 := "sha256:" + strings.Repeat(fmt.Sprint(i), 63) + "1"
		d2 := "sha256:" + strings.Repeat(fmt.Sprint(i), 63) + "2"
		e.image(oldID, ref, fmt.Sprintf("img%d@%s", i, d1))
		e.fake.Distribution[ref] = dockertest.DistributionResult{Info: docker.DistributionInfo{Digest: d2}}
		e.fake.RegistryImages[d2] = dockertest.Image{ID: newID}
		e.container(name, ref, oldID, "running", nil)
		e.result("docker.io/library/"+ref, oldID, StatusAvailable, d2)
		news[name] = newID
	}
	// BoxShip's own container and a stopped one: never in the plan.
	e.image(b2N3, "dp:1", "dp@"+b2D3)
	self := e.container("boxship", "dp:1", b2N3, "running", nil)
	e.reg.hosts[0].SelfContainerID = self
	e.result("docker.io/library/dp:1", b2N3, StatusAvailable, b2D2)
	e.container("stopped", "img1:1", "sha256:"+strings.Repeat("1", 63)+"0", "exited", nil)
	return e, news
}

func (e *b2StackEnv) all() (Job, error) {
	j := e.start(JobHostAll, "local")
	err := e.u.UpdateAll(e.ctx, j, AllRequest{
		HostID:       hosts.LocalID,
		RegistryAuth: func(context.Context, string) (string, error) { return "", nil },
		Stack: func(_ context.Context, name string) (RedeployFunc, func(), error) {
			if name != "blog" {
				return nil, nil, errors.New("unknown stack")
			}
			return e.redeploy, func() {}, nil
		},
	})
	return j.Snapshot(), err
}

func TestB2PlanAll(t *testing.T) {
	e, _ := b2NewAllEnv(t)
	items, err := e.u.PlanAll(e.ctx, hosts.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items.Items {
		got = append(got, string(it.Kind)+":"+it.Target)
	}
	want := "container:c1 container:c2 container:c3 container:c4 container:c5 stack:blog"
	if strings.Join(got, " ") != want {
		t.Fatalf("plan %v, want %s", got, want)
	}
}

// TestB2PlanAllOwnProjectNeighbour: a container in BoxShip's own compose
// project is planned like any other; BoxShip's own container is not.
func TestB2PlanAllOwnProjectNeighbour(t *testing.T) {
	e, _ := b2NewAllEnv(t)
	// The env's first "boxship" container stops being BoxShip's own, so
	// it is planned too.
	project := map[string]string{stacks.LabelProject: "home"}
	self := e.container("boxship-home", "dp:1", b2N3, "running", project)
	e.reg.hosts[0].SelfContainerID = self
	e.container("neighbour", "img1:1", "sha256:"+strings.Repeat("1", 63)+"0", "running", project)
	items, err := e.u.PlanAll(e.ctx, hosts.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items.Items {
		got = append(got, string(it.Kind)+":"+it.Target)
	}
	want := "container:boxship container:c1 container:c2 container:c3 container:c4 container:c5 container:neighbour stack:blog"
	if strings.Join(got, " ") != want {
		t.Fatalf("plan %v, want %s", got, want)
	}
}

func TestB2UpdateAllStopsAtFirstFailure(t *testing.T) {
	e, news := b2NewAllEnv(t)
	e.fake.Behaviors[news["c3"]] = dockertest.Behavior{ExitAfter: 1}
	job, err := e.all()
	// c1 and c2 were updated: the job is not a clean rollback.
	if err == nil || job.Status != JobFailed || !strings.Contains(job.Error, "c3") {
		t.Fatalf("%v %s %q\n%s", err, job.Status, job.Error, b2Steps(job))
	}
	var got []string
	for _, it := range job.Items {
		got = append(got, it.Target+"="+string(it.Status))
	}
	want := "c1=done c2=done c3=rolled-back c4=skipped c5=skipped blog=skipped"
	if strings.Join(got, " ") != want {
		t.Fatalf("items %v, want %s", got, want)
	}
	if job.Items[2].Error == "" {
		t.Fatal("no item error")
	}
	for name, want := range map[string]bool{"c1": true, "c2": true, "c3": false, "c4": false, "c5": false} {
		if (e.mustContainer(name).ImageID == news[name]) != want {
			t.Errorf("%s updated=%t", name, !want)
		}
	}
	if e.mustContainer("boxship").ImageID != b2N3 {
		t.Fatal("BoxShip's own container changed")
	}
	if len(e.runner.CallsOf("deploy")) != 0 {
		t.Fatal("the stack was deployed after the failure")
	}
}

func TestB2UpdateAllEverything(t *testing.T) {
	e, news := b2NewAllEnv(t)
	job, err := e.all()
	if err != nil || job.Status != JobDone {
		t.Fatalf("%v %s\n%s", err, job.Status, b2Steps(job))
	}
	for _, it := range job.Items {
		if it.Status != JobDone {
			t.Fatalf("item %+v", it)
		}
	}
	for name, id := range news {
		if e.mustContainer(name).ImageID != id {
			t.Errorf("%s not updated", name)
		}
	}
	if e.mustContainer("blog-app-1").ImageID != b2N {
		t.Fatal("stack not updated")
	}
	if e.mustContainer("stopped").ImageID == news["c1"] {
		t.Fatal("stopped standalone container updated")
	}
}

func TestB2UpdateAllStackRefused(t *testing.T) {
	e, _ := b2NewAllEnv(t)
	j := e.start(JobHostAll, "local")
	err := e.u.UpdateAll(e.ctx, j, AllRequest{HostID: hosts.LocalID,
		Stack: func(context.Context, string) (RedeployFunc, func(), error) {
			return nil, nil, errors.New("the stack has changes that are not deployed")
		}})
	job := j.Snapshot()
	if err == nil || job.Status != JobFailed || job.Items[len(job.Items)-1].Status != JobFailed {
		t.Fatalf("%v %+v", err, job)
	}
}

func TestB2UpdateAllNothing(t *testing.T) {
	e := b2NewEnv(t)
	j := e.start(JobHostAll, "local")
	if err := e.u.UpdateAll(e.ctx, j, AllRequest{HostID: hosts.LocalID}); err != nil {
		t.Fatal(err)
	}
	if job := j.Snapshot(); job.Status != JobDone || len(job.Items) != 0 {
		t.Fatalf("%+v", job)
	}
}

// TestB2UpdateAllOnlyKeepGoing covers what automatic updates use: only
// the chosen items run, a failure does not stop the others, and Done
// reports each item with the version it tried.
func TestB2UpdateAllOnlyKeepGoing(t *testing.T) {
	e, news := b2NewAllEnv(t)
	e.fake.Behaviors[news["c2"]] = dockertest.Behavior{ExitAfter: 1}
	chosen := map[string]bool{"c2": true, "c4": true, "blog": true}
	type result struct {
		digest string
		failed bool
	}
	done := map[string]result{}
	j := e.start(JobHostAll, "local")
	err := e.u.UpdateAll(e.ctx, j, AllRequest{
		HostID:       hosts.LocalID,
		RegistryAuth: func(context.Context, string) (string, error) { return "", nil },
		Stack: func(context.Context, string) (RedeployFunc, func(), error) {
			return e.redeploy, func() {}, nil
		},
		Only:      func(it AllItem) bool { return chosen[it.Target] },
		KeepGoing: true,
		Intro:     "Automatic update",
		Done: func(it AllItem, _ JobStatus, err error) {
			done[it.Target] = result{it.Digest, err != nil}
		},
	})
	job := j.Snapshot()
	if err == nil || job.Status != JobFailed || !strings.Contains(job.Error, "1 of 3") || !strings.Contains(job.Error, "c2") {
		t.Fatalf("%v %s %q\n%s", err, job.Status, job.Error, b2Steps(job))
	}
	var got []string
	for _, it := range job.Items {
		got = append(got, it.Target+"="+string(it.Status))
	}
	if want := "c2=rolled-back c4=done blog=done"; strings.Join(got, " ") != want {
		t.Fatalf("items %v, want %s", got, want)
	}
	for name, want := range map[string]bool{"c1": false, "c2": false, "c3": false, "c4": true, "c5": false} {
		if (e.mustContainer(name).ImageID == news[name]) != want {
			t.Errorf("%s updated=%t, want %t", name, !want, want)
		}
	}
	if e.mustContainer("blog-app-1").ImageID != b2N {
		t.Fatal("the chosen stack was not updated")
	}
	if len(done) != 3 || !done["c2"].failed || done["c4"].failed || done["blog"].failed {
		t.Fatalf("done %+v", done)
	}
	if done["c2"].digest != "sha256:"+strings.Repeat("2", 63)+"2" || done["blog"].digest != b2AppD2 {
		t.Fatalf("versions %+v", done)
	}
	if job.Steps[0].Text != "Automatic update" {
		t.Fatalf("first line %q", job.Steps[0].Text)
	}
}

func TestNotTried(t *testing.T) {
	if !NotTried(notTried{ErrContainerBusy}) || !errors.Is(notTried{ErrContainerBusy}, ErrContainerBusy) {
		t.Fatal("a busy container must count as not tried and keep its cause")
	}
	if got := (notTried{ErrContainerBusy}).Error(); got != ErrContainerBusy.Error() {
		t.Fatalf("message = %q", got)
	}
	if !NotTried(fmt.Errorf("host x: %w", ErrHostOffline)) {
		t.Fatal("an offline host must count as not tried")
	}
	if NotTried(errors.New("the container exited")) || NotTried(nil) {
		t.Fatal("a real failure must be remembered")
	}
}
