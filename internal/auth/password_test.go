package auth

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	enc, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected encoding %q", enc)
	}
	ok, err := VerifyPassword(enc, "correct horse battery")
	if err != nil || !ok {
		t.Fatalf("same password: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(enc, "wrong")
	if err != nil || ok {
		t.Fatalf("wrong password: ok=%v err=%v", ok, err)
	}
}

func TestHashesAreSalted(t *testing.T) {
	a, _ := HashPassword("correct horse battery")
	b, _ := HashPassword("correct horse battery")
	if a == b {
		t.Fatal("two hashes of the same password are identical")
	}
}

func TestVerifyMalformed(t *testing.T) {
	good, _ := HashPassword("correct horse battery")
	parts := strings.Split(good, "$")
	cases := map[string]string{
		"empty":       "",
		"wrong algo":  "$argon2i$v=19$m=65536,t=3,p=2$" + parts[4] + "$" + parts[5],
		"bad version": "$argon2id$v=18$m=65536,t=3,p=2$" + parts[4] + "$" + parts[5],
		"bad params":  "$argon2id$v=19$m=x,t=3,p=2$" + parts[4] + "$" + parts[5],
		"zero params": "$argon2id$v=19$m=65536,t=0,p=2$" + parts[4] + "$" + parts[5],
		"bad salt":    "$argon2id$v=19$m=65536,t=3,p=2$!!!$" + parts[5],
		"bad hash":    "$argon2id$v=19$m=65536,t=3,p=2$" + parts[4] + "$!!!",
		"missing":     "$argon2id$v=19$m=65536,t=3,p=2$" + parts[4],
		"plain":       "hunter2",
	}
	for name, enc := range cases {
		if ok, err := VerifyPassword(enc, "correct horse battery"); err == nil || ok {
			t.Errorf("%s: want error, got ok=%v err=%v", name, ok, err)
		}
	}
}

func TestVerifyDummyDoesNotPanic(t *testing.T) { VerifyDummy("anything") }
