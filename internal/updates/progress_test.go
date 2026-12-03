package updates

import (
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

func TestPullMeter(t *testing.T) {
	var m pullMeter
	for _, id := range []string{"a", "b", "c", "d"} {
		m.add(docker.Progress{ID: id, Status: "Pulling fs layer"})
	}
	if f := m.fraction(); f != 0 {
		t.Fatalf("before any download: %v", f)
	}
	m.add(docker.Progress{ID: "a", Status: "Already exists"})
	m.add(docker.Progress{ID: "b", Status: "Downloading", Current: 50, Total: 100})
	if f := m.fraction(); f != 0.375 {
		t.Fatalf("one layer there, one half done: %v", f)
	}
	if m.done != 50 || m.total != 100 {
		t.Fatalf("bytes %d of %d", m.done, m.total)
	}
	// A layer never goes back, and a late large layer does not pull the
	// total down.
	m.add(docker.Progress{ID: "b", Status: "Downloading", Current: 10, Total: 100})
	m.add(docker.Progress{ID: "c", Status: "Downloading", Current: 0, Total: 1000})
	if f := m.fraction(); f != 0.375 {
		t.Fatalf("after a late layer: %v", f)
	}
	for _, id := range []string{"b", "c", "d"} {
		m.add(docker.Progress{ID: id, Status: "Download complete"})
	}
	if f := m.fraction(); f != 1 {
		t.Fatalf("all downloaded: %v", f)
	}
	if m.done != m.total || m.total != 1100 {
		t.Fatalf("bytes %d of %d", m.done, m.total)
	}
	if m.add(docker.Progress{ID: "b", Status: "Extracting", Current: 1, Total: 2}) {
		t.Fatal("extracting a downloaded layer changed the progress")
	}
}

func TestJobStageProgress(t *testing.T) {
	js := NewJobs(JobsConfig{})
	j, err := js.Start(t.Context(), JobStack, "local", "shop", 1)
	if err != nil {
		t.Fatal(err)
	}
	if j.Snapshot().Progress != nil {
		t.Fatal("progress before the first stage")
	}
	j.Stage(1, 3, "Downloading the new images")
	if p := j.Snapshot().Progress; p == nil || p.Step != 1 || p.Steps != 3 || p.Percent != nil {
		t.Fatalf("new stage: %+v", p)
	}
	j.Portion(1, 2) // the second of two images
	j.StageProgress(0.5, 30, 60)
	p := j.Snapshot().Progress
	if p.Percent == nil || *p.Percent != 75 || p.DoneBytes != 30 || p.TotalBytes != 60 {
		t.Fatalf("second image half done: %+v", p)
	}
	j.StageProgress(0.1, 6, 60)
	if p := j.Snapshot().Progress; *p.Percent != 75 {
		t.Fatalf("the percentage went back: %d", *p.Percent)
	}
	// The snapshot is a copy.
	*p.Percent = 1
	if got := j.Snapshot().Progress; *got.Percent != 75 {
		t.Fatal("the snapshot shares the job's progress")
	}
	j.Stage(2, 3, "Deploying the stack")
	if p := j.Snapshot().Progress; p.Step != 2 || p.Percent != nil || p.DoneBytes != 0 {
		t.Fatalf("next stage: %+v", p)
	}
	j.Finish(JobDone, nil)
	if p := j.Snapshot().Progress; p != nil {
		t.Fatalf("progress after the end: %+v", p)
	}
	j.Stage(3, 3, "late")
	if j.Snapshot().Progress != nil {
		t.Fatal("a stage after the end")
	}
}
