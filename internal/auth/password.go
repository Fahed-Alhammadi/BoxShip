// Package auth implements password hashing, sessions, login rate limiting and admin bootstrap.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/crypto/argon2"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// MinPasswordLength is the shortest password accepted for new accounts.
const MinPasswordLength = validate.MinPasswordLength

const (
	argonMemory  = 64 * 1024 // KiB
	argonTime    = 3
	argonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16

	// Upper bounds applied when parsing stored hashes, so a corrupted row cannot
	// make verification allocate unbounded memory or time.
	maxArgonMemory  = 1024 * 1024 // KiB
	maxArgonTime    = 20
	maxArgonThreads = 16
)

var b64 = base64.RawStdEncoding

// HashPassword hashes pw with argon2id and returns a PHC-format string.
func HashPassword(pw string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword reports whether pw matches the encoded hash. A malformed
// encoded hash is an error, not a mismatch.
func VerifyPassword(encoded, pw string) (bool, error) {
	parts := strings.Split(encoded, "$")
	// "", "argon2id", "v=19", "m=..,t=..,p=..", salt, hash
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false, errors.New("malformed password hash")
	}
	var version int
	if n, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || n != 1 || version != argon2.Version {
		return false, errors.New("malformed password hash: unsupported version")
	}
	var m, t uint32
	var p uint8
	if n, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || n != 3 {
		return false, errors.New("malformed password hash: bad parameters")
	}
	if m == 0 || t == 0 || p == 0 || m > maxArgonMemory || t > maxArgonTime || p > maxArgonThreads {
		return false, errors.New("malformed password hash: parameters out of range")
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return false, errors.New("malformed password hash: bad salt")
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false, errors.New("malformed password hash: bad hash")
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyComputed counts dummy hash computations (tests check it stays lazy).
var dummyComputed atomic.Int32

// dummyHash is computed on first use, so commands that never verify a
// password (healthcheck, version) don't pay for an argon2 hash.
var dummyHash = sync.OnceValue(func() string {
	dummyComputed.Add(1)
	h, err := HashPassword("boxship-dummy-password")
	if err != nil {
		panic(err)
	}
	return h
})

// VerifyDummy spends the same work as a real verification, so a login for an
// unknown user takes about as long as one for a known user.
func VerifyDummy(pw string) {
	_, _ = VerifyPassword(dummyHash(), pw)
}

// WarmUp computes the dummy hash now, so the first login for an unknown user
// is not slower than later ones. The server calls it at startup.
func WarmUp() { dummyHash() }
