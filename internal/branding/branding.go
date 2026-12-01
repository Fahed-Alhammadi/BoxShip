// Package branding holds the admin-set branding (Milestone 5): app name,
// login-page banner and accent colour (settings rows "branding.*"), and the
// logo and favicon images (table brand_assets, PNG re-encoded by the
// server). The About page never uses it: it always names BoxShip.
package branding

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"io"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Asset kinds.
const (
	KindLogo    = "logo"
	KindFavicon = "favicon"
)

// Kinds lists the asset kinds.
var Kinds = []string{KindLogo, KindFavicon}

// Settings keys of the branding text.
const (
	keyAppName     = "branding.appName"
	keyLoginBanner = "branding.loginBanner"
	keyAccentColor = "branding.accentColor"
)

// Text is the branding text. Empty AppName means the built-in name; empty
// AccentColor the built-in colour.
type Text struct {
	AppName     string `json:"appName"`
	LoginBanner string `json:"loginBanner"`
	AccentColor string `json:"accentColor"`
}

// Asset is a stored image (always PNG).
type Asset struct {
	Kind      string
	PNG       []byte
	SHA256    string // hex; the ?v= cache key
	Width     int
	Height    int
	UpdatedAt time.Time
}

// Errors of image uploads (Normalize, PutAsset).
var (
	ErrUnsupportedType = errors.New("use a PNG or JPEG image (SVG is not accepted because it can contain scripts)")
	ErrTooLarge        = errors.New("the image is too large")
	ErrDimensions      = errors.New("the image size is out of range")
)

// FieldError is a SetText input error; Field is the JSON name.
type FieldError struct {
	Field   string
	Message string
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

// state is one immutable snapshot of the branding.
type state struct {
	text   Text // as stored: AppName may be empty
	assets map[string]Asset
}

// Service holds the current branding in memory (reads are lock-free) and
// persists changes in the store.
type Service struct {
	st  *store.Store
	mu  sync.Mutex // serialises changes
	cur atomic.Pointer[state]
	now func() time.Time
}

// New loads the branding from st (nil: memory only, built-in values).
// Stored values that no longer pass validation are ignored (built-in used).
func New(ctx context.Context, st *store.Store) (*Service, error) {
	s := &Service{st: st, now: time.Now}
	next := &state{assets: map[string]Asset{}}
	if st != nil {
		rows, err := st.GetSettings(ctx, "branding.")
		if err != nil {
			return nil, fmt.Errorf("load branding: %w", err)
		}
		if v, err := validate.AppName(rows[keyAppName]); err == nil {
			next.text.AppName = v
		}
		if v, err := validate.LoginBanner(rows[keyLoginBanner]); err == nil {
			next.text.LoginBanner = v
		}
		if v, err := validate.AccentColor(rows[keyAccentColor]); err == nil {
			next.text.AccentColor = v
		}
		assets, err := st.GetBrandAssets(ctx)
		if err != nil {
			return nil, fmt.Errorf("load branding: %w", err)
		}
		for _, a := range assets {
			if _, ok := limitsOf(a.Kind); !ok || Sniff(a.Data) != TypePNG {
				continue
			}
			// The hash (the ETag and ?v= key) and the size come from the
			// bytes, not from the stored columns.
			cfg, err := png.DecodeConfig(bytes.NewReader(a.Data))
			if err != nil {
				continue
			}
			sum := sha256.Sum256(a.Data)
			next.assets[a.Kind] = Asset{Kind: a.Kind, PNG: a.Data, SHA256: hex.EncodeToString(sum[:]),
				Width: cfg.Width, Height: cfg.Height, UpdatedAt: a.UpdatedAt}
		}
	}
	s.cur.Store(next)
	return s, nil
}

// Text returns the current text with the built-in defaults merged in
// (AppName is never empty).
func (s *Service) Text() Text {
	t := s.cur.Load().text
	if t.AppName == "" {
		t.AppName = validate.DefaultAppName
	}
	return t
}

// SetText validates and stores t (all three fields replaced). An empty (or
// blank) AppName or AccentColor goes back to the built-in value. Input
// errors are *FieldError.
func (s *Service) SetText(ctx context.Context, t Text) error {
	var clean Text
	var err error
	if strings.TrimSpace(t.AppName) == "" {
		clean.AppName = ""
	} else if clean.AppName, err = validate.AppName(t.AppName); err != nil {
		return &FieldError{Field: "appName", Message: err.Error()}
	}
	if clean.LoginBanner, err = validate.LoginBanner(t.LoginBanner); err != nil {
		return &FieldError{Field: "loginBanner", Message: err.Error()}
	}
	if clean.AccentColor, err = validate.AccentColor(t.AccentColor); err != nil {
		return &FieldError{Field: "accentColor", Message: err.Error()}
	}
	if clean.AppName == validate.DefaultAppName {
		clean.AppName = ""
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st != nil {
		if err := s.st.PutSettings(ctx, map[string]string{
			keyAppName: clean.AppName, keyLoginBanner: clean.LoginBanner, keyAccentColor: clean.AccentColor,
		}); err != nil {
			return err
		}
	}
	old := s.cur.Load()
	s.cur.Store(&state{text: clean, assets: old.assets})
	return nil
}

// Asset returns the stored image of kind, from memory.
func (s *Service) Asset(kind string) (Asset, bool) {
	a, ok := s.cur.Load().assets[kind]
	return a, ok
}

// PutAsset checks, re-encodes and stores an uploaded image of kind. body is
// read up to the kind's limit (ErrTooLarge beyond it). userID 0 records no
// user.
func (s *Service) PutAsset(ctx context.Context, kind string, body io.Reader, userID int64) (Asset, error) {
	lim, ok := limitsOf(kind)
	if !ok {
		return Asset{}, fmt.Errorf("unknown image kind %q", kind)
	}
	data, err := io.ReadAll(io.LimitReader(body, int64(lim.maxBytes)+1))
	if err != nil {
		return Asset{}, err
	}
	out, w, h, err := normalize(ctx, kind, data)
	if err != nil {
		return Asset{}, err
	}
	sum := sha256.Sum256(out)
	a := Asset{Kind: kind, PNG: out, SHA256: hex.EncodeToString(sum[:]), Width: w, Height: h,
		UpdatedAt: s.now().UTC()}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st != nil {
		if err := s.st.PutBrandAsset(ctx, store.BrandAssetRow{Kind: kind, Data: out, SHA256: a.SHA256,
			Width: w, Height: h, UpdatedAt: a.UpdatedAt, UpdatedBy: userID}); err != nil {
			return Asset{}, err
		}
	}
	s.swapAssets(func(m map[string]Asset) { m[kind] = a })
	return a, nil
}

// DeleteAsset removes the image of kind (back to the built-in one).
// Deleting an unset image is not an error.
func (s *Service) DeleteAsset(ctx context.Context, kind string) error {
	if _, ok := limitsOf(kind); !ok {
		return fmt.Errorf("unknown image kind %q", kind)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st != nil {
		if err := s.st.DeleteBrandAsset(ctx, kind); err != nil {
			return err
		}
	}
	s.swapAssets(func(m map[string]Asset) { delete(m, kind) })
	return nil
}

// swapAssets publishes a copy of the asset map changed by fn. s.mu is held.
func (s *Service) swapAssets(fn func(map[string]Asset)) {
	old := s.cur.Load()
	m := maps.Clone(old.assets)
	fn(m)
	s.cur.Store(&state{text: old.text, assets: m})
}
