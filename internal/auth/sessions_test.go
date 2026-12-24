package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

type sessEnv struct {
	st   *store.Store
	s    *Sessions
	now  *time.Time
	user store.User
}

func newSessEnv(t *testing.T) *sessEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	u, err := st.CreateUser(context.Background(), "alice", "hash", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	e := &sessEnv{st: st, now: &now, user: u}
	e.s = &Sessions{Store: st, TTL: func() time.Duration { return 7 * 24 * time.Hour }, Now: func() time.Time { return *e.now }}
	return e
}

func TestSessionCreateValidateRevoke(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	tok, csrf, err := e.s.Create(ctx, e.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) != 43 || len(csrf) != 43 {
		t.Fatalf("token/csrf lengths %d/%d, want 43 (32 bytes base64url)", len(tok), len(csrf))
	}
	sess, u, _, err := e.s.ValidateSlide(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != e.user.ID || sess.CSRFToken != csrf {
		t.Fatalf("got user %d csrf %q", u.ID, sess.CSRFToken)
	}
	if err := e.s.Revoke(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.s.ValidateSlide(ctx, tok); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("after revoke: %v", err)
	}
}

func TestSessionRejectsGarbage(t *testing.T) {
	e := newSessEnv(t)
	for _, tok := range []string{"", "nope", "!!!"} {
		if _, _, _, err := e.s.ValidateSlide(context.Background(), tok); !errors.Is(err, ErrInvalidSession) {
			t.Errorf("%q: %v", tok, err)
		}
	}
}

func TestSessionExpires(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	tok, _, _ := e.s.Create(ctx, e.user.ID)
	*e.now = e.now.Add(8 * 24 * time.Hour)
	if _, _, _, err := e.s.ValidateSlide(ctx, tok); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("got %v", err)
	}
}

func TestSessionExpiresExactlyAtBoundary(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	tok, _, _ := e.s.Create(ctx, e.user.ID)
	*e.now = e.now.Add(7 * 24 * time.Hour)
	if _, _, _, err := e.s.ValidateSlide(ctx, tok); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("got %v", err)
	}
}

func TestSessionSlides(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	tok, _, _ := e.s.Create(ctx, e.user.ID)
	*e.now = e.now.Add(6 * 24 * time.Hour)
	if _, _, _, err := e.s.ValidateSlide(ctx, tok); err != nil {
		t.Fatal(err)
	}
	*e.now = e.now.Add(6 * 24 * time.Hour)
	if _, _, _, err := e.s.ValidateSlide(ctx, tok); err != nil {
		t.Fatalf("slid session expired: %v", err)
	}
}

func TestSessionDoesNotSlideWithinAMinute(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	tok, _, _ := e.s.Create(ctx, e.user.ID)
	h := sha256.Sum256([]byte(tok))
	before, _ := e.st.SessionByTokenHash(ctx, h[:])
	*e.now = e.now.Add(30 * time.Second)
	if _, _, _, err := e.s.ValidateSlide(ctx, tok); err != nil {
		t.Fatal(err)
	}
	after, _ := e.st.SessionByTokenHash(ctx, h[:])
	if !after.ExpiresAt.Equal(before.ExpiresAt) {
		t.Fatal("expiry moved within a minute")
	}
}

func TestSessionCreateFailsForUnknownUser(t *testing.T) {
	e := newSessEnv(t)
	if _, _, err := e.s.Create(context.Background(), 9999); err == nil {
		t.Fatal("expected error for unknown user (foreign key)")
	}
}

func TestSessionTokenNotStoredInPlain(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	tok, _, _ := e.s.Create(ctx, e.user.ID)
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.SessionByTokenHash(ctx, raw); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("raw token found in DB: %v", err)
	}
	if _, err := e.st.SessionByTokenHash(ctx, []byte(tok)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("encoded token found in DB: %v", err)
	}
	h := sha256.Sum256([]byte(tok))
	if _, err := e.st.SessionByTokenHash(ctx, h[:]); err != nil {
		t.Fatalf("sha256(token) not found: %v", err)
	}
}

func TestSessionTTLFuncChangesNewExpiry(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	ttl := 7 * 24 * time.Hour
	e.s.TTL = func() time.Duration { return ttl }
	tok, _, err := e.s.Create(ctx, e.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	ttl = time.Hour
	if e.s.CurrentTTL() != time.Hour {
		t.Fatalf("CurrentTTL %v", e.s.CurrentTTL())
	}
	// The existing session keeps its expiry until it slides…
	sess, _, _, err := e.s.ValidateSlide(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if !sess.ExpiresAt.Equal(e.now.Add(7 * 24 * time.Hour)) {
		t.Fatalf("expiry changed early: %v", sess.ExpiresAt)
	}
	// …and the next slide uses the new length.
	*e.now = e.now.Add(2 * time.Minute)
	sess, _, slid, err := e.s.ValidateSlide(ctx, tok)
	if err != nil || !slid {
		t.Fatalf("slide: %v %v", slid, err)
	}
	if !sess.ExpiresAt.Equal(e.now.Add(time.Hour)) {
		t.Fatalf("slid expiry %v", sess.ExpiresAt)
	}
	// New sessions get the new length too.
	tok2, _, _ := e.s.Create(ctx, e.user.ID)
	sess2, _, _, _ := e.s.ValidateSlide(ctx, tok2)
	if !sess2.ExpiresAt.Equal(e.now.Add(time.Hour)) {
		t.Fatalf("new session expiry %v", sess2.ExpiresAt)
	}
	// nil TTL means 7 days.
	e.s.TTL = nil
	if e.s.CurrentTTL() != 7*24*time.Hour {
		t.Fatalf("default %v", e.s.CurrentTTL())
	}
}

// Check says whether a session is alive and never extends it.
func TestSessionCheckDoesNotExtend(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	tok, _, err := e.s.Create(ctx, e.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := e.st.SessionByTokenHash(ctx, hashToken(tok))
	*e.now = e.now.Add(6 * 24 * time.Hour)
	if u, err := e.s.Check(ctx, tok); err != nil || u.ID != e.user.ID {
		t.Fatalf("%+v %v", u, err)
	}
	after, _ := e.st.SessionByTokenHash(ctx, hashToken(tok))
	if !after.ExpiresAt.Equal(before.ExpiresAt) || !after.LastSeenAt.Equal(before.LastSeenAt) {
		t.Fatalf("moved from %+v to %+v", before, after)
	}
	*e.now = e.now.Add(2 * 24 * time.Hour)
	if _, err := e.s.Check(ctx, tok); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expired: %v", err)
	}
	// A failed read is not an ended session.
	e.st.Close()
	if _, err := e.s.Check(ctx, tok); err == nil || errors.Is(err, ErrInvalidSession) {
		t.Fatalf("closed database: %v", err)
	}
}

func TestCreateForPassword(t *testing.T) {
	e := newSessEnv(t)
	ctx := context.Background()
	tok, _, err := e.s.CreateForPassword(ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Check(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetPassword(ctx, e.user.ID, "new hash", false); err != nil {
		t.Fatal(err)
	}
	if tok, _, err := e.s.CreateForPassword(ctx, e.user); !errors.Is(err, ErrPasswordChanged) || tok != "" {
		t.Fatalf("after the change: %q %v", tok, err)
	}
}
