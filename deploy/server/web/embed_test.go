// SPDX-License-Identifier: Apache-2.0

package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const wantCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; " +
	"manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// get sends one request to h and checks the security headers every SPA answer carries.
func get(t *testing.T, h http.Handler, method, path string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, nil)
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if got := w.Header().Get("Content-Security-Policy"); got != wantCSP {
		t.Errorf("%s %s: CSP %q", method, path, got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("%s %s: X-Content-Type-Options %q", method, path, got)
	}
	if got := w.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("%s %s: Referrer-Policy %q", method, path, got)
	}
	return w
}

// TestPlaceholder covers AE5: a checkout where the SPA was never built.
func TestPlaceholder(t *testing.T) {
	h := handler(fstest.MapFS{".gitkeep": {}}, nil)
	for _, p := range []string{"/", "/runs/7"} {
		w := get(t, h, "GET", p)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "make web") ||
			w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("GET %s: %d %q %q", p, w.Code, w.Header().Get("Cache-Control"), w.Body)
		}
	}
}

func TestBuilt(t *testing.T) {
	index := "<!doctype html><title>pipelines</title>"
	h := handler(fstest.MapFS{"index.html": {Data: []byte(index)}, "assets/main-abc.js": {Data: []byte("export {}")}}, nil)
	sum := sha256.Sum256([]byte(index))
	etag := `"` + hex.EncodeToString(sum[:]) + `"`

	w := get(t, h, "GET", "/p/web/environments/4")
	if w.Code != http.StatusOK || w.Body.String() != index || w.Header().Get("Cache-Control") != "no-cache" ||
		w.Header().Get("ETag") != etag {
		t.Fatalf("deep link: %d %q %q %q", w.Code, w.Header().Get("Cache-Control"), w.Header().Get("ETag"), w.Body)
	}
	if w := get(t, h, "GET", "/p/web/environments/4", "If-None-Match", etag); w.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d, want 304", w.Code)
	}

	w = get(t, h, "GET", "/assets/main-abc.js")
	if w.Code != http.StatusOK || w.Body.String() != "export {}" ||
		w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("asset: %d %q %q", w.Code, w.Header().Get("Cache-Control"), w.Body)
	}
	if w := get(t, h, "GET", "/assets/missing.js"); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), index) {
		t.Errorf("missing asset: %d %q", w.Code, w.Body)
	}
	if w := get(t, h, "POST", "/"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d, want 405", w.Code)
	}
}

// noCopyFS counts the whole-file reads of assets, which would copy the file for each request.
type noCopyFS struct {
	fstest.MapFS
	reads *int
}

func (f noCopyFS) ReadFile(name string) ([]byte, error) {
	if strings.HasPrefix(name, "assets/") {
		*f.reads++
	}
	return f.MapFS.ReadFile(name)
}

// deadlineRecorder records the write deadlines a handler sets.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.deadlines = append(d.deadlines, t)
	return nil
}

// TestAssetServedWithoutCopy: an asset is served from the file itself, not from a copy made per
// request, under a write deadline that is cleared again for the next answer on the connection.
func TestAssetServedWithoutCopy(t *testing.T) {
	reads := 0
	h := handler(noCopyFS{fstest.MapFS{"index.html": {Data: []byte("<title>x</title>")},
		"assets/main-abc.js": {Data: []byte("export {}")}, "assets/dir/x.js": {Data: []byte("x")}}, &reads}, nil)
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(w, httptest.NewRequest("GET", "/assets/main-abc.js", nil))
	if w.Code != http.StatusOK || w.Body.String() != "export {}" || reads != 0 {
		t.Fatalf("asset: %d %q, %d whole-file reads", w.Code, w.Body, reads)
	}
	if len(w.deadlines) != 2 || w.deadlines[0].IsZero() || time.Until(w.deadlines[0]) > assetWrite || !w.deadlines[1].IsZero() {
		t.Fatalf("write deadlines %v, want one within %v and then none", w.deadlines, assetWrite)
	}
	if w := get(t, h, "GET", "/assets/dir"); w.Code != http.StatusNotFound {
		t.Errorf("a directory: %d, want 404", w.Code)
	}
}

// The opening page has the name letter by letter in ten steps at most, escaped; a script whose letters
// join appears word by word.
func TestSplashName(t *testing.T) {
	empty := `<p class="splash-name" aria-hidden="true"></p>`
	arabic := "\u0645\u0637\u0627\u0631"
	for name, want := range map[string]string{
		"A <b":        `<p class="splash-name" aria-hidden="true"><span><i class="d0">A</i></span> <span><i class="d1">&lt;</i><i class="d2">b</i></span></p>`,
		arabic + " X": `<p class="splash-name" aria-hidden="true"><span><i class="d0">` + arabic + `</i></span> <span><i class="d1">X</i></span></p>`,
	} {
		if got := string(branded([]byte(empty), name, "")); got != want {
			t.Errorf("splash of %q = %q, want %q", name, got, want)
		}
	}
	long := splashName("International Build Platform")
	if !strings.Contains(long, `class="splash-name long"`) || !strings.Contains(long, "d9") || strings.Contains(long, "d10") {
		t.Errorf("long name: %q, want the long class and ten steps", long)
	}
	if got := string(branded([]byte(empty), "", "")); got != empty {
		t.Errorf("no name: %q, want the page as built", got)
	}
}

// The tab shows the active branding's name and logo from the first byte, escaped; a failed lookup
// serves the page as built.
func TestBrandedIndex(t *testing.T) {
	index := `<head><title>Minzo</title><link rel="icon" type="image/svg+xml" href="/assets/favicon-x.svg"></head>`
	fsys := fstest.MapFS{"index.html": {Data: []byte(index)}}
	h := handler(fsys, func(context.Context) (string, string, error) { return "Acme <CI>", "/api/org/brandings/2/logo", nil })
	want := `<head><title>Acme &lt;CI&gt;</title><link rel="icon" href="/api/org/brandings/2/logo"></head>`
	w := get(t, h, "GET", "/")
	if w.Body.String() != want {
		t.Fatalf("branded index = %q, want %q", w.Body, want)
	}
	sum := sha256.Sum256([]byte(want))
	if w.Header().Get("ETag") != `"`+hex.EncodeToString(sum[:])+`"` {
		t.Errorf("ETag %q is not the branded page's", w.Header().Get("ETag"))
	}

	noLogo := handler(fsys, func(context.Context) (string, string, error) { return "Acme", "", nil })
	if got := get(t, noLogo, "GET", "/").Body.String(); !strings.Contains(got, "<title>Acme</title>") || !strings.Contains(got, "favicon-x.svg") {
		t.Errorf("no logo: %q, want the name and the shipped icon", got)
	}
	failed := handler(fsys, func(context.Context) (string, string, error) { return "", "", errors.New("db down") })
	if got := get(t, failed, "GET", "/").Body.String(); got != index {
		t.Errorf("failed lookup: %q, want the page as built", got)
	}
}
