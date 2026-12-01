package tunnel

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCheckCompat(t *testing.T) {
	cases := []struct {
		server, agent string
		proto         int
		warn, err     bool
		contains      string
	}{
		{"0.3.0", "0.3.0", Protocol, false, false, ""},
		{"0.3.0", "v0.3.0", Protocol, false, false, ""},
		{"0.3.0", "0.3.1", Protocol, true, false, "newer"},
		{"0.3.1", "0.3.0", Protocol, true, false, "older"},
		{"0.3.0", "0.4.0", Protocol, true, false, "newer"},
		{"0.9.0", "0.1.0", Protocol, true, false, "older"},
		{"1.2.0", "1.0.0", Protocol, true, false, "older"},
		{"1.0.0", "2.0.0", Protocol, false, true, "major"},
		{"1.0.0", "0.9.0", Protocol, true, false, "update the agent"},
		{"1.2.3", "0.5.0", Protocol, true, false, "Settings → BoxShip updates"},
		{"1.0.0", "0.5.0", Protocol + 1, false, true, "protocol"},
		{"0.9.0", "1.0.0", Protocol, false, true, "major"},
		{"2.0.0", "1.0.0", Protocol, false, true, "major"},
		{"2.0.0", "0.9.0", Protocol, false, true, "major"},
		{"1.0.0-rc.1", "0.9.0", Protocol, true, false, "update the agent"},
		{"0.3.0", "0.3.0", Protocol + 1, false, true, "protocol"},
		{"0.3.0", "dev", Protocol, true, false, "development"},
		{"dev", "1.0.0", Protocol, true, false, "development"},
		{"dev", "dev", Protocol, false, false, ""},
		{"0.3.0", "0.3.0-rc.1", Protocol, true, false, ""},
		{"dev", "dev", Protocol + 1, false, true, "protocol"},
	}
	for _, c := range cases {
		w, err := CheckCompat(c.server, c.agent, c.proto)
		if (err != nil) != c.err {
			t.Errorf("%s/%s/%d: err %v", c.server, c.agent, c.proto, err)
			continue
		}
		if err != nil && !errors.Is(err, ErrIncompatible) {
			t.Errorf("%s/%s: error not ErrIncompatible: %v", c.server, c.agent, err)
		}
		if (w != "") != c.warn {
			t.Errorf("%s/%s/%d: warning %q", c.server, c.agent, c.proto, w)
		}
		msg := w
		if err != nil {
			msg = err.Error()
		}
		if !strings.Contains(msg, c.contains) {
			t.Errorf("%s/%s: %q does not mention %q", c.server, c.agent, msg, c.contains)
		}
	}
}

func TestSignedPayloadBindsAllFields(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)
	nonce := bytes.Repeat([]byte{1}, 32)
	nonce2 := bytes.Repeat([]byte{2}, 32)
	sig := ed25519.Sign(priv, SignedPayload(nonce, pub, "boxship.example.com"))
	if !ed25519.Verify(pub, SignedPayload(nonce, pub, "boxship.example.com"), sig) {
		t.Fatal("valid signature rejected")
	}
	for name, p := range map[string][]byte{
		"nonce": SignedPayload(nonce2, pub, "boxship.example.com"),
		"key":   SignedPayload(nonce, pub2, "boxship.example.com"),
		"host":  SignedPayload(nonce, pub, "evil.example.com"),
	} {
		if ed25519.Verify(pub, p, sig) {
			t.Errorf("signature still valid with another %s", name)
		}
	}
	if !bytes.HasPrefix(SignedPayload(nonce, pub, "h"), []byte("boxship agent auth v1\x00")) {
		t.Error("payload lacks the domain prefix")
	}
}

func validHello() Hello {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	return Hello{
		Type: TypeHello, Protocol: Protocol, Version: "0.3.0", PublicKey: pub,
		Signature: make([]byte, ed25519.SignatureSize), DialedHost: "boxship.example.com",
		Hostname: "nas", SelfContainerID: strings.Repeat("a", 64),
	}
}

func TestHelloValidate(t *testing.T) {
	if err := validHello().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(*Hello){
		"type":      func(h *Hello) { h.Type = "welcome" },
		"version":   func(h *Hello) { h.Version = "latest" },
		"long ver":  func(h *Hello) { h.Version = "1.2.3-" + strings.Repeat("a", 60) },
		"key":       func(h *Hello) { h.PublicKey = h.PublicKey[:31] },
		"signature": func(h *Hello) { h.Signature = nil },
		"host":      func(h *Hello) { h.DialedHost = "" },
		"host2":     func(h *Hello) { h.DialedHost = "a b" },
		"token":     func(h *Hello) { h.JoinToken = "bsj_short" },
		"hostname":  func(h *Hello) { h.Hostname = "bad\nname" },
		"self":      func(h *Hello) { h.SelfContainerID = "abc" },
	}
	for name, mut := range bad {
		h := validHello()
		mut(&h)
		if err := h.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// FuzzHelloParse feeds arbitrary bytes through the server's hello parsing:
// it must never panic, and anything accepted must satisfy the field rules.
func FuzzHelloParse(f *testing.F) {
	good, _ := json.Marshal(validHello())
	f.Add(good)
	f.Add([]byte(`{"type":"hello","protocol":1}`))
	f.Add([]byte(`{"type":"hello","publicKey":"!!!"}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`{"type":"hello","version":"dev","publicKey":"` + strings.Repeat("A", 44) + `"}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var h Hello
		if json.Unmarshal(data, &h) != nil {
			return
		}
		if h.Validate() == nil {
			if len(h.PublicKey) != 32 || len(h.Signature) != 64 || h.DialedHost == "" {
				t.Fatalf("invalid hello accepted: %+v", h)
			}
		}
	})
}
