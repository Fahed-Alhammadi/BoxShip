package auth

import (
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// RecoveryCodeCount is how many recovery codes a user gets at a time.
const RecoveryCodeCount = 10

// recoveryChars is the lowercase base32 alphabet (RFC 4648).
const recoveryChars = "abcdefghijklmnopqrstuvwxyz234567"

// newRecoveryCode returns 10 random base32 characters (50 bits).
func newRecoveryCode() (string, error) {
	var b [10]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate recovery code: %w", err)
	}
	var sb strings.Builder
	for _, c := range b {
		sb.WriteByte(recoveryChars[c&31]) // 256 is a multiple of 32: no bias
	}
	return sb.String(), nil
}

// MACer computes a keyed MAC (secret.Box).
type MACer interface {
	MAC(data []byte) []byte
}

// HashRecoveryCode is the stored form of userID's recovery code:
// MAC("recovery:" + userID + ":" + the normalised code (lowercase, no
// dashes)) under the server's secret key. Keyed, so a copied database
// alone cannot be searched offline for the 50-bit codes; bound to the
// user, so a hash is no use in another user's row. Codes carry 50 random
// bits and their use is rate limited, so a fast MAC is enough.
func HashRecoveryCode(m MACer, userID int64, code string) []byte {
	return m.MAC([]byte("recovery:" + strconv.FormatInt(userID, 10) + ":" + validate.NormalizeRecoveryCode(code)))
}

// NewRecoveryCodes returns RecoveryCodeCount distinct codes for userID for
// display ("abcd-efgh-ij") and their hashes (HashRecoveryCode), in the same
// order.
func NewRecoveryCodes(m MACer, userID int64) (display []string, hashes [][]byte, err error) {
	seen := make(map[string]bool, RecoveryCodeCount)
	for len(display) < RecoveryCodeCount {
		c, err := newRecoveryCode()
		if err != nil {
			return nil, nil, err
		}
		if seen[c] {
			continue
		}
		seen[c] = true
		display = append(display, c[:4]+"-"+c[4:8]+"-"+c[8:])
		hashes = append(hashes, HashRecoveryCode(m, userID, c))
	}
	return display, hashes, nil
}
