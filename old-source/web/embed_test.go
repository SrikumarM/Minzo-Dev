// SPDX-License-Identifier: Apache-2.0

package web

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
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
	h := handler(fstest.MapFS{".gitkeep": {}})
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
	h := handler(fstest.MapFS{"index.html": {Data: []byte(index)}, "assets/main-abc.js": {Data: []byte("export {}")}})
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
