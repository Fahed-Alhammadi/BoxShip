package docker_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// slowCreate makes the container only after the caller has gone.
type slowCreate struct {
	*dockertest.FakeAPI
	delay time.Duration // how long after the caller left the container appears
}

func (s *slowCreate) CreateContainer(ctx context.Context, req docker.CreateRequest) (string, []string, error) {
	<-ctx.Done()
	time.AfterFunc(s.delay, func() { _, _, _ = s.FakeAPI.CreateContainer(context.Background(), req) })
	return "", nil, ctx.Err()
}

func TestHelperRemovedWhenCreateIsCancelled(t *testing.T) {
	defer docker.SetUnseenHelperWaits([]time.Duration{0, 20 * time.Millisecond, 200 * time.Millisecond, time.Second})()
	f := helperFake()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := docker.RunVolumeHelper(ctx, &slowCreate{f, 50 * time.Millisecond}, helperImage, "data", []string{"list", "", "0"}, &bytes.Buffer{}, 10); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	created := func() bool {
		for _, c := range f.Recorded() {
			if strings.HasPrefix(c, "create boxship-helper-") {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(5 * time.Second); !created() || len(helperIDs(f)) != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("created %t, helper left behind: %v", created(), helperIDs(f))
		}
	}
	for _, c := range f.Recorded() {
		if strings.HasPrefix(c, "remove ") && (!strings.HasPrefix(c, "remove boxship-helper-") || !strings.HasSuffix(c, "force=true volumes=false")) {
			t.Errorf("remove call %q", c)
		}
	}
	if _, ok := f.Container("boxship"); !ok || !f.HasVolume("data") {
		t.Fatal("something else was removed")
	}
}

// The engine's refusal made nothing, so nothing is removed.
func TestHelperCreateRefused(t *testing.T) {
	f := helperFake()
	if _, err := docker.RunVolumeHelper(context.Background(), f, "nope:1", "data", []string{"list", "", "0"}, &bytes.Buffer{}, 10); !errors.Is(err, docker.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	for _, c := range f.Recorded() {
		if strings.HasPrefix(c, "remove ") {
			t.Errorf("call %q", c)
		}
	}
}
