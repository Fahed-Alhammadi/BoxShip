package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
)

// b3Seal is a stand-in sealer: the "sealed" value records the id it was
// sealed for.
func b3Seal(pass string) func(int64) ([]byte, error) {
	return func(id int64) ([]byte, error) { return []byte(fmt.Sprintf("%d:%s", id, pass)), nil }
}

// b3Reseal seals for the final row: the value records id, address and user.
func b3Reseal(pass string) func(RegistryRow) ([]byte, error) {
	return func(r RegistryRow) ([]byte, error) {
		return []byte(fmt.Sprintf("%d|%s|%s:%s", r.ID, r.Address, r.Username, pass)), nil
	}
}

func b3Ptr[T any](v T) *T { return &v }

func b3Registry(t *testing.T, s *Store, name, addr string, shared bool) RegistryRow {
	t.Helper()
	r, err := s.CreateRegistry(context.Background(),
		RegistryRow{Name: name, Kind: "v2", Address: addr, Username: "u", Shared: shared}, b3Seal("pw"))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return r
}

func TestRegistryCRUD(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	r := b3Registry(t, s, "Work", "registry.example.com:5000", true)
	if r.ID == 0 || r.Name != "Work" || r.Kind != "v2" || !r.Shared || r.CreatedAt.IsZero() || r.UpdatedAt.IsZero() {
		t.Fatalf("created %+v", r)
	}
	if want := fmt.Sprintf("%d:pw", r.ID); string(r.Secret) != want {
		t.Fatalf("secret %q, want %q (sealed for the row's id)", r.Secret, want)
	}
	b3Registry(t, s, "alpha", "ghcr.io", false)

	list, err := s.ListRegistries(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "alpha" || list[1].Name != "Work" {
		t.Fatalf("list %+v %v", list, err)
	}
	got, err := s.RegistryByAddress(ctx, "registry.example.com:5000")
	if err != nil || got.ID != r.ID {
		t.Fatalf("by address %+v %v", got, err)
	}
	if _, err := s.RegistryByAddress(ctx, "nope.example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown address: %v", err)
	}

	// Rename and unshare, keeping the secret.
	upd, err := s.UpdateRegistry(ctx, r.ID, RegistryChange{Name: b3Ptr("Work 2"), Shared: b3Ptr(false)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = s.RegistryByID(ctx, r.ID)
	if got.Name != "Work 2" || got.Shared || !bytes.Equal(got.Secret, r.Secret) || upd.Name != got.Name {
		t.Fatalf("after update %+v (returned %+v)", got, upd)
	}

	// Address or user change without a new secret is refused; with one it
	// works, and the sealer sees the final address and user name.
	if _, err := s.UpdateRegistry(ctx, r.ID, RegistryChange{Address: b3Ptr("other.example.com")}, nil); !errors.Is(err, ErrResealRequired) {
		t.Fatalf("address change without reseal: %v", err)
	}
	if _, err := s.UpdateRegistry(ctx, r.ID, RegistryChange{Username: b3Ptr("someone-else")}, nil); !errors.Is(err, ErrResealRequired) {
		t.Fatalf("user change without reseal: %v", err)
	}
	if _, err := s.UpdateRegistry(ctx, r.ID, RegistryChange{Address: b3Ptr("other.example.com")}, b3Reseal("new")); err != nil {
		t.Fatal(err)
	}
	got, _ = s.RegistryByID(ctx, r.ID)
	if got.Address != "other.example.com" || got.Name != "Work 2" || string(got.Secret) != fmt.Sprintf("%d|other.example.com|u:new", r.ID) {
		t.Fatalf("after reseal %+v", got)
	}

	if err := s.DeleteRegistry(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRegistry(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := s.RegistryByID(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("by id after delete: %v", err)
	}
	if _, err := s.UpdateRegistry(ctx, r.ID, RegistryChange{Name: b3Ptr("x")}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: %v", err)
	}
}

func TestRegistryUniqueness(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	a := b3Registry(t, s, "Work", "a.example.com", false)
	b3Registry(t, s, "Home", "b.example.com", false)
	for _, r := range []RegistryRow{
		{Name: "WORK", Kind: "v2", Address: "c.example.com", Username: "u"},  // name, case-insensitive
		{Name: "Other", Kind: "v2", Address: "a.example.com", Username: "u"}, // address
	} {
		if _, err := s.CreateRegistry(ctx, r, b3Seal("pw")); !errors.Is(err, ErrConflict) {
			t.Fatalf("create %+v: %v", r, err)
		}
	}
	if _, err := s.UpdateRegistry(ctx, a.ID, RegistryChange{Name: b3Ptr("home")}, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("rename to taken name: %v", err)
	}
	if _, err := s.UpdateRegistry(ctx, a.ID, RegistryChange{Address: b3Ptr("b.example.com")}, b3Reseal("pw")); !errors.Is(err, ErrConflict) {
		t.Fatalf("move to taken address: %v", err)
	}
	if list, _ := s.ListRegistries(ctx); len(list) != 2 {
		t.Fatalf("rows %d", len(list))
	}
}

func TestRegistryCreateSealFailureLeavesNoRow(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	_, err := s.CreateRegistry(ctx, RegistryRow{Name: "x", Kind: "v2", Address: "x.example.com", Username: "u"},
		func(int64) ([]byte, error) { return nil, errors.New("no key") })
	if err == nil {
		t.Fatal("no error")
	}
	if list, _ := s.ListRegistries(ctx); len(list) != 0 {
		t.Fatalf("rows left: %+v", list)
	}
	if _, err := s.CreateRegistry(ctx, RegistryRow{Name: "x"}, nil); err == nil {
		t.Fatal("nil seal accepted")
	}
}

// TestRegistryUpdateKeepsOtherFields: two saves that each send one field
// (as two admins editing at once) do not revert each other.
func TestRegistryUpdateKeepsOtherFields(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	r := b3Registry(t, s, "Work", "a.example.com", false)
	if _, err := s.UpdateRegistry(ctx, r.ID, RegistryChange{Shared: b3Ptr(true)}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRegistry(ctx, r.ID, RegistryChange{Name: b3Ptr("Renamed")}, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := s.RegistryByID(ctx, r.ID)
	if got.Name != "Renamed" || !got.Shared {
		t.Fatalf("lost an update: %+v", got)
	}
}
