package updates

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// allOnly runs a keep-going Update all of the chosen targets; busy names
// containers whose edit lock is taken.
func (e *b2StackEnv) allOnly(chosen []string, busy map[string]bool) (Job, error) {
	pick := map[string]bool{}
	for _, c := range chosen {
		pick[c] = true
	}
	busyIDs := map[string]bool{}
	for name := range busy {
		busyIDs[e.mustContainer(name).ID] = true
	}
	j := e.start(JobHostAll, "local")
	err := e.u.UpdateAll(e.ctx, j, AllRequest{
		HostID:       hosts.LocalID,
		RegistryAuth: func(context.Context, string) (string, error) { return "", nil },
		Stack: func(context.Context, string) (RedeployFunc, func(), error) {
			return e.redeploy, func() {}, nil
		},
		LockContainer: func(_ string, it AllItem) (func(), error) {
			if busyIDs[it.Container] {
				return nil, ErrContainerBusy
			}
			return func() {}, nil
		},
		Only:      func(it AllItem) bool { return pick[it.Target] },
		KeepGoing: true,
	})
	return j.Snapshot(), err
}

func itemStates(job Job) string {
	var got []string
	for _, it := range job.Items {
		got = append(got, it.Target+"="+string(it.Status))
	}
	return strings.Join(got, " ")
}

// TestUpdateAllJobStatusFromAllItems: the job's status comes from every
// item, never from the last one alone (review finding 4).
func TestUpdateAllJobStatusFromAllItems(t *testing.T) {
	for _, tc := range []struct {
		name   string
		exit   []string        // containers whose new image exits (rolled back)
		busy   map[string]bool // containers whose lock is taken (failed, not tried)
		items  string
		status JobStatus
	}{
		{"busy then rolled back", []string{"c2"}, map[string]bool{"c1": true}, "c1=failed c2=rolled-back", JobFailed},
		{"rolled back then busy", []string{"c1"}, map[string]bool{"c2": true}, "c1=rolled-back c2=failed", JobFailed},
		{"done then rolled back", []string{"c2"}, nil, "c1=done c2=rolled-back", JobFailed},
		{"all rolled back", []string{"c1", "c2"}, nil, "c1=rolled-back c2=rolled-back", JobRolledBack},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, news := b2NewAllEnv(t)
			for _, c := range tc.exit {
				e.fake.Behaviors[news[c]] = dockertest.Behavior{ExitAfter: 1}
			}
			job, err := e.allOnly([]string{"c1", "c2"}, tc.busy)
			if err == nil || job.Status != tc.status {
				t.Fatalf("%v %s, want %s\n%s", err, job.Status, tc.status, b2Steps(job))
			}
			if got := itemStates(job); got != tc.items {
				t.Fatalf("items %s, want %s", got, tc.items)
			}
		})
	}
}

// TestUpdateAllRecordsImages: each item says what it installed and which
// images ran before and after.
func TestUpdateAllRecordsImages(t *testing.T) {
	e, news := b2NewAllEnv(t)
	e.fake.Behaviors[news["c2"]] = dockertest.Behavior{ExitAfter: 1}
	job, _ := e.allOnly([]string{"c1", "c2", "blog"}, nil)
	byName := map[string]JobItem{}
	for _, it := range job.Items {
		byName[it.Target] = it
	}
	c1, c2, blog := byName["c1"], byName["c2"], byName["blog"]
	if c1.Digest != "sha256:"+strings.Repeat("1", 63)+"2" || c1.PreviousImage != "sha256:"+strings.Repeat("1", 63)+"0" || c1.NewImage != news["c1"] {
		t.Fatalf("c1 %+v", c1)
	}
	if c2.Status != JobRolledBack || c2.PreviousImage == "" || c2.NewImage != "" {
		t.Fatalf("c2 %+v", c2)
	}
	if blog.Digest != b2AppD2 || len(blog.Services) != 1 || blog.Services[0] != (JobService{Service: "app", PreviousImage: b2O, NewImage: b2N}) {
		t.Fatalf("blog %+v", blog)
	}
	if blog.PreviousImage != "" || blog.NewImage != "" {
		t.Fatalf("a stack item has container images: %+v", blog)
	}
	// Saved and read back with the job.
	saved, err := e.jobs.Get(e.ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(saved.Items) != fmt.Sprint(job.Items) {
		t.Fatalf("saved %+v\nwant %+v", saved.Items, job.Items)
	}
}

// addMany adds n more running containers with an update (c1's image).
func (e *b2StackEnv) addMany(n int) {
	for i := range n {
		e.container(fmt.Sprintf("x%03d", i), "img1:1", "sha256:"+strings.Repeat("1", 63)+"0", "running", nil)
	}
}

// TestUpdateAllLimitAfterSelection: the 500-item limit applies to the
// items a job runs, not to everything with an update (review finding 5).
func TestUpdateAllLimitAfterSelection(t *testing.T) {
	e, news := b2NewAllEnv(t)
	e.addMany(495) // 5 + 495 containers + the stack = 501 items
	plan, err := e.u.PlanAll(e.ctx, hosts.LocalID)
	if err != nil || len(plan.Items) != 501 {
		t.Fatalf("plan %d items, %v", len(plan.Items), err)
	}

	all := make([]string, 0, len(plan.Items))
	for _, it := range plan.Items {
		all = append(all, it.Target)
	}
	job, err := e.allOnly(all, nil)
	if err == nil || job.Status != JobFailed || job.Error != "501 items to update: at most 500 at a time" || len(job.Items) != 0 {
		t.Fatalf("%v %s %q items %d", err, job.Status, job.Error, len(job.Items))
	}

	job, err = e.allOnly([]string{"c2"}, nil)
	if err != nil || job.Status != JobDone || itemStates(job) != "c2=done" {
		t.Fatalf("%v %s %s\n%s", err, job.Status, itemStates(job), b2Steps(job))
	}
	if e.mustContainer("c2").ImageID != news["c2"] {
		t.Fatal("c2 not updated")
	}
}

// TestUpdateAllIncompleteScan: containers the engine lists but cannot
// inspect make the scan incomplete; only a container removed meanwhile is
// skipped quietly (review finding 6).
func TestUpdateAllIncompleteScan(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		e, _ := b2NewAllEnv(t)
		e.fake.Errs = map[string]error{"InspectContainer": context.DeadlineExceeded}
		plan, err := e.u.PlanAll(e.ctx, hosts.LocalID)
		if err != nil || len(plan.Items) != 0 || !plan.Incomplete() || !strings.Contains(strings.Join(plan.Unreadable, ","), "c1") {
			t.Fatalf("%+v %v", plan, err)
		}
		job, err := e.all()
		if err == nil || job.Status != JobFailed || !strings.Contains(job.Error, "the scan was incomplete: could not read") {
			t.Fatalf("%v %s %q\n%s", err, job.Status, job.Error, b2Steps(job))
		}
		if strings.Contains(b2Steps(job), "Nothing to update") || !strings.Contains(b2Steps(job), "Could not read") {
			t.Fatalf("steps\n%s", b2Steps(job))
		}
	})
	t.Run("one unreadable", func(t *testing.T) {
		e, _ := b2NewAllEnv(t)
		e.fake.FailNth = map[string]int{"InspectContainer": 1}
		e.fake.Errs = map[string]error{"InspectContainer": docker.NewError(docker.ErrInvalid, "engine busy")}
		plan, err := e.u.PlanAll(e.ctx, hosts.LocalID)
		if err != nil || len(plan.Unreadable) != 1 || len(plan.Items) == 0 {
			t.Fatalf("%+v %v", plan, err)
		}
	})
	t.Run("removed meanwhile", func(t *testing.T) {
		e, _ := b2NewAllEnv(t)
		e.fake.Errs = map[string]error{"InspectContainer": docker.NewError(docker.ErrNotFound, "No such container")}
		plan, err := e.u.PlanAll(e.ctx, hosts.LocalID)
		if err != nil || len(plan.Items) != 0 || plan.Incomplete() {
			t.Fatalf("%+v %v", plan, err)
		}
	})
}

// TestPlanAllStackServices: a stack item lists its changed containers.
func TestPlanAllStackServices(t *testing.T) {
	e, _ := b2NewAllEnv(t)
	plan, err := e.u.PlanAll(e.ctx, hosts.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	last := plan.Items[len(plan.Items)-1]
	want := []PlanService{{Service: "app", Container: "blog-app-1", Image: b2AppRef, Digest: b2AppD2}}
	if last.Kind != JobStack || fmt.Sprint(last.Services) != fmt.Sprint(want) {
		t.Fatalf("stack item %+v", last)
	}
}
