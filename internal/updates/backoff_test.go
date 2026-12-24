package updates

import (
	"testing"
	"time"
)

func TestBackoff(t *testing.T) {
	var b Backoff
	t0 := time.Unix(1_800_000_000, 0)
	if ok, _ := b.Allow("hub", t0); !ok {
		t.Fatal("fresh key refused")
	}
	steps := []struct {
		retryAfter time.Duration
		want       time.Duration
	}{
		{0, 30 * time.Minute},
		{0, time.Hour},
		{0, 2 * time.Hour},
		{5 * time.Hour, 5 * time.Hour}, // Retry-After longer than the doubling wins
		{time.Minute, 8 * time.Hour},   // shorter does not
		{0, 16 * time.Hour},
		{0, 24 * time.Hour},
		{0, 24 * time.Hour},
		{48 * time.Hour, 24 * time.Hour}, // capped
	}
	now := t0
	for i, s := range steps {
		b.Fail("hub", now, s.retryAfter)
		ok, at := b.Allow("hub", now)
		if ok || !at.Equal(now.Add(s.want)) {
			t.Fatalf("step %d: ok=%t retry at +%s, want +%s", i, ok, at.Sub(now), s.want)
		}
		if ok, _ := b.Allow("hub", now.Add(s.want)); !ok {
			t.Fatalf("step %d: still refused after the wait", i)
		}
		if ok, _ := b.Allow("local ghcr.io", now); !ok {
			t.Fatalf("step %d: another key refused", i)
		}
		now = now.Add(s.want)
	}
	b.OK("hub")
	b.Fail("hub", now, 0)
	if _, at := b.Allow("hub", now); !at.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("after OK the doubling restarts: +%s", at.Sub(now))
	}
}

// Four requests that were under way when the limit was reached are one
// event: 30 minutes, not 4 hours.
func TestBackoffCountsOneEventOnce(t *testing.T) {
	var b Backoff
	now := time.Unix(1_800_000_000, 0)
	for i := range 4 {
		b.Fail("hub", now.Add(time.Duration(i)*time.Second), 0)
	}
	if _, at := b.Allow("hub", now.Add(5*time.Second)); !at.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("retry at +%s, want 30m", at.Sub(now))
	}
	b.Fail("hub", now, 2*time.Hour) // a longer Retry-After still counts
	if _, at := b.Allow("hub", now); !at.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("retry at +%s, want 2h", at.Sub(now))
	}
	now = now.Add(2 * time.Hour)
	b.Fail("hub", now, 0) // the next event doubles once
	if _, at := b.Allow("hub", now); !at.Equal(now.Add(time.Hour)) {
		t.Fatalf("retry at +%s, want 1h", at.Sub(now))
	}
}
