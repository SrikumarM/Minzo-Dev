// SPDX-License-Identifier: Apache-2.0

// Package web serves the web UI that scripts/web.sh builds into dist/ (ADR 0021). dist/.gitkeep is
// committed, so a checkout that never ran the build still compiles and serves a placeholder.
package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html"
	"io/fs"
	"net/http"
	"regexp"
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

// Identity is the active branding's application name and logo URL ("" for none). The handler
// writes them into index.html, so the browser tab shows the organization's name and mark from the
// first byte instead of the built-in ones until the app has loaded.
type Identity func(ctx context.Context) (name, logoURL string, err error)

// Handler serves the embedded UI: hashed files under /assets/, and index.html at every other path.
// identity may be nil; an error from it serves index.html as built.
func Handler(identity Identity) http.Handler {
	sub, _ := fs.Sub(dist, "dist") // fails only for an invalid directory name
	return handler(sub, identity)
}

var (
	titleTag = regexp.MustCompile(`<title>[^<]*</title>`)
	iconTag  = regexp.MustCompile(`<link rel="icon"[^>]*>`)
)

// branded is index with the identity's name as its title and its logo, when it has one, as the
// tab icon. Both are HTML-escaped, so a name cannot add markup.
func branded(index []byte, name, logoURL string) []byte {
	if name != "" {
		index = titleTag.ReplaceAllLiteral(index, []byte("<title>"+html.EscapeString(name)+"</title>"))
	}
	if logoURL != "" {
		index = iconTag.ReplaceAllLiteral(index, []byte(`<link rel="icon" href="`+html.EscapeString(logoURL)+`">`))
	}
	return index
}

func handler(fsys fs.FS, identity Identity) http.Handler {
	built, err := fs.ReadFile(fsys, "index.html")
	isBuilt := err == nil
	if !isBuilt {
		built, identity = []byte(placeholder), nil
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
		// no-cache with an ETag: a deep link loads, and a new release or a new branding is picked up
		// on the next navigation.
		h.Set("Cache-Control", "no-cache")
		index := built
		if identity != nil {
			if name, logo, err := identity(r.Context()); err == nil {
				index = branded(built, name, logo)
			}
		}
		if isBuilt {
			sum := sha256.Sum256(index)
			h.Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
		}
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}
