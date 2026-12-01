package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/branding"
)

// b4BrandLogs is a goroutine-safe log sink.
type b4BrandLogs struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *b4BrandLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *b4BrandLogs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// b4BrandEnv is an access env with a real branding service on its store.
func b4BrandEnv(t *testing.T) (*accessEnv, *b4BrandLogs) {
	t.Helper()
	logs := &b4BrandLogs{}
	var svc *branding.Service
	e := newAccessEnv(t, func(d *Deps) {
		var err error
		svc, err = branding.New(context.Background(), d.Store)
		if err != nil {
			t.Fatal(err)
		}
		d.Branding = svc
		d.Logger = slog.New(slog.NewTextHandler(logs, nil))
	})
	return e, logs
}

func b4BrandImage(t *testing.T, w, h int, jpg bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.Set(i%w, i/w, color.NRGBA{R: uint8(i), G: 80, B: 160, A: 255})
	}
	var buf bytes.Buffer
	var err error
	if jpg {
		err = jpeg.Encode(&buf, img, nil)
	} else {
		err = png.Encode(&buf, img)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// b4BrandUpload sends a raw body with a content type as s (zero session: none).
func b4BrandUpload(h http.Handler, s session, method, path string, body []byte, ctype string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.RemoteAddr = "192.0.2.1:5555"
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if s.cookie != nil {
		req.AddCookie(s.cookie)
		req.Header.Set(csrfHeader, s.csrf)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func b4BrandGet(t *testing.T, h http.Handler) brandingJSON {
	t.Helper()
	rec := do(h, "GET", "/api/branding", "", nil)
	if rec.Code != 200 {
		t.Fatalf("GET /api/branding: %d %s", rec.Code, rec.Body)
	}
	var out brandingJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBrandingTextAPI(t *testing.T) {
	e, logs := b4BrandEnv(t)
	got := b4BrandGet(t, e.h)
	if got.AppName != "BoxShip" || got.LoginBanner != "" || got.AccentColor != "" || got.Logo != nil || got.Favicon != nil {
		t.Fatalf("defaults %+v", got)
	}

	body := `{"appName":"Acme Ops","loginBanner":"<img src=x onerror=alert(1)>\r\nAuthorised use only.","accentColor":"#0F766E"}`
	rec := e.admin.do(e.h, "PUT", "/api/branding", body)
	if rec.Code != 200 {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	got = b4BrandGet(t, e.h)
	if got.AppName != "Acme Ops" || got.AccentColor != "#0f766e" ||
		got.LoginBanner != "<img src=x onerror=alert(1)>\nAuthorised use only." {
		t.Fatalf("after PUT %+v", got)
	}
	// The JSON answer escapes markup, so it never forms HTML.
	raw := do(e.h, "GET", "/api/branding", "", nil).Body.String()
	if strings.Contains(raw, "<img") || !strings.Contains(raw, "\\u003cimg") {
		t.Errorf("banner not escaped: %s", raw)
	}
	// Logged without the text.
	if l := logs.String(); !strings.Contains(l, "branding changed") || strings.Contains(l, "Acme") || strings.Contains(l, "onerror") {
		t.Errorf("log: %s", l)
	}

	// Field errors.
	bad := map[string]string{
		`{"appName":"Evil\u202Etxt.exe","loginBanner":"","accentColor":""}`:               "appName",
		`{"appName":"","loginBanner":"a\u2066b","accentColor":""}`:                        "loginBanner",
		`{"appName":"","loginBanner":"","accentColor":"red"}`:                             "accentColor",
		`{"appName":"` + strings.Repeat("n", 41) + `","loginBanner":"","accentColor":""}`: "appName",
	}
	for in, field := range bad {
		rec := e.admin.do(e.h, "PUT", "/api/branding", in)
		var fe struct{ Field, Error string }
		_ = json.Unmarshal(rec.Body.Bytes(), &fe)
		if rec.Code != 400 || fe.Field != field || fe.Error == "" {
			t.Errorf("%s → %d %s", in, rec.Code, rec.Body)
		}
	}
	for _, in := range []string{`{"appName":"x","extra":1}`, `not json`, `{"appName":` + strings.Repeat(" ", 2<<20) + `"x"}`} {
		if rec := e.admin.do(e.h, "PUT", "/api/branding", in); rec.Code != 400 && rec.Code != 413 {
			t.Errorf("%.30s → %d", in, rec.Code)
		}
	}
	if b4BrandGet(t, e.h).AppName != "Acme Ops" {
		t.Error("refused input changed the branding")
	}

	// Reset: blank values go back to the built-in ones.
	if rec := e.admin.do(e.h, "PUT", "/api/branding", `{"appName":"","loginBanner":"","accentColor":""}`); rec.Code != 200 {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body)
	}
	if got := b4BrandGet(t, e.h); got.AppName != "BoxShip" || got.LoginBanner != "" || got.AccentColor != "" {
		t.Errorf("after reset %+v", got)
	}
}

func TestBrandingWritesNeedAdminAndCSRF(t *testing.T) {
	e, _ := b4BrandEnv(t)
	img := b4BrandImage(t, 32, 32, false)
	for _, path := range []string{"/api/branding/logo", "/api/branding/favicon"} {
		if rec := b4BrandUpload(e.h, session{}, "PUT", path, img, "image/png"); rec.Code != 401 {
			t.Errorf("anonymous PUT %s → %d", path, rec.Code)
		}
		if rec := b4BrandUpload(e.h, e.bob, "PUT", path, img, "image/png"); rec.Code != 403 {
			t.Errorf("user PUT %s → %d", path, rec.Code)
		}
		noCSRF := session{cookie: e.admin.cookie, csrf: "wrong"}
		if rec := b4BrandUpload(e.h, noCSRF, "PUT", path, img, "image/png"); rec.Code != 403 {
			t.Errorf("bad CSRF PUT %s → %d", path, rec.Code)
		}
		if rec := b4BrandUpload(e.h, noCSRF, "DELETE", path, nil, ""); rec.Code != 403 {
			t.Errorf("bad CSRF DELETE %s → %d", path, rec.Code)
		}
	}
	noCSRF := session{cookie: e.admin.cookie, csrf: "wrong"}
	if rec := noCSRF.do(e.h, "PUT", "/api/branding", `{"appName":"x","loginBanner":"","accentColor":""}`); rec.Code != 403 {
		t.Errorf("bad CSRF PUT text → %d", rec.Code)
	}
	if rec := e.bob.do(e.h, "PUT", "/api/branding", `{"appName":"x","loginBanner":"","accentColor":""}`); rec.Code != 403 {
		t.Errorf("user PUT text → %d", rec.Code)
	}
	if got := b4BrandGet(t, e.h); got.AppName != "BoxShip" || got.Logo != nil || got.Favicon != nil {
		t.Errorf("refused writes changed the branding: %+v", got)
	}
}

func TestBrandingImageAPI(t *testing.T) {
	e, logs := b4BrandEnv(t)
	for _, kind := range []string{"logo", "favicon"} {
		if rec := do(e.h, "GET", "/api/branding/"+kind, "", nil); rec.Code != 404 {
			t.Errorf("unset %s → %d", kind, rec.Code)
		}
	}

	rec := b4BrandUpload(e.h, e.admin, "PUT", "/api/branding/logo", b4BrandImage(t, 120, 40, true), "image/jpeg")
	if rec.Code != 200 {
		t.Fatalf("upload logo: %d %s", rec.Code, rec.Body)
	}
	var up brandingImageJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &up)
	if up.Width != 120 || up.Height != 40 || !strings.HasPrefix(up.URL, "/api/branding/logo?v=") {
		t.Fatalf("upload answer %+v", up)
	}
	rec = b4BrandUpload(e.h, e.admin, "PUT", "/api/branding/favicon", b4BrandImage(t, 32, 32, false), "image/png; charset=binary")
	if rec.Code != 200 {
		t.Fatalf("upload favicon: %d %s", rec.Code, rec.Body)
	}
	if l := logs.String(); !strings.Contains(l, "branding changed") || !strings.Contains(l, "logo") {
		t.Errorf("log: %s", l)
	}

	got := b4BrandGet(t, e.h)
	if got.Logo == nil || got.Logo.URL != up.URL || got.Logo.Width != 120 || got.Favicon == nil ||
		!strings.HasPrefix(got.Favicon.URL, "/api/branding/favicon?v=") {
		t.Fatalf("branding %+v", got)
	}
	sha := strings.TrimPrefix(up.URL, "/api/branding/logo?v=")

	// Anonymous, with the current hash: immutable caching and safe headers.
	rec = do(e.h, "GET", up.URL, "", nil)
	if rec.Code != 200 {
		t.Fatalf("GET logo: %d", rec.Code)
	}
	h := rec.Header()
	want := map[string]string{
		"Content-Type":            "image/png",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Content-Disposition":     `inline; filename="logo.png"`,
		"Cache-Control":           "public, max-age=31536000, immutable",
		"ETag":                    `"` + sha + `"`,
	}
	for k, v := range want {
		if h.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, h.Get(k), v)
		}
	}
	if branding.Sniff(rec.Body.Bytes()) != branding.TypePNG {
		t.Error("served bytes are not PNG")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
	if err != nil || cfg.Width != 120 {
		t.Errorf("served image %v %v", cfg, err)
	}

	// Without (or with an old) v: revalidate.
	for _, p := range []string{"/api/branding/logo", "/api/branding/logo?v=old"} {
		rec := do(e.h, "GET", p, "", nil)
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("ETag") == "" {
			t.Errorf("%s → %d %q", p, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	// ETag revalidation.
	rec = do(e.h, "GET", "/api/branding/logo", "", map[string]string{"If-None-Match": `"` + sha + `"`})
	if rec.Code != http.StatusNotModified {
		t.Errorf("If-None-Match → %d", rec.Code)
	}
	if rec := do(e.h, "GET", "/api/branding/favicon", "", nil); rec.Header().Get("Content-Disposition") != `inline; filename="favicon.png"` {
		t.Errorf("favicon disposition %q", rec.Header().Get("Content-Disposition"))
	}

	// Delete: back to 404 and no URL.
	if rec := e.admin.do(e.h, "DELETE", "/api/branding/logo", ""); rec.Code != 204 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if rec := e.admin.do(e.h, "DELETE", "/api/branding/logo", ""); rec.Code != 204 {
		t.Fatalf("second delete: %d", rec.Code)
	}
	if rec := do(e.h, "GET", up.URL, "", nil); rec.Code != 404 {
		t.Errorf("deleted logo → %d", rec.Code)
	}
	if got := b4BrandGet(t, e.h); got.Logo != nil || got.Favicon == nil {
		t.Errorf("after delete %+v", got)
	}
}

func TestBrandingUploadRefusals(t *testing.T) {
	e, _ := b4BrandEnv(t)
	pngImg := b4BrandImage(t, 64, 64, false)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	cases := []struct {
		name, path, ctype string
		body              []byte
		code              int
	}{
		{"svg", "/api/branding/logo", "image/svg+xml", svg, 415},
		{"svg declared png", "/api/branding/logo", "image/png", svg, 415},
		{"gif", "/api/branding/logo", "image/gif", []byte("GIF89a...."), 415},
		{"webp", "/api/branding/favicon", "image/webp", []byte("RIFF\x00\x00\x00\x00WEBP"), 415},
		{"no content type", "/api/branding/logo", "", pngImg, 415},
		{"json content type", "/api/branding/logo", "application/json", pngImg, 415},
		{"png declared jpeg", "/api/branding/logo", "image/jpeg", pngImg, 415},
		{"logo too large", "/api/branding/logo", "image/png", append(append([]byte{}, pngImg...), make([]byte, 1<<20)...), 413},
		{"favicon too large", "/api/branding/favicon", "image/png", append(append([]byte{}, pngImg...), make([]byte, 256<<10)...), 413},
		{"favicon not square", "/api/branding/favicon", "image/png", b4BrandImage(t, 64, 32, false), 400},
		{"logo too small", "/api/branding/logo", "image/png", b4BrandImage(t, 15, 15, false), 400},
		{"broken png", "/api/branding/logo", "image/png", pngImg[:40], 400},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := b4BrandUpload(e.h, e.admin, "PUT", c.path, c.body, c.ctype)
			var body struct{ Error string }
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if rec.Code != c.code || body.Error == "" {
				t.Fatalf("→ %d %s, want %d", rec.Code, rec.Body, c.code)
			}
			if c.code == 415 && !strings.Contains(body.Error, "PNG or JPEG") {
				t.Errorf("message %q", body.Error)
			}
		})
	}
	if got := b4BrandGet(t, e.h); got.Logo != nil || got.Favicon != nil {
		t.Errorf("refused uploads stored: %+v", got)
	}
}

// TestBrandingWithoutService: a server built without Deps.Branding answers
// the built-in values and refuses changes with 503.
func TestBrandingWithoutService(t *testing.T) {
	e := newAccessEnv(t, nil)
	if got := b4BrandGet(t, e.h); got.AppName != "BoxShip" || got.Logo != nil {
		t.Errorf("%+v", got)
	}
	if rec := e.admin.do(e.h, "PUT", "/api/branding", `{"appName":"x","loginBanner":"","accentColor":""}`); rec.Code != 503 {
		t.Errorf("PUT → %d", rec.Code)
	}
	if rec := b4BrandUpload(e.h, e.admin, "PUT", "/api/branding/logo", b4BrandImage(t, 20, 20, false), "image/png"); rec.Code != 503 {
		t.Errorf("upload → %d", rec.Code)
	}
	if rec := do(e.h, "GET", "/api/branding/logo", "", nil); rec.Code != 404 {
		t.Errorf("GET logo → %d", rec.Code)
	}
}

// TestBrandingHead: HEAD works on the three public read paths, without a
// session, with the GET headers and no body.
func TestBrandingHead(t *testing.T) {
	e, _ := b4BrandEnv(t)
	if rec := b4BrandUpload(e.h, e.admin, "PUT", "/api/branding/logo", b4BrandImage(t, 32, 32, false), "image/png"); rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	rec := do(e.h, "HEAD", "/api/branding", "", nil)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("HEAD /api/branding → %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	rec = do(e.h, "HEAD", "/api/branding/logo", "", nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" ||
		rec.Header().Get("Content-Security-Policy") != assetCSP || rec.Header().Get("ETag") == "" || rec.Body.Len() != 0 {
		t.Errorf("HEAD logo → %d %v body %d", rec.Code, rec.Header(), rec.Body.Len())
	}
	if rec := do(e.h, "HEAD", "/api/branding/favicon", "", nil); rec.Code != 404 {
		t.Errorf("HEAD unset favicon → %d", rec.Code)
	}
	if rec := do(e.h, "HEAD", "/api/branding/other", "", nil); rec.Code != 401 {
		t.Errorf("HEAD other → %d", rec.Code)
	}
}
