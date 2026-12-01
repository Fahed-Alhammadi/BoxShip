package auth

import (
	"os"
	"testing"
)

// dummyAtStart is dummyComputed after package initialisation, before any test
// runs: commands such as healthcheck and version, which import auth but never
// verify a password, must not pay for an argon2 hash.
var dummyAtStart int32

func TestMain(m *testing.M) {
	dummyAtStart = dummyComputed.Load()
	os.Exit(m.Run())
}

func TestDummyHashIsLazy(t *testing.T) {
	if dummyAtStart != 0 {
		t.Fatalf("dummy hash computed %d times at package init, want 0", dummyAtStart)
	}
	VerifyDummy("x")
	if n := dummyComputed.Load(); n != 1 {
		t.Fatalf("after VerifyDummy: computed %d times, want 1", n)
	}
	VerifyDummy("y")
	WarmUp()
	if n := dummyComputed.Load(); n != 1 {
		t.Fatalf("after more calls: computed %d times, want 1", n)
	}
}
