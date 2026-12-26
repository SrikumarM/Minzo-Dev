// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A tool download, its checksum and its index go over https only: plain http to another machine
// is refused before any request, and so is a redirect from https to it; http to this machine
// stays allowed. The refusal is final, so fetch does not try again (s is nil: a retry would log
// through it).
func TestToolDownloadNeedsHTTPS(t *testing.T) {
	read := func(io.Reader, int64) error { return nil }
	for _, u := range []string{"http://mirror.example.invalid/node/index.json", "ftp://mirror.example.invalid/x"} {
		if err := fetch(context.Background(), nil, u, fetchOpts{}, read); !errors.Is(err, errPlainHTTP) {
			t.Errorf("%s: %v, want the https refusal", u, err)
		}
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://mirror.example.invalid/go.tar.gz", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	saved := toolClient
	toolClient = srv.Client()
	t.Cleanup(func() { toolClient = saved })
	if err := fetch(context.Background(), nil, srv.URL+"/go.tar.gz", fetchOpts{}, read); !errors.Is(err, errPlainHTTP) {
		t.Errorf("redirect to http: %v, want the https refusal", err)
	}

	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	t.Cleanup(local.Close)
	var got []byte
	if err := fetch(context.Background(), nil, local.URL+"/x", fetchOpts{}, func(r io.Reader, _ int64) (err error) {
		got, err = io.ReadAll(r)
		return err
	}); err != nil || string(got) != "ok" {
		t.Errorf("http to this machine: %q, %v", got, err)
	}
}
