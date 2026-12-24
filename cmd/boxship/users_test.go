package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// b4UsersDB creates a database with an admin "root-admin" and a user "bob"
// (two-factor on, one session) and returns its data dir, the store, bob's
// id and bob's session token.
func b4UsersDB(t *testing.T) (dir string, st *store.Store, bobID int64, token string) {
	t.Helper()
	dir = t.TempDir()
	st, err := store.Open(filepath.Join(dir, "boxship.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	hash, _ := auth.HashPassword("old password long enough")
	if _, err := st.CreateUser(ctx, "root-admin", hash, true); err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser(ctx, "bob", hash, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetTOTPPending(ctx, bob.ID, []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if err := st.EnableTOTP(ctx, bob.ID, []byte("sealed"), 1, [][]byte{[]byte("h1")}); err != nil {
		t.Fatal(err)
	}
	token, _, err = (&auth.Sessions{Store: st}).Create(ctx, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	return dir, st, bob.ID, token
}

// b4SessionAlive reports whether the session token still validates.
func b4SessionAlive(st *store.Store, token string) bool {
	_, _, _, err := (&auth.Sessions{Store: st}).ValidateSlide(context.Background(), token)
	return err == nil
}

func b4RunUsers(dir, input string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	env := func(k string) string {
		if k == "BOXSHIP_DATA_DIR" {
			return dir
		}
		return ""
	}
	code := runUsers(args, env, strings.NewReader(input), &out, &errb)
	return code, out.String(), errb.String()
}

func TestUsersUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"list", "x"}, {"set-password"}, {"make-admin", "a", "b"}} {
		code, _, errb := b4RunUsers(t.TempDir(), "", args...)
		if code != 2 || !strings.Contains(errb, "usage: boxship users") {
			t.Errorf("%v: %d %q", args, code, errb)
		}
	}
}

func TestUsersList(t *testing.T) {
	dir, _, _, _ := b4UsersDB(t)
	code, out, errb := b4RunUsers(dir, "", "list")
	if code != 0 {
		t.Fatalf("%d %s", code, errb)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "root-admin") || !strings.Contains(lines[1], "admin") ||
		!strings.Contains(lines[2], "bob") || !strings.Contains(lines[2], "on") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestUsersSetPassword(t *testing.T) {
	dir, st, bobID, token := b4UsersDB(t)
	if code, _, errb := b4RunUsers(dir, "short\n", "set-password", "bob"); code != 1 || !strings.Contains(errb, "at least 12") {
		t.Fatalf("short password: %d %s", code, errb)
	}
	if code, _, errb := b4RunUsers(dir, "", "set-password", "bob"); code != 1 || !strings.Contains(errb, "no password") {
		t.Fatalf("empty input: %d %s", code, errb)
	}
	if !b4SessionAlive(st, token) {
		t.Fatal("failed attempts ended the session")
	}
	code, out, errb := b4RunUsers(dir, "a fresh password here\r\n", "set-password", "BOB")
	if code != 0 || !strings.Contains(out, "Password set for bob") {
		t.Fatalf("%d %s %s", code, out, errb)
	}
	if strings.Contains(out+errb, "a fresh password here") {
		t.Fatal("password echoed")
	}
	u, _ := st.UserByID(context.Background(), bobID)
	if ok, _ := auth.VerifyPassword(u.PasswordHash, "a fresh password here"); !ok || !u.MustChangePassword {
		t.Fatalf("password %v must-change %v", ok, u.MustChangePassword)
	}
	if b4SessionAlive(st, token) {
		t.Fatal("session kept")
	}
}

// Security review: typing the password into a terminal echoes it.
func TestUsersSetPasswordRefusesTerminal(t *testing.T) {
	dir, st, bobID, _ := b4UsersDB(t)
	tty, err := os.Open(os.DevNull) // a character device, like a TTY
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	if fi, _ := tty.Stat(); fi.Mode()&os.ModeCharDevice == 0 {
		t.Skip("no character device to stand in for a terminal")
	}
	before, _ := st.UserByID(context.Background(), bobID)
	var out, errb bytes.Buffer
	env := func(k string) string {
		if k == "BOXSHIP_DATA_DIR" {
			return dir
		}
		return ""
	}
	code := runUsers([]string{"set-password", "bob"}, env, tty, &out, &errb)
	if code != 2 || !strings.Contains(errb.String(), `pipe the password in: printf %s "$PW" | docker exec -i`) ||
		!strings.Contains(errb.String(), "users set-password bob") {
		t.Fatalf("%d %q", code, errb.String())
	}
	if after, _ := st.UserByID(context.Background(), bobID); after.PasswordHash != before.PasswordHash {
		t.Fatal("password changed")
	}
}

func TestUsersReset2FAAndMakeAdmin(t *testing.T) {
	dir, st, bobID, token := b4UsersDB(t)
	code, out, errb := b4RunUsers(dir, "", "reset-2fa", "bob")
	if code != 0 || !strings.Contains(out, "Two-factor sign-in is off for bob") {
		t.Fatalf("%d %s %s", code, out, errb)
	}
	if u, _ := st.UserByID(context.Background(), bobID); u.TwoFactorEnabled {
		t.Fatal("still on")
	}
	if n, _ := st.RecoveryCodesLeft(context.Background(), bobID); n != 0 {
		t.Fatalf("%d recovery codes left", n)
	}
	if b4SessionAlive(st, token) {
		t.Fatal("session kept")
	}
	if code, out, _ := b4RunUsers(dir, "", "make-admin", "bob"); code != 0 || !strings.Contains(out, "administrator") {
		t.Fatalf("make-admin %d %s", code, out)
	}
	if u, _ := st.UserByID(context.Background(), bobID); !u.IsAdmin {
		t.Fatal("not admin")
	}
}

func TestUsersRemovePasskeys(t *testing.T) {
	dir, st, bobID, token := b4UsersDB(t)
	ctx := context.Background()
	for i := range 2 {
		if _, err := st.AddPasskey(ctx, store.Passkey{UserID: bobID, CredentialID: []byte{byte(i)}, PublicKey: []byte{1},
			AAGUID: make([]byte, 16), Name: "key", CreatedAt: time.Now()}, 10); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errb := b4RunUsers(dir, "", "remove-passkeys", "bob")
	if code != 0 || !strings.Contains(out, "Removed 2 passkey(s) of bob") {
		t.Fatalf("%d %s %s", code, out, errb)
	}
	if n := passkeyCount(t, st, bobID); n != 0 {
		t.Fatalf("%d passkeys left", n)
	}
	if b4SessionAlive(st, token) {
		t.Fatal("session kept")
	}
	if code, _, _ := b4RunUsers(dir, "", "remove-passkeys"); code != 2 {
		t.Fatalf("missing name: exit %d", code)
	}
}

func TestUsersUnknownUserAndMissingDB(t *testing.T) {
	dir, _, _, _ := b4UsersDB(t)
	if code, _, errb := b4RunUsers(dir, "", "reset-2fa", "nobody"); code != 1 || !strings.HasPrefix(errb, "users: no user named") {
		t.Fatalf("%d %s", code, errb)
	}
	empty := t.TempDir()
	if code, _, errb := b4RunUsers(empty, "", "list"); code != 1 || !strings.Contains(errb, "no database") {
		t.Fatalf("%d %s", code, errb)
	}
	if _, err := os.Stat(filepath.Join(empty, "boxship.db")); !os.IsNotExist(err) {
		t.Fatal("a database was created")
	}
}

func TestUsersRefusesWrongOwner(t *testing.T) {
	dir, _, _, _ := b4UsersDB(t)
	fi, err := os.Stat(filepath.Join(dir, "boxship.db"))
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, ok := fileOwner(fi)
	if !ok {
		t.Skip("file owner not available on this platform")
	}
	old := usersGeteuid
	t.Cleanup(func() { usersGeteuid = old })
	usersGeteuid = func() int { return uid + 1 } // e.g. root while the file belongs to PUID
	code, _, errb := b4RunUsers(dir, "", "make-admin", "bob")
	want := "docker exec -u " + strconv.Itoa(uid) + ":" + strconv.Itoa(gid) + " boxship boxship users make-admin bob"
	if code != 1 || !strings.Contains(errb, want) {
		t.Fatalf("%d %s", code, errb)
	}
}

func passkeyCount(t *testing.T, st *store.Store, userID int64) int {
	t.Helper()
	keys, err := st.ListPasskeys(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}
