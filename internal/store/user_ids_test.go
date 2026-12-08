package store

import (
	"context"
	"testing"
)

// TestUserIDsNeverReused: deleting the newest user does not free its id for
// the next new user (both create paths), and older deletions keep the
// highest mark.
func TestUserIDsNeverReused(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateUser(ctx, "admin", "h", true); err != nil {
		t.Fatal(err)
	}
	a, err := s.CreateUser(ctx, "a", "h", false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateUserWithProfile(ctx, "b", "h", false, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateUser(ctx, "c", "h", false)
	if err != nil {
		t.Fatal(err)
	}
	if c.ID <= b.ID {
		t.Fatalf("new user got id %d, deleted user had %d", c.ID, b.ID)
	}
	// Deleting an older user must not lower the mark.
	if err := s.DeleteUser(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	d, err := s.CreateUserWithProfile(ctx, "d", "h", false, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if d.ID <= c.ID {
		t.Fatalf("new user got id %d, highest deleted id was %d", d.ID, c.ID)
	}
	if got, err := s.UserByID(ctx, d.ID); err != nil || got.Username != "d" {
		t.Fatalf("lookup by the returned id: %+v %v", got, err)
	}
}
