package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":     {Data: []byte("<!doctype html><title>app</title>")},
		"assets/app.js":  {Data: []byte("console.log(1)")},
		"favicon-32.png": {Data: []byte("\x89PNG")},
	}
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestServesIndexForSPARoutes(t *testing.T) {
	h := newHandler(testFS())
	for _, p := range []string{"/", "/hosts/local/containers", "/login"} {
		rec := get(h, p)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>app</title>") {
			t.Fatalf("%s: code=%d body=%q", p, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("%s: content-type %q", p, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("%s: cache-control %q", p, cc)
		}
	}
}

func TestAPIPathsNotHandled(t *testing.T) {
	h := newHandler(testFS())
	for _, p := range []string{"/api/x", "/api"} {
		if rec := get(h, p); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: code=%d", p, rec.Code)
		}
	}
}

func TestAssetsCached(t *testing.T) {
	h := newHandler(testFS())
	rec := get(h, "/assets/app.js")
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("cache-control %q", cc)
	}
	if rec := get(h, "/assets/missing.js"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset: code=%d", rec.Code)
	}
	if rec := get(h, "/favicon-32.png"); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") == "public, max-age=31536000, immutable" {
		t.Fatalf("favicon: code=%d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

func TestNotBuiltPage(t *testing.T) {
	h := newHandler(fstest.MapFS{".gitkeep": {}})
	rec := get(h, "/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "not built") {
		t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
	}
}
