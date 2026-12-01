package auth

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestEnsureAdminCreatesFromEnv(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	cfg := config.Config{AdminUsername: "  root  ", AdminPassword: "a-long-enough-password"}
	if err := EnsureAdmin(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	u, err := st.UserByUsername(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	if !u.IsAdmin {
		t.Fatal("not admin")
	}
	if ok, err := VerifyPassword(u.PasswordHash, cfg.AdminPassword); err != nil || !ok {
		t.Fatalf("password does not verify: %v %v", ok, err)
	}
}

func TestEnsureAdminRequiresEnvWhenEmpty(t *testing.T) {
	for _, cfg := range []config.Config{
		{},
		{AdminUsername: "root"},
		{AdminPassword: "a-long-enough-password"},
		{AdminUsername: "   ", AdminPassword: "a-long-enough-password"},
	} {
		err := EnsureAdmin(context.Background(), newStore(t), cfg)
		if err == nil || err.Error() != "no admin user: set BOXSHIP_ADMIN_USERNAME and BOXSHIP_ADMIN_PASSWORD in .env" {
			t.Errorf("cfg %+v: got %v", cfg, err)
		}
	}
}

func TestEnsureAdminRejectsShortPassword(t *testing.T) {
	st := newStore(t)
	err := EnsureAdmin(context.Background(), st, config.Config{AdminUsername: "root", AdminPassword: "short"})
	if err == nil || !strings.Contains(err.Error(), "BOXSHIP_ADMIN_PASSWORD") || !strings.Contains(err.Error(), "12") {
		t.Fatalf("got %v", err)
	}
	if n, _ := st.CountAdmins(context.Background()); n != 0 {
		t.Fatal("admin created")
	}
}

func TestEnsureAdminIgnoresEnvWhenAdminExists(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	orig, _ := HashPassword("original-password-1")
	if _, err := st.CreateUser(ctx, "root", orig, true); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{AdminUsername: "root", AdminPassword: "different-password-2"}
	if err := EnsureAdmin(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	u, _ := st.UserByUsername(ctx, "root")
	if u.PasswordHash != orig {
		t.Fatal("password changed")
	}
	if err := EnsureAdmin(ctx, st, config.Config{}); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureAdminRejectsExamplePassword(t *testing.T) {
	st := newStore(t)
	err := EnsureAdmin(context.Background(), st, config.Config{AdminUsername: "admin", AdminPassword: PlaceholderPassword})
	if err == nil || !strings.Contains(err.Error(), "example value") {
		t.Fatalf("err = %v", err)
	}
	if n, _ := st.CountAdmins(context.Background()); n != 0 {
		t.Fatalf("admins = %d", n)
	}
}

// Sign-in refuses usernames that fail validate.Username before any lookup,
// so the first admin must not get such a name: it could never sign in.
func TestEnsureAdminRejectsInvalidUsername(t *testing.T) {
	for _, name := range []string{"john doe", "a|b", "-admin", strings.Repeat("a", 65)} {
		st := newStore(t)
		err := EnsureAdmin(context.Background(), st, config.Config{AdminUsername: name, AdminPassword: "a-long-enough-password"})
		if err == nil || !strings.Contains(err.Error(), "BOXSHIP_ADMIN_USERNAME") {
			t.Errorf("%q: got %v", name, err)
		}
		if n, _ := st.CountAdmins(context.Background()); n != 0 {
			t.Errorf("%q: admin created", name)
		}
	}
}
