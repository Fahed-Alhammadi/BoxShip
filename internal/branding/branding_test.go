package branding

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

func b4Store(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, path
}

func TestServiceDefaults(t *testing.T) {
	for _, st := range []*store.Store{nil, func() *store.Store { s, _ := b4Store(t); return s }()} {
		s, err := New(context.Background(), st)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Text(); got != (Text{AppName: "BoxShip"}) {
			t.Errorf("defaults %+v", got)
		}
		for _, k := range Kinds {
			if _, ok := s.Asset(k); ok {
				t.Errorf("%s set by default", k)
			}
		}
	}
}

func TestSetTextValidation(t *testing.T) {
	s, _ := New(context.Background(), nil)
	ctx := context.Background()
	bad := []struct {
		in    Text
		field string
	}{
		{Text{AppName: strings.Repeat("a", 41)}, "appName"},
		{Text{AppName: "Acme\u202Eevil"}, "appName"},
		{Text{AppName: "Acme\nOps"}, "appName"},
		{Text{AppName: "Ac\x00me"}, "appName"},
		{Text{AppName: "Ac\u200bme"}, "appName"},
		{Text{LoginBanner: strings.Repeat("x", 501)}, "loginBanner"},
		{Text{LoginBanner: strings.Repeat("l\n", 10) + "l"}, "loginBanner"},
		{Text{LoginBanner: "hello \u2066world"}, "loginBanner"},
		{Text{LoginBanner: "bell\a"}, "loginBanner"},
		{Text{AccentColor: "red"}, "accentColor"},
		{Text{AccentColor: "#12345"}, "accentColor"},
		{Text{AccentColor: "#1234567"}, "accentColor"},
		{Text{AccentColor: "#12345g"}, "accentColor"},
		{Text{AccentColor: "#123456;}"}, "accentColor"},
	}
	for _, c := range bad {
		err := s.SetText(ctx, c.in)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != c.field || fe.Message == "" {
			t.Errorf("SetText(%+q) = %v, want field %s", c.in, err, c.field)
		}
	}
	if got := s.Text(); got != (Text{AppName: "BoxShip"}) {
		t.Errorf("refused input changed the text: %+v", got)
	}

	if err := s.SetText(ctx, Text{AppName: "  Acme Ops ", LoginBanner: "Line 1\r\nLine <b>2</b>\n", AccentColor: "#AB12CD"}); err != nil {
		t.Fatal(err)
	}
	want := Text{AppName: "Acme Ops", LoginBanner: "Line 1\nLine <b>2</b>", AccentColor: "#ab12cd"}
	if got := s.Text(); got != want {
		t.Errorf("got %+q, want %+q", got, want)
	}
	// Blank name and colour mean the built-in ones.
	if err := s.SetText(ctx, Text{AppName: "   "}); err != nil {
		t.Fatal(err)
	}
	if got := s.Text(); got != (Text{AppName: "BoxShip"}) {
		t.Errorf("reset %+v", got)
	}
}

func TestServicePersists(t *testing.T) {
	ctx := context.Background()
	st, _ := b4Store(t)
	s, err := New(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	text := Text{AppName: "Acme", LoginBanner: "Authorised use only.", AccentColor: "#0f766e"}
	if err := s.SetText(ctx, text); err != nil {
		t.Fatal(err)
	}
	logo, err := s.PutAsset(ctx, KindLogo, bytes.NewReader(b4JPEG(t, 120, 40)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if logo.Width != 120 || logo.Height != 40 || len(logo.SHA256) != 64 || Sniff(logo.PNG) != TypePNG || logo.UpdatedAt.IsZero() {
		t.Fatalf("logo %+v", logo)
	}
	if _, err := s.PutAsset(ctx, KindFavicon, bytes.NewReader(b4PNG(t, 32, 32)), 0); err != nil {
		t.Fatal(err)
	}

	// Reload from the database.
	s2, err := New(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.Text(); got != text {
		t.Errorf("reloaded text %+v", got)
	}
	got, ok := s2.Asset(KindLogo)
	if !ok || got.SHA256 != logo.SHA256 || !bytes.Equal(got.PNG, logo.PNG) || got.Width != 120 {
		t.Fatalf("reloaded logo %+v %v", got.SHA256, ok)
	}

	if err := s2.DeleteAsset(ctx, KindLogo); err != nil {
		t.Fatal(err)
	}
	if err := s2.DeleteAsset(ctx, KindLogo); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if _, ok := s2.Asset(KindLogo); ok {
		t.Error("logo still set")
	}
	s3, _ := New(ctx, st)
	if _, ok := s3.Asset(KindLogo); ok {
		t.Error("logo still stored")
	}
	if _, ok := s3.Asset(KindFavicon); !ok {
		t.Error("favicon lost")
	}
	if err := s3.DeleteAsset(ctx, "banner"); err == nil {
		t.Error("unknown kind deleted")
	}
}

// TestServiceIgnoresBadStoredValues: a hand-edited database cannot bring
// direction characters or a broken colour back.
func TestServiceIgnoresBadStoredValues(t *testing.T) {
	ctx := context.Background()
	st, _ := b4Store(t)
	if err := st.PutSettings(ctx, map[string]string{
		keyAppName: "Evil\u202E", keyLoginBanner: "ok", keyAccentColor: "#fff;}",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutBrandAsset(ctx, store.BrandAssetRow{Kind: KindLogo, Data: []byte("<svg/>"), SHA256: "x", Width: 1, Height: 1}); err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Text(); got != (Text{AppName: "BoxShip", LoginBanner: "ok"}) {
		t.Errorf("got %+q", got)
	}
	if _, ok := s.Asset(KindLogo); ok {
		t.Error("non-PNG stored asset served")
	}
}

func TestPutAssetErrors(t *testing.T) {
	ctx := context.Background()
	s, _ := New(ctx, nil)
	if _, err := s.PutAsset(ctx, KindLogo, strings.NewReader("<svg><script>alert(1)</script></svg>"), 0); !errors.Is(err, ErrUnsupportedType) {
		t.Errorf("svg: %v", err)
	}
	big := append(b4PNG(t, 20, 20), make([]byte, 2<<20)...)
	if _, err := s.PutAsset(ctx, KindLogo, bytes.NewReader(big), 0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big: %v", err)
	}
	if _, err := s.PutAsset(ctx, KindFavicon, bytes.NewReader(b4PNG(t, 40, 20)), 0); !errors.Is(err, ErrDimensions) {
		t.Errorf("non-square: %v", err)
	}
	if _, ok := s.Asset(KindLogo); ok {
		t.Error("refused upload stored")
	}
	if _, err := s.PutAsset(ctx, "banner", bytes.NewReader(b4PNG(t, 20, 20)), 0); err == nil {
		t.Error("unknown kind stored")
	}
}

// TestServiceConcurrent: reads stay consistent while changes run (-race).
func TestServiceConcurrent(t *testing.T) {
	ctx := context.Background()
	st, _ := b4Store(t)
	s, _ := New(ctx, st)
	img := b4PNG(t, 32, 32)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = s.SetText(ctx, Text{AppName: "Name", AccentColor: "#00000" + string(rune('0'+i))})
			_, _ = s.PutAsset(ctx, KindFavicon, bytes.NewReader(img), 0)
		}()
		go func() {
			defer wg.Done()
			for range 50 {
				_ = s.Text()
				_, _ = s.Asset(KindFavicon)
			}
		}()
	}
	wg.Wait()
	if s.Text().AppName != "Name" {
		t.Errorf("text %+v", s.Text())
	}
	if _, ok := s.Asset(KindFavicon); !ok {
		t.Error("favicon missing")
	}
}
