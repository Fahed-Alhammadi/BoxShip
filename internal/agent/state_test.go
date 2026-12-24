package agent

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKeyCreatedOnce0600(t *testing.T) {
	dir := t.TempDir()
	k1, err := loadOrCreateKeyFile(filepath.Join(dir, KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	k2, err := loadOrCreateKeyFile(filepath.Join(dir, KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if !k1.Equal(k2) {
		t.Fatal("key changed on second load")
	}
	b, _ := os.ReadFile(filepath.Join(dir, KeyFile))
	if !bytes.HasPrefix(b, []byte("-----BEGIN PRIVATE KEY-----")) {
		t.Fatalf("not PKCS#8 PEM: %q", b[:30])
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("leftover files: %v", ents)
	}
}

func TestKeyFileWithWrongModeRefused(t *testing.T) {
	dir := t.TempDir()
	if _, err := loadOrCreateKeyFile(filepath.Join(dir, KeyFile)); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, KeyFile)
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateKeyFile(filepath.Join(dir, KeyFile)); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("err %v", err)
	}
	_ = os.WriteFile(p, []byte("garbage"), 0o600)
	if _, err := loadOrCreateKeyFile(filepath.Join(dir, KeyFile)); err == nil {
		t.Fatal("garbage key accepted")
	}
}

func TestStateRoundTrip0600(t *testing.T) {
	dir := t.TempDir()
	if st, err := LoadState(dir); st != nil || err != nil {
		t.Fatalf("fresh: %v %v", st, err)
	}
	want := State{HostID: "abcdefghijkl", TokenHash: TokenHash(testToken), PublicKey: []byte{1, 2}, EnrolledAt: time.Unix(1700000000, 0).UTC()}
	if err := SaveState(dir, want); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(filepath.Join(dir, StateFile))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	got, err := LoadState(dir)
	if err != nil || got.HostID != want.HostID || !bytes.Equal(got.TokenHash, want.TokenHash) || !got.EnrolledAt.Equal(want.EnrolledAt) {
		t.Fatalf("%+v %v", got, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, StateFile))
	if bytes.Contains(b, []byte(testToken)) {
		t.Fatal("token stored in clear")
	}
}

func TestEnrolDecision(t *testing.T) {
	other := "bsj_" + strings.Repeat("Z", 43)
	enrolled := &State{HostID: "h", TokenHash: TokenHash(testToken)}
	cases := []struct {
		name  string
		token string
		st    *State
		want  Decision
		err   error
	}{
		{"fresh", testToken, nil, Enrol, nil},
		{"same token", testToken, enrolled, UseKey, nil},
		{"new token re-pairs", other, enrolled, Enrol, nil},
		{"no token with state", "", enrolled, UseKey, nil},
		{"no token no state", "", nil, 0, ErrNotEnrolled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Decide(tc.token, tc.st)
			if !errors.Is(err, tc.err) || (err == nil && d != tc.want) {
				t.Fatalf("got %v %v", d, err)
			}
		})
	}
	if !strings.Contains(ErrNotEnrolled.Error(), "set BOXSHIP_JOIN_TOKEN") {
		t.Fatal(ErrNotEnrolled)
	}
}

// A new token uses a new (pending) key; the enrolled key stays until the
// server accepted the new one.
func TestCredentialsKeepOldKeyUntilEnrolled(t *testing.T) {
	dir := t.TempDir()
	c1, err := loadCredentials(dir, testToken, nil)
	if err != nil || c1.joinToken != testToken {
		t.Fatalf("%+v %v", c1, err)
	}
	st, err := commitEnrolment(dir, c1, "host1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	k, err := loadCredentials(dir, testToken, st)
	if err != nil || k.joinToken != "" || !k.key.Equal(c1.key) {
		t.Fatalf("key auth after enrolment: %+v %v", k, err)
	}
	other := "bsj_" + strings.Repeat("Q", 43)
	c2, err := loadCredentials(dir, other, st)
	if err != nil || c2.joinToken != other || c2.key.Equal(c1.key) {
		t.Fatalf("re-pair: %+v %v", c2, err)
	}
	// Retrying (the token was refused) reuses the same pending key, and the
	// enrolled key is untouched.
	c3, _ := loadCredentials(dir, other, st)
	if !c3.key.Equal(c2.key) {
		t.Fatal("pending key changed between retries")
	}
	if cur, _ := loadOrCreateKeyFile(filepath.Join(dir, KeyFile)); !cur.Equal(c1.key) {
		t.Fatal("enrolled key replaced before the server accepted the new one")
	}
	st2, err := commitEnrolment(dir, c2, "host1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if cur, _ := loadOrCreateKeyFile(filepath.Join(dir, KeyFile)); !cur.Equal(c2.key) || !bytes.Equal(st2.PublicKey, c2.key.Public().(ed25519.PublicKey)) {
		t.Fatal("new key not promoted")
	}
}

func TestPendingKeyPromotedAfterCrash(t *testing.T) {
	dir := t.TempDir()
	c, _ := loadCredentials(dir, testToken, nil)
	// Crash after saving the state, before renaming the pending key.
	st := State{HostID: "h", TokenHash: TokenHash(testToken), PublicKey: c.key.Public().(ed25519.PublicKey)}
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	got, err := loadCredentials(dir, "", &st)
	if err != nil || !got.key.Equal(c.key) || got.joinToken != "" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, pendingKeyFile)); !os.IsNotExist(err) {
		t.Fatal("pending key not promoted")
	}
}

func TestCredentialsMissingKeyIsClearError(t *testing.T) {
	dir := t.TempDir()
	st := &State{HostID: "h", TokenHash: TokenHash(testToken), PublicKey: make([]byte, 32)}
	_, err := loadCredentials(dir, "", st)
	if err == nil || !strings.Contains(err.Error(), "Re-pair") {
		t.Fatalf("err %v", err)
	}
}
