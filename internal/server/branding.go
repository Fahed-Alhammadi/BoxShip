package server

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/fahed-alhammadi/boxship/internal/branding"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// brandingState is the branding area's server state. Its zero value must be
// ready to use. The branding itself lives in Deps.Branding.
type brandingState struct{}

// assetCSP is the Content-Security-Policy of the branding images: opened on
// their own, they can load nothing and run nothing.
const assetCSP = "default-src 'none'; sandbox"

// brandingJSON is GET /api/branding.
type brandingJSON struct {
	branding.Text
	Logo    *brandingImageJSON `json:"logo"`
	Favicon *brandingImageJSON `json:"favicon"`
}

type brandingImageJSON struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// brandingText is the current branding text (built-in when Deps.Branding is
// nil).
func (s *server) brandingText() branding.Text {
	if s.Branding == nil {
		return branding.Text{AppName: validate.DefaultAppName}
	}
	return s.Branding.Text()
}

// brandingAssetURL is the cache-busting address of an image.
func brandingAssetURL(a branding.Asset) string {
	return "/api/branding/" + a.Kind + "?v=" + a.SHA256
}

func (s *server) brandingResponse() brandingJSON {
	out := brandingJSON{Text: s.brandingText()}
	if s.Branding == nil {
		return out
	}
	if a, ok := s.Branding.Asset(branding.KindLogo); ok {
		out.Logo = &brandingImageJSON{URL: brandingAssetURL(a), Width: a.Width, Height: a.Height}
	}
	if a, ok := s.Branding.Asset(branding.KindFavicon); ok {
		out.Favicon = &brandingImageJSON{URL: brandingAssetURL(a), Width: a.Width, Height: a.Height}
	}
	return out
}

// handleBrandingGet is public: the login page reads it. encoding/json
// escapes <, > and &, so the text never forms HTML even if this answer were
// served as a page.
func (s *server) handleBrandingGet(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, http.StatusOK, s.brandingResponse())
}

// handleBrandingAsset is public: 404 while no image is set. The image is
// always a server-made PNG, served so a browser cannot treat it as anything
// else: fixed type, nosniff, a sandbox CSP and an inline file name.
func (s *server) handleBrandingAsset(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Branding == nil {
			writeError(w, http.StatusNotFound, kind+" not set")
			return
		}
		a, ok := s.Branding.Asset(kind)
		if !ok {
			writeError(w, http.StatusNotFound, kind+" not set")
			return
		}
		h := w.Header()
		h.Set("Content-Type", branding.TypePNG)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", assetCSP)
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Disposition", `inline; filename="`+kind+`.png"`)
		h.Set("ETag", `"`+a.SHA256+`"`)
		if r.URL.Query().Get("v") == a.SHA256 {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		http.ServeContent(w, r, "", a.UpdatedAt, bytes.NewReader(a.PNG))
	}
}

// brandingAvailable answers 503 when the server runs without a branding
// service (tests).
func (s *server) brandingAvailable(w http.ResponseWriter) bool {
	if s.Branding == nil {
		writeError(w, http.StatusServiceUnavailable, "branding is not available")
		return false
	}
	return true
}

func (s *server) handleBrandingPut(w http.ResponseWriter, r *http.Request) {
	var in branding.Text
	if !decodeJSON(w, r, maxSmallBody, &in) {
		return
	}
	if !s.brandingAvailable(w) {
		return
	}
	err := s.Branding.SetText(r.Context(), in)
	var fe *branding.FieldError
	if errors.As(err, &fe) {
		writeFieldError(w, fe.Field, fe.Message)
		return
	}
	if err != nil {
		s.Logger.Error("save branding", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	u, _ := currentUser(r.Context())
	s.Logger.Info("branding changed", "fields", []string{"appName", "loginBanner", "accentColor"}, "admin", u.ID)
	writeJSON(w, http.StatusOK, s.brandingResponse())
}

func (s *server) handleBrandingAssetPut(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.brandingAvailable(w) {
			return
		}
		declared, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || (declared != branding.TypePNG && declared != branding.TypeJPEG) {
			writeError(w, http.StatusUnsupportedMediaType, branding.ErrUnsupportedType.Error())
			return
		}
		limit := int64(branding.MaxBytes(kind))
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge,
				"the image is too large: the limit is "+strconv.FormatInt(limit>>10, 10)+" KiB")
			return
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "could not read the upload")
			return
		}
		// The bytes decide the type; they must agree with the declared one.
		if branding.Sniff(data) != declared {
			writeError(w, http.StatusUnsupportedMediaType, branding.ErrUnsupportedType.Error())
			return
		}
		u, _ := currentUser(r.Context())
		a, err := s.Branding.PutAsset(r.Context(), kind, bytes.NewReader(data), u.ID)
		switch {
		case errors.Is(err, branding.ErrUnsupportedType):
			writeError(w, http.StatusUnsupportedMediaType, err.Error())
			return
		case errors.Is(err, branding.ErrTooLarge):
			writeError(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		case errors.Is(err, branding.ErrDimensions), errors.Is(err, branding.ErrInvalidImage):
			writeError(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			s.Logger.Error("save branding image", "kind", kind, "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		s.Logger.Info("branding changed", "fields", []string{kind}, "admin", u.ID)
		writeJSON(w, http.StatusOK, brandingImageJSON{URL: brandingAssetURL(a), Width: a.Width, Height: a.Height})
	}
}

func (s *server) handleBrandingAssetDelete(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.brandingAvailable(w) {
			return
		}
		if err := s.Branding.DeleteAsset(r.Context(), kind); err != nil {
			s.Logger.Error("delete branding image", "kind", kind, "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		u, _ := currentUser(r.Context())
		s.Logger.Info("branding changed", "fields", []string{kind}, "removed", true, "admin", u.ID)
		w.WriteHeader(http.StatusNoContent)
	}
}
