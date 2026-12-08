package server

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// TestDialledHostRefusal: with a public address in Settings → Email, an agent
// must have dialled that host name (any port, any case) or an IP address;
// any other name is refused, so a relay through a name an attacker controls
// fails. Without a public address every name passes (as before).
func TestDialledHostRefusal(t *testing.T) {
	newSrv := func(t *testing.T, publicURL string) *server {
		t.Helper()
		st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		if publicURL != "" {
			if err := st.PutSettings(context.Background(), map[string]string{"email.publicUrl": `"` + publicURL + `"`}); err != nil {
				t.Fatal(err)
			}
		}
		s, _ := newServer(Deps{Store: st, Sessions: &auth.Sessions{Store: st}, Limiter: &auth.LoginLimiter{},
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		return s
	}
	ctx := context.Background()

	open := newSrv(t, "")
	for _, d := range []string{"evil.example.net", "boxship.example.com:443", "10.0.0.5:8080"} {
		if msg := open.dialledHostRefusal(ctx, d); msg != "" {
			t.Fatalf("no public address, %q refused: %s", d, msg)
		}
	}

	s := newSrv(t, "https://BoxShip.example.com")
	for _, d := range []string{"boxship.example.com", "boxship.example.com:443", "BOXSHIP.example.com.:8443",
		"10.0.0.5:8080", "[2001:db8::1]:8080", "192.168.1.20"} {
		if msg := s.dialledHostRefusal(ctx, d); msg != "" {
			t.Errorf("%q refused: %s", d, msg)
		}
	}
	for _, d := range []string{"evil.example.net", "evil.example.net:443", "boxship.example.com.evil.net",
		"sub.boxship.example.com", "localhost:8080"} {
		if msg := s.dialledHostRefusal(ctx, d); msg == "" {
			t.Errorf("%q accepted", d)
		}
	}
}
