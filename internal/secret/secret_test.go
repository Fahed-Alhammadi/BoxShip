package secret

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBoxRoundTripAndAAD(t *testing.T) {
	b, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("JBSWY3DPEHPK3PXP")
	sealed := b.Seal(plain, []byte("totp:1"))
	if bytes.Contains(sealed, plain) {
		t.Fatal("sealed value contains the plaintext")
	}
	if sealed[0] != 0x01 {
		t.Fatalf("version byte %x", sealed[0])
	}
	got, err := b.Open(sealed, []byte("totp:1"))
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if _, err := b.Open(sealed, []byte("totp:2")); !errors.Is(err, ErrOpen) {
		t.Fatalf("other context opened: %v", err)
	}
	if bytes.Equal(b.Seal(plain, nil), b.Seal(plain, nil)) {
		t.Fatal("two seals are identical (nonce reuse)")
	}
	other, _ := New(bytes.Repeat([]byte{7}, 32))
	if _, err := other.Open(sealed, []byte("totp:1")); !errors.Is(err, ErrOpen) {
		t.Fatalf("other key opened: %v", err)
	}
}

func TestLoadCreatesKey0600(t *testing.T) {
	dir := t.TempDir()
	b1, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 || fi.Size() != 32 {
		t.Fatalf("mode %v size %d", fi.Mode(), fi.Size())
	}
	// A second Load reads the same key.
	b2, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := b2.Open(b1.Seal([]byte("x"), nil), nil)
	if err != nil || string(got) != "x" {
		t.Fatalf("reload: %q %v", got, err)
	}
}

func TestLoadRefusesBadKeyFileModeAndSize(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{"group readable", bytes.Repeat([]byte{1}, 32), 0o640},
		{"world readable", bytes.Repeat([]byte{1}, 32), 0o604},
		{"too short", bytes.Repeat([]byte{1}, 16), 0o600},
		{"too long", bytes.Repeat([]byte{1}, 33), 0o600},
		{"empty", nil, 0o600},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, KeyFile)
			if err := os.WriteFile(p, c.data, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, c.mode); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(dir); err == nil {
				t.Fatal("bad key file accepted")
			}
		})
	}
}

func TestOpenTampered(t *testing.T) {
	b, _ := New(bytes.Repeat([]byte{3}, 32))
	sealed := b.Seal([]byte("secret value"), []byte("ctx"))
	for i := range sealed {
		mod := bytes.Clone(sealed)
		mod[i] ^= 0x80
		if _, err := b.Open(mod, []byte("ctx")); !errors.Is(err, ErrOpen) {
			t.Fatalf("byte %d flipped: %v", i, err)
		}
	}
	for _, short := range [][]byte{nil, {1}, sealed[:20]} {
		if _, err := b.Open(short, []byte("ctx")); !errors.Is(err, ErrOpen) {
			t.Fatalf("short %d accepted", len(short))
		}
	}
}

func TestMAC(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	b, _ := New(key)
	same, _ := New(key)
	other, _ := New(bytes.Repeat([]byte{8}, 32))
	m := b.MAC([]byte("recovery:1:abcdefghij"))
	if len(m) != 32 {
		t.Fatalf("length %d", len(m))
	}
	if !bytes.Equal(m, same.MAC([]byte("recovery:1:abcdefghij"))) {
		t.Fatal("not deterministic for one key")
	}
	if bytes.Equal(m, b.MAC([]byte("recovery:2:abcdefghij"))) {
		t.Fatal("different input, same MAC")
	}
	if bytes.Equal(m, other.MAC([]byte("recovery:1:abcdefghij"))) {
		t.Fatal("different key, same MAC")
	}
	// The MAC key is derived, not the sealing key itself: an HMAC under the
	// raw key does not match.
	raw := hmac.New(sha256.New, key)
	raw.Write([]byte("recovery:1:abcdefghij"))
	if bytes.Equal(m, raw.Sum(nil)) {
		t.Fatal("MAC uses the raw sealing key")
	}
}
