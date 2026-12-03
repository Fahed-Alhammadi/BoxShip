package updates

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/distribution/reference"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/settings"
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

// slowPull is a FakeAPI whose pull stream comes from r instead.
type slowPull struct {
	*dockertest.FakeAPI
	r io.ReadCloser
}

func (s slowPull) PullImage(ctx context.Context, ref string, o docker.PullOptions) (io.ReadCloser, error) {
	if _, err := s.FakeAPI.PullImage(ctx, ref, o); err != nil {
		return nil, err
	}
	return s.r, nil
}

// A download may take far longer than the stall limit as long as it keeps
// moving; one that goes quiet is given up with a reason people can act on.
func TestPullStall(t *testing.T) {
	old := pullStall
	pullStall = 300 * time.Millisecond
	t.Cleanup(func() { pullStall = old })

	digest := "sha256:" + strings.Repeat("a", 64)
	id := "sha256:" + strings.Repeat("b", 64)
	repo, err := reference.ParseNormalizedNamed("ghcr.io/acme/big")
	if err != nil {
		t.Fatal(err)
	}
	newFake := func() *dockertest.FakeAPI {
		return &dockertest.FakeAPI{RegistryImages: map[string]dockertest.Image{
			digest: {ID: id, RepoDigests: []string{"ghcr.io/acme/big@" + digest}},
		}}
	}
	job := func() *JobHandle {
		j, err := NewJobs(JobsConfig{}).Start(t.Context(), JobContainer, "local", "big", 1)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}

	t.Run("slow but moving", func(t *testing.T) {
		pr, pw := io.Pipe()
		go func() {
			for i := range 8 { // 8 × 100 ms: well past the stall limit in total
				time.Sleep(100 * time.Millisecond)
				fmt.Fprintf(pw, `{"status":"Downloading","id":"l1","progressDetail":{"current":%d,"total":8}}`+"\n", i+1)
			}
			pw.Close()
		}()
		got, err := pullDigest(t.Context(), job(), slowPull{newFake(), pr}, repo, digest, "")
		if err != nil || got != id {
			t.Fatalf("pull: %q, %v", got, err)
		}
	})

	t.Run("stalled", func(t *testing.T) {
		pr, pw := io.Pipe()
		defer pw.Close()
		go fmt.Fprintln(pw, `{"status":"Downloading","id":"l1","progressDetail":{"current":1,"total":8}}`)
		start := time.Now()
		_, err := pullDigest(t.Context(), job(), slowPull{newFake(), pr}, repo, digest, "")
		if !errors.Is(err, errPullStalled) {
			t.Fatalf("want the stall error, got %v", err)
		}
		// The version was never run: an automatic update tries it again.
		if !NotTried(err) {
			t.Fatal("a failed download counts as a version that was tried")
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("gave up after %s", d)
		}
	})
}

// An update's budget leaves the download room: the deploy and health
// settings no longer cap how long a large image may take.
func TestUpdateTimeoutLeavesRoomForLargeImages(t *testing.T) {
	u := &Updater{cfg: UpdaterConfig{Settings: func() settings.Server { return settings.Defaults() }}}
	if got := u.updateTimeout() - u.jobTimeout(); got < 6*time.Hour {
		t.Fatalf("download budget %s", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), u.updateTimeout())
	defer cancel()
	pctx, pcancel := pullContext(ctx, u.settings().UpdatesHealth()+verifyMargin)
	defer pcancel()
	if dl, _ := pctx.Deadline(); time.Until(dl) < 6*time.Hour {
		t.Fatalf("the pull gets %s", time.Until(dl))
	}
}
