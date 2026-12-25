// SPDX-License-Identifier: Apache-2.0

package dnfcore

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An https URL that redirects to plain http is refused: the file would be installed without a signature check.
func TestDownloadRefusesHTTPRedirect(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("rpm")) }))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/same.rpm" {
			http.Redirect(w, r, "/ok.rpm", http.StatusFound)
			return
		}
		if r.URL.Path == "/ok.rpm" {
			w.Write([]byte("rpm"))
			return
		}
		http.Redirect(w, r, plain.URL+"/x.rpm", http.StatusFound)
	}))
	defer tls.Close()
	if _, err := download(tls.URL+"/x.rpm", t.TempDir(), false); err == nil || !strings.Contains(err.Error(), "only https is allowed") {
		t.Errorf("err %v, want the redirect to http refused", err)
	}
	// A redirect that stays on https is followed.
	if p, err := download(tls.URL+"/same.rpm", t.TempDir(), false); err != nil || !strings.HasSuffix(p, "same.rpm") {
		t.Errorf("path %q, err %v", p, err)
	}
}
