package store

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func b4Hashes(n int, seed byte) [][]byte {
	var out [][]byte
	for i := range n {
		out = append(out, bytes.Repeat([]byte{seed, byte(i)}, 16))
	}
	return out
}

func TestTOTPSetupEnableDisable(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)

	if p, err := s.TOTPPending(ctx, u.ID); err != nil || p != nil {
		t.Fatalf("pending %v %v", p, err)
	}
	if err := s.SetTOTPPending(ctx, u.ID, []byte("sealed-1")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTOTPPending(ctx, u.ID, []byte("sealed-2")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.UserByID(ctx, u.ID); got.TwoFactorEnabled {
		t.Fatal("pending secret turned 2FA on")
	}
	// A stale pending value (replaced by a second setup) cannot be enabled.
	if err := s.EnableTOTP(ctx, u.ID, []byte("sealed-1"), 5, b4Hashes(10, 1)); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale enable: %v", err)
	}
	if err := s.EnableTOTP(ctx, u.ID, []byte("sealed-2"), 5, b4Hashes(10, 1)); err != nil {
		t.Fatal(err)
	}
	sealed, step, err := s.TOTPSecret(ctx, u.ID)
	if err != nil || string(sealed) != "sealed-2" || step != 5 {
		t.Fatalf("secret %q step %d err %v", sealed, step, err)
	}
	if p, _ := s.TOTPPending(ctx, u.ID); p != nil {
		t.Fatal("pending kept after enable")
	}
	if got, _ := s.UserByID(ctx, u.ID); !got.TwoFactorEnabled {
		t.Fatal("2FA not on")
	}
	if n, _ := s.RecoveryCodesLeft(ctx, u.ID); n != 10 {
		t.Fatalf("codes %d", n)
	}
	// Enabling again needs a new setup.
	if err := s.EnableTOTP(ctx, u.ID, []byte("sealed-2"), 6, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("second enable: %v", err)
	}

	b3AddSession(t, s, u.ID, 9)
	if err := s.DisableTOTP(ctx, u.ID, false); err != nil {
		t.Fatal(err)
	}
	if !b3HasSession(t, s, 9) {
		t.Fatal("endSessions false ended the session")
	}
	sealed, step, _ = s.TOTPSecret(ctx, u.ID)
	if sealed != nil || step != 0 {
		t.Fatalf("after disable: %q %d", sealed, step)
	}
	if n, _ := s.RecoveryCodesLeft(ctx, u.ID); n != 0 {
		t.Fatalf("codes left after disable: %d", n)
	}
	if got, _ := s.UserByID(ctx, u.ID); got.TwoFactorEnabled {
		t.Fatal("still on")
	}
	for name, err := range map[string]error{
		"disable": s.DisableTOTP(ctx, 999, false),
		"pending": s.SetTOTPPending(ctx, 999, []byte("x")),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s unknown user: %v", name, err)
		}
	}
	if _, _, err := s.TOTPSecret(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("secret unknown user: %v", err)
	}
}

func TestAdvanceTOTPStepIsReplaySafe(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	// No secret: nothing to advance.
	if ok, err := s.AdvanceTOTPStep(ctx, u.ID, 10); ok || err != nil {
		t.Fatalf("without secret: %v %v", ok, err)
	}
	_ = s.SetTOTPPending(ctx, u.ID, []byte("p"))
	if err := s.EnableTOTP(ctx, u.ID, []byte("p"), 10, nil); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.AdvanceTOTPStep(ctx, u.ID, 10); ok {
		t.Fatal("step used at enable accepted again")
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := s.AdvanceTOTPStep(ctx, u.ID, 11)
			if err != nil {
				t.Error(err)
			}
			if ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d concurrent uses of one step succeeded", wins.Load())
	}
	if ok, _ := s.AdvanceTOTPStep(ctx, u.ID, 9); ok {
		t.Fatal("older step accepted")
	}
}

func TestRecoveryCodesSingleUse(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u := mustUser(t, s, "u", false)
	other := mustUser(t, s, "v", false)
	_ = s.SetTOTPPending(ctx, u.ID, []byte("p"))
	codes := b4Hashes(10, 7)
	if err := s.EnableTOTP(ctx, u.ID, []byte("p"), 1, codes); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UseRecoveryCode(ctx, other.ID, codes[0]); ok {
		t.Fatal("another user's code accepted")
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := s.UseRecoveryCode(ctx, u.ID, codes[0]); ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("code used %d times", wins.Load())
	}
	if n, _ := s.RecoveryCodesLeft(ctx, u.ID); n != 9 {
		t.Fatalf("left %d", n)
	}
	// Regenerating voids the old set.
	fresh := b4Hashes(10, 8)
	if err := s.ReplaceRecoveryCodes(ctx, u.ID, fresh); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UseRecoveryCode(ctx, u.ID, codes[1]); ok {
		t.Fatal("old code still works")
	}
	if ok, _ := s.UseRecoveryCode(ctx, u.ID, fresh[1]); !ok {
		t.Fatal("new code refused")
	}
	if n, _ := s.RecoveryCodesLeft(ctx, u.ID); n != 9 {
		t.Fatalf("left %d", n)
	}
}
