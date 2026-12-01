package auth

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// rfcSecret is the SHA-1 seed of the RFC 6238 Appendix B test vectors.
var rfcSecret = []byte("12345678901234567890")

func TestTOTPRFC6238Vectors(t *testing.T) {
	// RFC 6238 Appendix B (SHA-1, 8 digits), truncated to the last 6 digits:
	// the 6-digit code is the same binary value modulo 10^6.
	for _, c := range []struct {
		unix int64
		want string
	}{
		{59, "287082"},          // 94287082
		{1111111109, "081804"},  // 07081804
		{1111111111, "050471"},  // 14050471
		{1234567890, "005924"},  // 89005924
		{2000000000, "279037"},  // 69279037
		{20000000000, "353130"}, // 65353130
	} {
		now := time.Unix(c.unix, 0)
		if got := TOTPCode(rfcSecret, now); got != c.want {
			t.Errorf("t=%d: code %s, want %s", c.unix, got, c.want)
		}
		step, ok := VerifyTOTP(rfcSecret, c.want, now, 0)
		if !ok || step != c.unix/30 {
			t.Errorf("t=%d: verify = %d %v", c.unix, step, ok)
		}
	}
}

func TestVerifyTOTPSkew(t *testing.T) {
	now := time.Unix(1111111111, 0)
	cur := now.Unix() / 30
	for _, c := range []struct {
		offset int64
		ok     bool
	}{{-2, false}, {-1, true}, {0, true}, {1, true}, {2, false}} {
		code := hotp(rfcSecret, cur+c.offset)
		step, ok := VerifyTOTP(rfcSecret, code, now, 0)
		if ok != c.ok || (ok && step != cur+c.offset) {
			t.Errorf("offset %d: step %d ok %v", c.offset, step, ok)
		}
	}
}

func TestVerifyTOTPReplayGuard(t *testing.T) {
	now := time.Unix(1111111111, 0)
	code := TOTPCode(rfcSecret, now)
	step, ok := VerifyTOTP(rfcSecret, code, now, 0)
	if !ok {
		t.Fatal("first use refused")
	}
	if _, ok := VerifyTOTP(rfcSecret, code, now, step); ok {
		t.Fatal("same step accepted twice")
	}
	// The next step's code is still accepted after this one was used.
	if _, ok := VerifyTOTP(rfcSecret, hotp(rfcSecret, step+1), now, step); !ok {
		t.Fatal("next step refused")
	}
}

func TestVerifyTOTPRejectsBadInput(t *testing.T) {
	now := time.Unix(1111111111, 0)
	for _, code := range []string{"", "12345", "1234567", "abcdef", " 50471"} {
		if _, ok := VerifyTOTP(rfcSecret, code, now, 0); ok {
			t.Errorf("%q accepted", code)
		}
	}
	other := []byte("another secret 12345")
	if _, ok := VerifyTOTP(other, TOTPCode(rfcSecret, now), now, 0); ok {
		t.Error("code of another secret accepted")
	}
}

func TestNewTOTPSecret(t *testing.T) {
	a, err := NewTOTPSecret()
	if err != nil || len(a) != 20 {
		t.Fatalf("%d %v", len(a), err)
	}
	b, _ := NewTOTPSecret()
	if bytes.Equal(a, b) {
		t.Fatal("secrets repeat")
	}
}

func TestTOTPURI(t *testing.T) {
	got := TOTPURI(rfcSecret, "ali.b@x", TOTPIssuer)
	want := "otpauth://totp/BoxShip:ali.b%40x?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=BoxShip&algorithm=SHA1&digits=6&period=30"
	if got != want {
		t.Fatalf("uri\n got %s\nwant %s", got, want)
	}
}

func TestQRDataURL(t *testing.T) {
	u, err := QRDataURL(TOTPURI(rfcSecret, "admin", TOTPIssuer))
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(u, prefix) {
		t.Fatalf("prefix %.40s", u)
	}
	png, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(u, prefix))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("not a PNG")
	}
	if len(png) < 200 || len(png) > 64<<10 {
		t.Fatalf("PNG size %d", len(png))
	}
}
