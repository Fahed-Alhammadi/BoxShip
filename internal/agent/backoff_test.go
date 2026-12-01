package agent

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

func TestAgentBackoffSchedule(t *testing.T) {
	top := &Backoff{rand: func() float64 { return 0.999999 }}
	var got []time.Duration
	for range 9 {
		got = append(got, top.Next().Round(time.Second))
	}
	want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60, 60}
	for i := range want {
		if got[i] != want[i]*time.Second {
			t.Fatalf("schedule %v", got)
		}
	}
	// Full jitter: anywhere from 0 to the ceiling.
	low := &Backoff{rand: func() float64 { return 0 }}
	for range 5 {
		if d := low.Next(); d != 0 {
			t.Fatalf("low %v", d)
		}
	}
	real := &Backoff{}
	for i := range 50 {
		c := real.Ceiling()
		if d := real.Next(); d < 0 || d > c {
			t.Fatalf("attempt %d: %v outside [0, %v]", i, d, c)
		}
	}
	real.Reset()
	if c := real.Ceiling(); c != time.Second {
		t.Fatalf("after reset %v", c)
	}
}

func TestClassifyCloseCodes(t *testing.T) {
	cases := []struct {
		err  error
		kind retryKind
		wait time.Duration
	}{
		{errors.New("dial tcp: connection refused"), retryBackoff, 0},
		{&tunnel.CloseError{Code: tunnel.CloseGoingAway}, retryBackoff, 0},
		{&tunnel.CloseError{Code: tunnel.CloseReplaced}, retryBackoff, 0},
		{&tunnel.CloseError{}, retryBackoff, 0},
		{&tunnel.CloseError{Code: tunnel.CloseRemoved}, retryRemoved, 5 * time.Minute},
		{&tunnel.CloseError{Code: tunnel.CloseRepaired}, retryRepaired, 5 * time.Minute},
		{&tunnel.RefusedError{Code: tunnel.CloseAuthFailed}, retryAuth, 5 * time.Minute},
		{fmt.Errorf("wrapped: %w", &tunnel.RefusedError{Code: tunnel.CloseIncompatible}), retryVersion, 10 * time.Minute},
	}
	for _, tc := range cases {
		k, _ := classify(tc.err)
		if k != tc.kind || k.slowDelay() != tc.wait {
			t.Fatalf("%v: kind %v wait %v", tc.err, k, k.slowDelay())
		}
	}
}
