package hosts

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

func TestLocalHostUnreachableWhenPingFails(t *testing.T) {
	f := &dockertest.FakeAPI{PingErr: errors.New("permission denied while trying to connect")}
	l := NewLocal(f, "local", "")
	hs := l.List(context.Background())
	if len(hs) != 1 || hs[0].ID != "local" || hs[0].Status != Unreachable || !strings.Contains(hs[0].Error, "permission denied") {
		t.Fatalf("got %+v", hs)
	}
}

func TestLocalOnlineAndPingCache(t *testing.T) {
	f := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0", OS: "linux", Arch: "amd64"}}
	now := time.Unix(1000, 0)
	l := NewLocal(f, "local", "")
	l.Now = func() time.Time { return now }
	ctx := context.Background()

	h := l.List(ctx)[0]
	if h.Status != Online || h.Engine.Version != "27.0" || h.Name != "local" || h.Kind != "local" {
		t.Fatalf("got %+v", h)
	}
	l.List(ctx)
	if _, _, err := l.Get(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	if n := len(f.Recorded()); n != 1 {
		t.Fatalf("ping calls within TTL = %d, want 1", n)
	}
	now = now.Add(11 * time.Second)
	f.PingErr = errors.New("gone")
	if h := l.List(ctx)[0]; h.Status != Unreachable {
		t.Fatalf("after TTL got %+v", h)
	}
	if n := len(f.Recorded()); n != 2 {
		t.Fatalf("ping calls after TTL = %d, want 2", n)
	}
}

func TestLocalGetUnknown(t *testing.T) {
	l := NewLocal(&dockertest.FakeAPI{}, "local", "")
	if _, _, err := l.Get(context.Background(), "nope"); !errors.Is(err, ErrUnknownHost) {
		t.Fatalf("err = %v", err)
	}
}

// ctxPing fails like the SDK does when the ping context is cancelled.
type ctxPing struct{ *dockertest.FakeAPI }

func (c ctxPing) Ping(ctx context.Context) (docker.EngineInfo, error) {
	if err := ctx.Err(); err != nil {
		return docker.EngineInfo{}, err
	}
	return c.FakeAPI.Ping(ctx)
}

func TestCancelledRequestDoesNotPoisonPingCache(t *testing.T) {
	l := NewLocal(ctxPing{&dockertest.FakeAPI{}}, "local", "")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	l.List(cancelled)
	if h := l.List(context.Background())[0]; h.Status != Online {
		t.Fatalf("got %+v", h)
	}
}

func TestLocalRefreshAsksAgain(t *testing.T) {
	f := &dockertest.FakeAPI{}
	l := NewLocal(f, "local", "")
	l.List(context.Background())
	f.PingErr = errors.New("gone")
	l.Refresh()
	if h := l.List(context.Background())[0]; h.Status != Unreachable {
		t.Fatalf("got %+v", h)
	}
}
