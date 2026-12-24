package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestSessionEndsAtMaxAge: a session used every day still ends at its
// maximum age from sign-in, and its expiry never slides past that point.
func TestSessionEndsAtMaxAge(t *testing.T) {
	e := newSessEnv(t)
	e.s.MaxAge = func() time.Duration { return 10 * 24 * time.Hour }
	ctx := context.Background()
	start := *e.now
	tok, _, err := e.s.Create(ctx, e.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	for day := 1; day < 10; day++ {
		*e.now = start.Add(time.Duration(day) * 24 * time.Hour)
		sess, _, _, err := e.s.ValidateSlide(ctx, tok)
		if err != nil {
			t.Fatalf("day %d: %v", day, err)
		}
		if limit := start.Add(10 * 24 * time.Hour); sess.ExpiresAt.After(limit) {
			t.Fatalf("day %d: expiry %v slid past the maximum age %v", day, sess.ExpiresAt, limit)
		}
	}
	*e.now = start.Add(10 * 24 * time.Hour)
	if _, _, _, err := e.s.ValidateSlide(ctx, tok); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("at the maximum age: %v", err)
	}
}

// TestSessionMaxAgeLoweredAppliesAtOnce: lowering the setting ends sessions
// already older than the new value, even when their stored expiry is later.
func TestSessionMaxAgeLoweredAppliesAtOnce(t *testing.T) {
	e := newSessEnv(t)
	maxAge := 30 * 24 * time.Hour
	e.s.MaxAge = func() time.Duration { return maxAge }
	ctx := context.Background()
	tok, _, err := e.s.Create(ctx, e.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	*e.now = e.now.Add(3 * 24 * time.Hour)
	if _, _, _, err := e.s.ValidateSlide(ctx, tok); err != nil {
		t.Fatal(err)
	}
	maxAge = 2 * 24 * time.Hour
	if _, _, _, err := e.s.ValidateSlide(ctx, tok); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("after lowering the maximum age: %v", err)
	}
}

// TestSessionMaxAgeDefault: without a MaxAge func a session lasts 30 days.
func TestSessionMaxAgeDefault(t *testing.T) {
	e := newSessEnv(t)
	if got := e.s.CurrentMaxAge(); got != 30*24*time.Hour {
		t.Fatalf("default maximum age %v", got)
	}
}
