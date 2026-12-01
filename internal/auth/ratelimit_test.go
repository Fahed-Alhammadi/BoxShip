package auth

import (
	"sync"
	"testing"
	"time"
)

func TestLimiterBlocksAfterFive(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := &LoginLimiter{Now: func() time.Time { return now }}
	for i := 0; i < 4; i++ {
		l.Fail("a|1.2.3.4")
	}
	if !l.Allowed("a|1.2.3.4") {
		t.Fatal("blocked after 4 failures")
	}
	l.Fail("a|1.2.3.4")
	if l.Allowed("a|1.2.3.4") {
		t.Fatal("allowed after 5 failures")
	}
	if !l.Allowed("b|1.2.3.4") {
		t.Fatal("other key affected")
	}
	now = now.Add(14 * time.Minute)
	if l.Allowed("a|1.2.3.4") {
		t.Fatal("allowed before window passed")
	}
	now = now.Add(2 * time.Minute)
	if !l.Allowed("a|1.2.3.4") {
		t.Fatal("still blocked after window")
	}
}

func TestLimiterReset(t *testing.T) {
	l := &LoginLimiter{}
	for i := 0; i < 5; i++ {
		l.Fail("k")
	}
	l.Reset("k")
	if !l.Allowed("k") {
		t.Fatal("blocked after reset")
	}
}

func TestLimiterFailuresAgeOutIndividually(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := &LoginLimiter{Now: func() time.Time { return now }}
	for i := 0; i < 4; i++ {
		l.Fail("k")
		now = now.Add(5 * time.Minute)
	}
	// failures at 0,5,10,15 min; now=20: those at 0 and 5 are 15m+ old
	l.Fail("k")
	if !l.Allowed("k") {
		t.Fatal("old failures should have aged out")
	}
}

func TestLimiterConcurrent(t *testing.T) {
	l := &LoginLimiter{}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.Fail("k")
			l.Allowed("k")
			l.Reset("x")
		}()
	}
	wg.Wait()
	if l.Allowed("k") {
		t.Fatal("expected blocked")
	}
}

func TestLimiterAcquireBoundsInFlight(t *testing.T) {
	l := &LoginLimiter{}
	for i := 0; i < 5; i++ {
		if !l.Acquire("k") {
			t.Fatalf("acquire %d refused", i)
		}
	}
	if l.Acquire("k") {
		t.Fatal("sixth in-flight acquire allowed")
	}
	if !l.Acquire("other") {
		t.Fatal("other key affected")
	}
	// A failure converts a reservation into a recorded failure.
	l.Fail("k")
	l.Release("k")
	if l.Acquire("k") {
		t.Fatal("acquire allowed with 1 failure + 4 in flight + new = 6")
	}
	// A success frees the reservation.
	l.Reset("k")
	for i := 0; i < 4; i++ {
		l.Release("k")
	}
	for i := 0; i < 5; i++ {
		if !l.Acquire("k") {
			t.Fatalf("acquire %d refused after release", i)
		}
	}
}

func TestLimiterReadsLimitsEachCall(t *testing.T) {
	max := 3
	l := &LoginLimiter{Limits: func() (int, time.Duration) { return max, time.Hour }}
	for i := 0; i < 3; i++ {
		l.Fail("k")
	}
	if l.Allowed("k") {
		t.Fatal("allowed after 3 failures with max 3")
	}
	max = 10
	if !l.Allowed("k") {
		t.Fatal("raising max mid-window did not allow again")
	}
}
