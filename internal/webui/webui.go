// Package webui serves the embedded single-page web UI.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// all: keeps dist/.gitkeep embedded so an unbuilt tree still compiles.
//
//go:embed all:dist
var distFS embed.FS

const notBuiltPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>BoxShip</title></head>
<body><h1>BoxShip</h1>
<p>The web UI is not built. Run <code>npm ci &amp;&amp; npm run build</code> in <code>web/</code> and rebuild the binary.</p>
</body></html>`

// Handler serves the embedded UI: static files from dist/, with index.html as
// the fallback for client-side routes. /api/ paths are never handled.
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err) // dist is embedded at compile time
	}
	return newHandler(sub)
}

func newHandler(fsys fs.FS) http.Handler {
	index, indexErr := fs.ReadFile(fsys, "index.html")
	files := http.FileServerFS(fsys)

	serveIndex := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if indexErr != nil {
			_, _ = w.Write([]byte(notBuiltPage))
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean("/" + r.URL.Path)
		if p == "/api" || strings.HasPrefix(p, "/api/") {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if strings.HasPrefix(p, "/assets/") {
			if st, err := fs.Stat(fsys, p[1:]); err != nil || st.IsDir() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			files.ServeHTTP(w, r)
			return
		}
		if p != "/" && p != "/index.html" {
			if st, err := fs.Stat(fsys, p[1:]); err == nil && !st.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		serveIndex(w)
	})
}
