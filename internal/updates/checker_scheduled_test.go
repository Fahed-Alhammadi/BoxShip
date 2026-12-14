package updates

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// TestScheduledResultOnlyFromSchedule: automatic updates hang on
// OnScheduledResult, so no kind of Check now may call it; OnResult still
// hears every check.
func TestScheduledResultOnlyFromSchedule(t *testing.T) {
	e := newB1Env(t)
	ctx := context.Background()
	b1Run(e.local, "web", "nginx:1", b1D('1'), "nginx@"+b1D('a'))

	var mu sync.Mutex
	all, scheduled := 0, 0
	e.c.OnResult(func(h string, _ []Check) {
		if h == hosts.LocalID {
			mu.Lock()
			all++
			mu.Unlock()
		}
	})
	e.c.OnScheduledResult(func(h string, _ []Check) {
		if h == hosts.LocalID {
			mu.Lock()
			scheduled++
			mu.Unlock()
		}
	})
	counts := func() (int, int) {
		mu.Lock()
		defer mu.Unlock()
		return all, scheduled
	}

	if err := e.c.CheckHost(ctx, hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	e.clock.add(2 * time.Minute)
	if err := e.c.CheckAll(ctx); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Minute)
	if _, err := e.c.CheckImage(ctx, hosts.LocalID, "nginx:1"); err != nil {
		t.Fatal(err)
	}
	if a, s := counts(); a != 3 || s != 0 {
		t.Fatalf("after Check now: all %d, scheduled %d; want 3, 0", a, s)
	}
	e.c.runHosts(ctx, []string{hosts.LocalID}, true)
	if a, s := counts(); a != 4 || s != 1 {
		t.Fatalf("after a scheduled run: all %d, scheduled %d; want 4, 1", a, s)
	}
}

// TestCheckActivity: a background Check now reports the host busy at once
// and idle once the check is over, once each.
func TestCheckActivity(t *testing.T) {
	e := newB1Env(t)
	b1Run(e.local, "web", "nginx:1", b1D('1'), "nginx@"+b1D('a'))
	var mu sync.Mutex
	var got []bool
	idle := make(chan struct{})
	e.c.OnActivity(func(hostID string, checking bool) {
		if hostID != hosts.LocalID {
			return
		}
		mu.Lock()
		got = append(got, checking)
		mu.Unlock()
		if !checking {
			close(idle)
		}
	})
	if err := e.c.StartCheckHost(context.Background(), hosts.LocalID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-idle:
	case <-time.After(10 * time.Second):
		t.Fatal("no idle event")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("activity %v, want [true false]", got)
	}
}
