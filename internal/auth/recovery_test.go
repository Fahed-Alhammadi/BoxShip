package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// testMAC is a keyed MAC for tests (secret.Box in the server).
type testMAC []byte

func (k testMAC) MAC(data []byte) []byte {
	m := hmac.New(sha256.New, k)
	m.Write(data)
	return m.Sum(nil)
}

var macA, macB = testMAC("key a"), testMAC("key b")

func TestNewRecoveryCodes(t *testing.T) {
	display, hashes, err := NewRecoveryCodes(macA, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(display) != RecoveryCodeCount || len(hashes) != RecoveryCodeCount {
		t.Fatalf("%d codes, %d hashes", len(display), len(hashes))
	}
	seen := map[string]bool{}
	for i, c := range display {
		if !validate.RecoveryCode(c) || len(c) != 12 || c[4] != '-' || c[9] != '-' {
			t.Errorf("code %q has the wrong form", c)
		}
		if seen[c] {
			t.Errorf("duplicate %q", c)
		}
		seen[c] = true
		if !bytes.Equal(hashes[i], HashRecoveryCode(macA, 7, c)) {
			t.Errorf("hash %d does not match its code", i)
		}
		if bytes.Contains(hashes[i], []byte(c)) {
			t.Errorf("hash contains the code")
		}
	}
}

func TestHashRecoveryCodeNormalises(t *testing.T) {
	want := HashRecoveryCode(macA, 1, "abcd-efgh-ij")
	for _, in := range []string{"abcdefghij", "ABCD-EFGH-IJ", "AbCdEfGhIj", "abcd-efghij"} {
		if !bytes.Equal(HashRecoveryCode(macA, 1, in), want) {
			t.Errorf("%q hashes differently", in)
		}
	}
	if bytes.Equal(HashRecoveryCode(macA, 1, "abcd-efgh-ik"), want) {
		t.Error("different codes share a hash")
	}
}

// The stored hash is MAC("recovery:" + userID + ":" + code) under the
// server's key: a database copied without the key cannot be brute-forced
// offline, and one user's hash is no use for another user.
func TestHashRecoveryCodeKeyedAndBoundToUser(t *testing.T) {
	h := HashRecoveryCode(macA, 1, "abcd-efgh-ij")
	if !bytes.Equal(h, macA.MAC([]byte("recovery:1:abcdefghij"))) {
		t.Fatal(`not MAC("recovery:1:abcdefghij")`)
	}
	if bytes.Equal(h, HashRecoveryCode(macA, 2, "abcd-efgh-ij")) {
		t.Error("same hash for another user")
	}
	if bytes.Equal(h, HashRecoveryCode(macB, 1, "abcd-efgh-ij")) {
		t.Error("same hash under another key")
	}
	if plain := sha256.Sum256([]byte("abcdefghij")); bytes.Equal(h, plain[:]) {
		t.Error("unkeyed SHA-256")
	}
}

func TestPendingLifecycle(t *testing.T) {
	now := time.Unix(1000, 0)
	p := &Pending{Now: func() time.Time { return now }}
	ch, err := p.Create(7, []byte("fp"))
	if err != nil || len(ch) < 40 {
		t.Fatalf("%q %v", ch, err)
	}
	if id, fp, ok := p.Attempt(ch); !ok || id != 7 || string(fp) != "fp" {
		t.Fatalf("attempt %d %v", id, ok)
	}
	p.Done(ch)
	if _, _, ok := p.Attempt(ch); ok {
		t.Fatal("challenge usable after Done")
	}
	for _, bad := range []string{"", "nope", string(make([]byte, 200))} {
		if _, _, ok := p.Attempt(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPendingExpires(t *testing.T) {
	now := time.Unix(1000, 0)
	p := &Pending{Now: func() time.Time { return now }}
	ch, _ := p.Create(1, nil)
	now = now.Add(PendingTTL - time.Second)
	if _, _, ok := p.Attempt(ch); !ok {
		t.Fatal("expired early")
	}
	now = now.Add(time.Second)
	if _, _, ok := p.Attempt(ch); ok {
		t.Fatal("usable after expiry")
	}
	if p.Len() != 0 {
		t.Fatal("expired entry kept")
	}
}

func TestPendingAttemptLimit(t *testing.T) {
	p := &Pending{}
	ch, _ := p.Create(1, nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount := 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, ok := p.Attempt(ch); ok {
				mu.Lock()
				okCount++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if okCount != PendingMaxAttempts {
		t.Fatalf("%d attempts allowed, want %d", okCount, PendingMaxAttempts)
	}
	if _, _, ok := p.Attempt(ch); ok || p.Len() != 0 {
		t.Fatal("challenge kept after its attempts ran out")
	}
}

func TestPendingSizeCap(t *testing.T) {
	now := time.Unix(1000, 0)
	p := &Pending{Now: func() time.Time { return now }}
	for i := range PendingMaxEntries {
		if _, err := p.Create(int64(i), nil); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}
	if _, err := p.Create(1, nil); err != ErrPendingFull {
		t.Fatalf("over the cap: %v", err)
	}
	// Expired entries make room again.
	now = now.Add(PendingTTL)
	if _, err := p.Create(1, nil); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if p.Len() != 1 {
		t.Fatalf("len %d", p.Len())
	}
}

func TestPendingPerUserCapEvictsOwnOldest(t *testing.T) {
	now := time.Unix(1000, 0)
	p := &Pending{Now: func() time.Time { return now }}
	other, err := p.Create(2, nil)
	if err != nil {
		t.Fatal(err)
	}
	var mine []string
	for range PendingMaxEntries {
		ch, err := p.Create(1, nil)
		if err != nil {
			t.Fatalf("user 1 refused: %v", err)
		}
		mine = append(mine, ch)
	}
	if p.Len() != PendingMaxPerUser+1 {
		t.Fatalf("len %d", p.Len())
	}
	// The newest of user 1 survive, the oldest were dropped.
	if _, _, ok := p.Attempt(mine[0]); ok {
		t.Fatal("oldest kept")
	}
	if _, _, ok := p.Attempt(mine[len(mine)-1]); !ok {
		t.Fatal("newest dropped")
	}
	// Another user's sign-in is untouched and new ones still start.
	if _, _, ok := p.Attempt(other); !ok {
		t.Fatal("other user's challenge evicted")
	}
	if _, err := p.Create(3, nil); err != nil {
		t.Fatalf("third user: %v", err)
	}
}
