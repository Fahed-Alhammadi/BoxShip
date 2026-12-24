package auth

import (
	"context"
	"errors"
	"testing"
)

func TestRevokeUserKeepsCurrent(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	keep, _, err := e.s.Create(ctx, e.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := e.s.Create(ctx, e.user.ID)
	bob, err := e.st.CreateUser(ctx, "bob", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	bobTok, _, _ := e.s.Create(ctx, bob.ID)

	if err := e.s.RevokeUser(ctx, e.user.ID, keep); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.s.ValidateSlide(ctx, keep); err != nil {
		t.Fatalf("kept session revoked: %v", err)
	}
	if _, _, _, err := e.s.ValidateSlide(ctx, other); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("other session survived: %v", err)
	}
	if _, _, _, err := e.s.ValidateSlide(ctx, bobTok); err != nil {
		t.Fatalf("another user's session revoked: %v", err)
	}
	if err := e.s.RevokeUser(ctx, e.user.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.s.ValidateSlide(ctx, keep); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("revoke all kept a session: %v", err)
	}
}
