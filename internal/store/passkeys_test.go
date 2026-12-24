package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

func testPasskey(userID int64, credID string) Passkey {
	return Passkey{
		UserID: userID, CredentialID: []byte(credID), PublicKey: []byte("cose-" + credID), AAGUID: make([]byte, 16),
		Transports: "internal,hybrid", BackupEligible: true, Name: "Laptop", CreatedAt: time.Unix(1_800_000_000, 0),
	}
}

func TestPasskeyHandleIsSetOnceAndFindsTheUser(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a, b := mustUser(t, s, "a", true), mustUser(t, s, "b", false)
	first := bytes.Repeat([]byte{1}, 32)
	h, err := s.PasskeyHandle(ctx, a.ID, first)
	if err != nil || !bytes.Equal(h, first) {
		t.Fatalf("first handle %x: %v", h, err)
	}
	// A later candidate never replaces it.
	if h, err = s.PasskeyHandle(ctx, a.ID, bytes.Repeat([]byte{2}, 32)); err != nil || !bytes.Equal(h, first) {
		t.Fatalf("handle changed to %x: %v", h, err)
	}
	if u, err := s.UserByPasskeyHandle(ctx, first); err != nil || u.ID != a.ID {
		t.Fatalf("lookup: %+v %v", u, err)
	}
	for _, unknown := range [][]byte{nil, {}, bytes.Repeat([]byte{9}, 32)} {
		if _, err := s.UserByPasskeyHandle(ctx, unknown); !errors.Is(err, ErrNotFound) {
			t.Fatalf("handle %x: %v", unknown, err)
		}
	}
	// Users without a handle (NULL) never collide; two users never share one.
	if _, err := s.PasskeyHandle(ctx, b.ID, first); err == nil {
		t.Fatal("two users got the same handle")
	}
	if _, err := s.PasskeyHandle(ctx, 99, first); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestPasskeyCRUD(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a, b := mustUser(t, s, "a", true), mustUser(t, s, "b", false)
	if list, err := s.ListPasskeys(ctx, a.ID); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty list: %v %v", list, err)
	}
	p, err := s.AddPasskey(ctx, testPasskey(a.ID, "c1"), 10)
	if err != nil || p.ID == 0 || !p.LastUsedAt.IsZero() {
		t.Fatalf("add: %+v %v", p, err)
	}
	got, err := s.PasskeyByID(ctx, a.ID, p.ID)
	if err != nil || got.Name != "Laptop" || string(got.CredentialID) != "c1" || string(got.PublicKey) != "cose-c1" ||
		got.Transports != "internal,hybrid" || !got.BackupEligible || got.BackupState || got.SignCount != 0 ||
		len(got.AAGUID) != 16 || !got.CreatedAt.Equal(time.Unix(1_800_000_000, 0)) || !got.LastUsedAt.IsZero() {
		t.Fatalf("read back %+v: %v", got, err)
	}
	// A credential id is unique across all users.
	if _, err := s.AddPasskey(ctx, testPasskey(b.ID, "c1"), 10); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate credential id: %v", err)
	}
	if _, err := s.AddPasskey(ctx, testPasskey(99, "c9"), 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	// Another user cannot read, rename or delete it.
	if _, err := s.PasskeyByID(ctx, b.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read by another user: %v", err)
	}
	if err := s.RenamePasskey(ctx, b.ID, p.ID, "mine"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rename by another user: %v", err)
	}
	if err := s.DeletePasskey(ctx, b.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete by another user: %v", err)
	}
	if err := s.RenamePasskey(ctx, a.ID, p.ID, "Phone"); err != nil {
		t.Fatal(err)
	}
	p2, err := s.AddPasskey(ctx, testPasskey(a.ID, "c2"), 10)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListPasskeys(ctx, a.ID)
	if len(list) != 2 || list[0].Name != "Phone" || list[1].ID != p2.ID {
		t.Fatalf("list %+v", list)
	}
	if n := passkeyCount(t, s, a.ID); n != 2 {
		t.Fatalf("count %d", n)
	}
	// The admin listing carries the count.
	if l, err := s.UserListingByID(ctx, a.ID); err != nil || l.Passkeys != 2 {
		t.Fatalf("listing %+v %v", l, err)
	}
	all, _ := s.ListUsers(ctx)
	for _, u := range all {
		if want := map[int64]int{a.ID: 2, b.ID: 0}[u.ID]; u.Passkeys != want {
			t.Fatalf("user %s: %d passkeys, want %d", u.Username, u.Passkeys, want)
		}
	}
	if err := s.DeletePasskey(ctx, a.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePasskey(ctx, a.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestPasskeyLimit(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a, b := mustUser(t, s, "a", true), mustUser(t, s, "b", false)
	for i := range 3 {
		if _, err := s.AddPasskey(ctx, testPasskey(a.ID, string(rune('a'+i))), 3); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddPasskey(ctx, testPasskey(a.ID, "z"), 3); !errors.Is(err, ErrTooManyPasskeys) {
		t.Fatalf("fourth passkey: %v", err)
	}
	// The limit is per user.
	if _, err := s.AddPasskey(ctx, testPasskey(b.ID, "z"), 3); err != nil {
		t.Fatal(err)
	}
}

func TestUsePasskeyCounterOnlyMovesForward(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a := mustUser(t, s, "a", true)
	p, _ := s.AddPasskey(ctx, testPasskey(a.ID, "c1"), 10)
	now := time.Unix(1_800_000_100, 0)
	use := func(count uint32, want bool) {
		t.Helper()
		if ok, err := s.UsePasskey(ctx, p.ID, count, true, now); err != nil || ok != want {
			t.Fatalf("UsePasskey(%d) = %v, %v; want %v", count, ok, err, want)
		}
	}
	use(0, true) // authenticators without a counter stay at 0
	use(0, true)
	got, _ := s.PasskeyByID(ctx, a.ID, p.ID)
	if !got.LastUsedAt.Equal(now) || !got.BackupState || got.SignCount != 0 {
		t.Fatalf("after use %+v", got)
	}
	use(5, true)
	use(5, false) // the same counter again
	use(3, false) // going backwards
	use(0, false) // back to "no counter"
	use(6, true)
	if got, _ = s.PasskeyByID(ctx, a.ID, p.ID); got.SignCount != 6 {
		t.Fatalf("counter %d", got.SignCount)
	}
	if _, err := s.UsePasskey(ctx, 99, 1, false, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown passkey: %v", err)
	}
}

func TestDeleteUserPasskeysAndCascade(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a, b := mustUser(t, s, "a", true), mustUser(t, s, "b", false)
	for _, id := range []string{"b1", "b2"} {
		if _, err := s.AddPasskey(ctx, testPasskey(b.ID, id), 10); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddPasskey(ctx, testPasskey(a.ID, "a1"), 10); err != nil {
		t.Fatal(err)
	}
	handle, _ := s.PasskeyHandle(ctx, b.ID, bytes.Repeat([]byte{4}, 32))
	sess := Session{TokenHash: []byte("t"), UserID: b.ID, CSRFToken: "c", ExpiresAt: time.Now().Add(time.Hour), LastSeenAt: time.Now()}
	if err := s.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	// Without endSessions the session stays.
	if n, err := s.DeleteUserPasskeys(ctx, b.ID, false); err != nil || n != 2 {
		t.Fatalf("removed %d: %v", n, err)
	}
	if _, err := s.SessionByTokenHash(ctx, sess.TokenHash); err != nil {
		t.Fatalf("session ended: %v", err)
	}
	if _, err := s.AddPasskey(ctx, testPasskey(b.ID, "b3"), 10); err != nil {
		t.Fatal(err)
	}
	if n, err := s.DeleteUserPasskeys(ctx, b.ID, true); err != nil || n != 1 {
		t.Fatalf("removed %d: %v", n, err)
	}
	if _, err := s.SessionByTokenHash(ctx, sess.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session kept: %v", err)
	}
	// The handle stays, and the other user's passkeys are untouched.
	if h, _ := s.PasskeyHandle(ctx, b.ID, bytes.Repeat([]byte{5}, 32)); !bytes.Equal(h, handle) {
		t.Fatal("handle changed by removing the passkeys")
	}
	if n := passkeyCount(t, s, a.ID); n != 1 {
		t.Fatalf("other user's passkeys: %d", n)
	}
	if _, err := s.DeleteUserPasskeys(ctx, 99, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}

	// Deleting a user takes their passkeys along. A password change does not.
	if _, err := s.AddPasskey(ctx, testPasskey(b.ID, "b4"), 10); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPassword(ctx, b.ID, "new-hash", false); err != nil {
		t.Fatal(err)
	}
	if n := passkeyCount(t, s, b.ID); n != 1 {
		t.Fatalf("password change removed passkeys: %d left", n)
	}
	if err := s.DeleteUser(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM passkeys WHERE user_id = ?`, b.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("user delete left %d passkeys: %v", n, err)
	}
}

func passkeyCount(t *testing.T, st *Store, userID int64) int {
	t.Helper()
	keys, err := st.ListPasskeys(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}
