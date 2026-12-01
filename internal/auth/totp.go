package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 TOTP uses HMAC-SHA1; it is what authenticator apps support.
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"

	"rsc.io/qr"
)

// TOTP parameters (RFC 6238 defaults, what every authenticator app supports).
const (
	totpSecretBytes = 20 // 160 bits, the HMAC-SHA1 block recommendation of RFC 4226
	totpDigits      = 6
	totpPeriod      = 30 // seconds
	totpSkew        = 1  // steps accepted on either side of the current one
	// TOTPIssuer names the account in authenticator apps.
	TOTPIssuer = "BoxShip"
)

// base32NoPad is the encoding authenticator apps expect for the secret.
var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a new random 20-byte TOTP secret.
func NewTOTPSecret() ([]byte, error) {
	b := make([]byte, totpSecretBytes)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("generate totp secret: %w", err)
	}
	return b, nil
}

// TOTPSecretText is the secret as authenticator apps take it when typed in:
// unpadded base32.
func TOTPSecretText(secret []byte) string { return base32NoPad.EncodeToString(secret) }

// uriEscape escapes s for an otpauth URI (spaces as %20, not "+").
func uriEscape(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

// TOTPURI is the otpauth:// URI an authenticator app reads from the QR code:
// otpauth://totp/<issuer>:<account>?secret=…&issuer=<issuer>&algorithm=SHA1&digits=6&period=30
func TOTPURI(secret []byte, account, issuer string) string {
	return "otpauth://totp/" + uriEscape(issuer) + ":" + uriEscape(account) +
		"?secret=" + TOTPSecretText(secret) +
		"&issuer=" + uriEscape(issuer) +
		"&algorithm=SHA1&digits=6&period=30"
}

// totpStep is the RFC 6238 time step for t.
func totpStep(t time.Time) int64 { return t.Unix() / totpPeriod }

// hotp is RFC 4226 HOTP with HMAC-SHA1 and dynamic truncation, as a
// zero-padded decimal string of totpDigits digits.
func hotp(secret []byte, counter int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter))
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, bin%1_000_000)
}

// TOTPCode is the code for secret at time t (tests and tools).
func TOTPCode(secret []byte, t time.Time) string { return hotp(secret, totpStep(t)) }

// VerifyTOTP checks a 6-digit code against secret at now, accepting one step
// of clock drift either way. Only steps after lastStep are accepted (replay
// guard: the caller stores the returned step, see store.AdvanceTOTPStep).
// Every candidate is compared in constant time.
func VerifyTOTP(secret []byte, code string, now time.Time, lastStep int64) (step int64, ok bool) {
	if len(code) != totpDigits {
		return 0, false
	}
	cur := totpStep(now)
	for s := cur - totpSkew; s <= cur+totpSkew; s++ {
		match := subtle.ConstantTimeCompare([]byte(hotp(secret, s)), []byte(code)) == 1
		if match && s > lastStep && !ok {
			step, ok = s, true
		}
	}
	return step, ok
}

// QRDataURL renders uri as a QR code PNG (error correction level M) and
// returns it as a data: URL for an <img>.
func QRDataURL(uri string) (string, error) {
	c, err := qr.Encode(uri, qr.M)
	if err != nil {
		return "", fmt.Errorf("encode qr: %w", err)
	}
	c.Scale = 6
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(c.PNG()), nil
}
