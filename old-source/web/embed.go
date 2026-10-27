// SPDX-License-Identifier: Apache-2.0

// Package web serves the web UI that scripts/web.sh builds into dist/ (ADR 0021). dist/.gitkeep is
// committed, so a checkout that never ran the build still compiles and serves a placeholder.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

//go:embed all:dist
var dist embed.FS

const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; " +
	"manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

const placeholder = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>pipelines</title></head>
<body>
<h1>The web UI was not built</h1>
<p>Run <code>make web</code>, which builds it in Docker, then rebuild the server.</p>
</body>
</html>
`

// Handler serves the embedded UI: hashed files under /assets/, and index.html at every other path.
func Handler() http.Handler {
	sub, _ := fs.Sub(dist, "dist") // fails only for an invalid directory name
	return handler(sub)
}

func handler(fsys fs.FS) http.Handler {
	index, err := fs.ReadFile(fsys, "index.html")
	etag := ""
	if err != nil {
		index = []byte(placeholder)
	} else {
		sum := sha256.Sum256(index)
		etag = `"` + hex.EncodeToString(sum[:]) + `"`
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if name, ok := strings.CutPrefix(r.URL.Path, "/assets/"); ok {
			b, err := fs.ReadFile(fsys, "assets/"+name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
			return
		}
		// no-cache with an ETag: a deep link loads, and a new release is picked up on the next navigation.
		h.Set("Cache-Control", "no-cache")
		if etag != "" {
			h.Set("ETag", etag)
		}
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}
