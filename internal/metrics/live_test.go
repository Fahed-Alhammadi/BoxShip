package metrics

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
)

func b1Frame(t *testing.T, ch <-chan HostLive) HostLive {
	t.Helper()
	select {
	case f, ok := <-ch:
		if !ok {
			t.Fatal("channel closed")
		}
		return f
	case <-time.After(5 * time.Second):
		t.Fatal("no frame")
	}
	return HostLive{}
}

func b1LiveEnv(t *testing.T) (*b1Env, *b1Rising) {
	e := b1NewEnv(t)
	e.settings(func(s *settings.Server) { s.MetricsLiveSeconds = 0 }) // minLive (20 ms in tests)
	e.clock = nil
	e.c.cfg.Now = time.Now // live rates need real time between polls
	p := &b1Rising{}
	e.addHost(hosts.LocalID, p, &dockertest.FakeAPI{})
	e.c.liveLinger = 50 * time.Millisecond
	return e, p
}

func TestLiveSharedPoller(t *testing.T) {
	e, probe := b1LiveEnv(t)
	a, cancelA, err := e.c.LiveUser(hosts.LocalID, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, cancelB, err := e.c.LiveUser(hosts.LocalID, 0)
	if err != nil {
		t.Fatal(err)
	}
	first := b1Frame(t, a)
	if first.Type != FrameSample || first.Source != "host" || first.MemUsed == nil || first.T == 0 {
		t.Fatalf("first frame %+v", first)
	}
	var withCPU HostLive
	for range 20 {
		if withCPU = b1Frame(t, a); withCPU.CPU != nil {
			break
		}
	}
	if withCPU.CPU == nil || withCPU.NetRx == nil {
		t.Fatalf("no rates in live frames: %+v", withCPU)
	}
	for range 3 {
		b1Frame(t, b)
	}
	if n := e.c.live.pollerCount(); n != 1 {
		t.Fatalf("pollers %d", n)
	}
	// One probe read per period, not per subscriber.
	probe.mu.Lock()
	reads := probe.n
	probe.mu.Unlock()
	time.Sleep(200 * time.Millisecond)
	probe.mu.Lock()
	perPeriod := float64(probe.n-reads) / (200.0 / 20.0)
	probe.mu.Unlock()
	if perPeriod > 1.5 {
		t.Fatalf("%.1f probe reads per period with two subscribers", perPeriod)
	}

	cancelA()
	cancelA() // twice is fine
	if _, ok := <-a; ok {
		// drain the buffered frame, then it must be closed
		if _, ok := <-a; ok {
			t.Fatal("channel not closed after cancel")
		}
	}
	cancelB()
	deadline := time.Now().Add(3 * time.Second)
	for e.c.live.pollerCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := e.c.live.pollerCount(); n != 0 {
		t.Fatalf("poller still running after the last subscriber left: %d", n)
	}
}

func TestLiveLingerKeepsPoller(t *testing.T) {
	e, _ := b1LiveEnv(t)
	e.c.liveLinger = time.Hour
	_, cancel, err := e.c.LiveUser(hosts.LocalID, 0)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	ch, cancel2, err := e.c.LiveUser(hosts.LocalID, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel2()
	b1Frame(t, ch)
	if n := e.c.live.pollerCount(); n != 1 {
		t.Fatalf("pollers %d", n)
	}
}

func TestLiveCaps(t *testing.T) {
	e, _ := b1LiveEnv(t)
	var cancels []func()
	defer func() {
		for _, c := range cancels {
			c()
		}
	}()
	for i := range MaxLivePerHost {
		_, c, err := e.c.LiveUser(hosts.LocalID, 0)
		if err != nil {
			t.Fatalf("subscriber %d: %v", i, err)
		}
		cancels = append(cancels, c)
	}
	if _, _, err := e.c.LiveUser(hosts.LocalID, 0); !errors.Is(err, ErrBusy) {
		t.Fatalf("per host cap: %v", err)
	}
	for h := 1; len(cancels) < MaxLiveTotal; h++ {
		id := fmt.Sprintf("%012d", h)
		for range MaxLivePerHost {
			if len(cancels) == MaxLiveTotal {
				break
			}
			_, c, err := e.c.LiveUser(id, 0)
			if err != nil {
				t.Fatalf("subscriber %d: %v", len(cancels), err)
			}
			cancels = append(cancels, c)
		}
	}
	if _, _, err := e.c.LiveUser("ffffffffffff", 0); !errors.Is(err, ErrBusy) {
		t.Fatalf("total cap: %v", err)
	}
	cancels[0]()
	_, c, err := e.c.LiveUser("ffffffffffff", 0)
	if err != nil {
		t.Fatalf("after one left: %v", err)
	}
	cancels = append(cancels, c)
}

func TestLiveSlowSubscriberDoesNotBlock(t *testing.T) {
	e, _ := b1LiveEnv(t)
	slow, cancelSlow, err := e.c.LiveUser(hosts.LocalID, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer cancelSlow()
	fast, cancelFast, err := e.c.LiveUser(hosts.LocalID, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer cancelFast()
	var last int64
	for range 10 {
		f := b1Frame(t, fast)
		last = f.T
	}
	if len(slow) != 1 {
		t.Fatalf("slow channel holds %d frames", len(slow))
	}
	// The slow subscriber gets the newest frame, not the first one.
	if f := <-slow; f.T < last-1 {
		t.Fatalf("stale frame %d vs %d", f.T, last)
	}
}

func TestLiveErrorFrames(t *testing.T) {
	e, _ := b1LiveEnv(t)
	ch, cancel, err := e.c.LiveUser("aaaaaaaaaaaa", 0) // not in the registry
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if f := b1Frame(t, ch); f.Type != FrameError || f.Message != "this host was removed" {
		t.Fatalf("frame %+v", f)
	}
	e.reg.add(hosts.Host{ID: "bbbbbbbbbbbb", Status: hosts.Offline, Error: "agent not connected"}, nil)
	ch2, cancel2, _ := e.c.LiveUser("bbbbbbbbbbbb", 0)
	defer cancel2()
	if f := b1Frame(t, ch2); f.Type != FrameError || f.Message != "agent not connected" {
		t.Fatalf("frame %+v", f)
	}
	e.reg.add(hosts.Host{ID: "cccccccccccc"}, &dockertest.FakeAPI{}) // no probe: unsupported
	ch3, cancel3, _ := e.c.LiveUser("cccccccccccc", 0)
	defer cancel3()
	if f := b1Frame(t, ch3); f.Type != FrameError || f.Message != "no probe" {
		t.Fatalf("frame %+v", f)
	}
}
