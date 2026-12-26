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
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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
	nameTag  = regexp.MustCompile(`<p class="splash-name"[^>]*></p>`)
)

// branded is index with the identity's name as its title and on the opening page, and its logo, when
// it has one, as the tab icon. Both are HTML-escaped, so a name cannot add markup.
func branded(index []byte, name, logoURL string) []byte {
	if name != "" {
		index = titleTag.ReplaceAllLiteral(index, []byte("<title>"+html.EscapeString(name)+"</title>"))
		index = nameTag.ReplaceAllLiteral(index, []byte(splashName(name)))
	}
	if logoURL != "" {
		index = iconTag.ReplaceAllLiteral(index, []byte(`<link rel="icon" href="`+html.EscapeString(logoURL)+`">`))
	}
	return index
}

// splashName is name as the opening page draws it (web/src/app.css .splash-name): one element for
// each letter, in one of ten steps, so every name takes the same time to appear. Scripts that join or
// stack their letters, and names with combining marks, appear word by word.
func splashName(name string) string {
	words := strings.Fields(name)
	letters := utf8.RuneCountInString(strings.Join(words, ""))
	class := "splash-name"
	if letters+len(words)-1 > 18 {
		class += " long"
	}
	split := ""
	if strings.ContainsFunc(name, func(r rune) bool {
		return !unicode.In(r, unicode.Common, unicode.Latin, unicode.Greek, unicode.Cyrillic, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
	}) {
		split = " "
	}
	var b strings.Builder
	i := 0
	for n, w := range words {
		if n > 0 {
			b.WriteByte(' ')
		}
		b.WriteString("<span>")
		for _, part := range strings.Split(w, split) {
			fmt.Fprintf(&b, `<i class="d%d">%s</i>`, i*10/max(10, letters), html.EscapeString(part))
			i++
		}
		b.WriteString("</span>")
	}
	return `<p class="` + class + `" aria-hidden="true">` + b.String() + `</p>`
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
			serveAsset(w, r, fsys, name)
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

// assetWrite is how long an asset answer may take to write; the server itself sets no WriteTimeout.
var assetWrite = 2 * time.Minute

// serveAsset serves file assets/name of fsys straight from the file, without a copy per request: an
// embedded file reads from the binary's own data. A client that stops reading is cut off after
// assetWrite.
func serveAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	f, err := fsys.Open("assets/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if st, err := f.Stat(); !ok || err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(assetWrite)) // a writer without deadlines, as in tests, just has none
	http.ServeContent(w, r, name, time.Time{}, rs)
	// The kept-alive connection may carry a log stream next, which must not inherit the deadline.
	_ = rc.Flush()
	_ = rc.SetWriteDeadline(time.Time{})
}
