// SPDX-License-Identifier: Apache-2.0

package httptask

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"minzo.dev/minzo/internal/mask"
	"minzo.dev/minzo/internal/safedial"
)

// serve starts a test server that answers every request with h.
func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, in map[string]string, conn *Connection) Result {
	t.Helper()
	r, err := Do(context.Background(), in, conn)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	return r
}

// AE6: a 205 with body ok passes expectedStatus 200,204-206 and eq(root, 'ok').
func TestExcerptMasksBeforeTheCut(t *testing.T) {
	const secret = "s3cr3t-token-value"
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(strings.Repeat("a", MaxExcerpt-6) + secret))
	})
	x := do(t, map[string]string{"url": srv.URL}, nil).Excerpt(mask.New(secret))
	if strings.Contains(x, "s3cr3t") || !strings.HasSuffix(x, "***") {
		t.Fatalf("got an excerpt ending %q, want the secret masked before the 4 KiB cut", x[len(x)-12:])
	}
}

func TestStatusRangeAndTextRoot(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(205)
		w.Write([]byte("ok"))
	})
	r := do(t, map[string]string{"url": srv.URL, "method": "GET", "expectedStatus": "200,204-206", "successCriteria": "eq(root, 'ok')"}, nil)
	if !r.Passed || r.Status != 205 || r.Excerpt(mask.New()) != "ok" {
		t.Fatalf("got %+v, want a pass with status 205", r)
	}
}

func TestStatusMissFails(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) })
	r := do(t, map[string]string{"url": srv.URL}, nil)
	if r.Passed || r.Status != 404 || !strings.Contains(r.Message, "2xx") {
		t.Fatalf("got %+v, want a failure naming 2xx", r)
	}
	r = do(t, map[string]string{"url": srv.URL, "expectedStatus": "200"}, nil)
	if r.Passed {
		t.Fatalf("got %+v, want a failure", r)
	}
}

func TestJSONRoot(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"status": "ok", "count": 3}`))
	})
	for crit, want := range map[string]bool{
		"eq(root['status'], 'ok')":                    true,
		"and(eq(root.count, 3), eq(statusCode, 200))": true,
		"eq(root['status'], 'down')":                  false,
	} {
		if r := do(t, map[string]string{"url": srv.URL, "successCriteria": crit}, nil); r.Passed != want {
			t.Errorf("%s: got %+v, want passed %v", crit, r, want)
		}
	}
}

// AE10: a urlSuffix that moves the request to another host fails before anything is sent.
func TestSuffixMustKeepHost(t *testing.T) {
	var hits atomic.Int32
	srv := serve(t, func(http.ResponseWriter, *http.Request) { hits.Add(1) })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := Do(ctx, map[string]string{"urlSuffix": "@169.254.169.254/"}, &Connection{URL: srv.URL, Token: "t0k"})
	if err == nil || !strings.Contains(err.Error(), "'169.254.169.254'") || !strings.Contains(err.Error(), "host") {
		t.Fatalf("got %v, want an error naming the host change", err)
	}
	if hits.Load() != 0 {
		t.Fatal("the request reached the connection's server")
	}
}

func TestConnectionAuthAndSuffix(t *testing.T) {
	var got atomic.Value
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Method + " " + r.URL.RequestURI() + " " + r.Header.Get("Authorization") + " " + r.Header.Get("Accept"))
	})
	cases := []struct {
		conn Connection
		want string
	}{
		{Connection{URL: srv.URL + "/api/", Token: "t0k"}, "GET /api/changes/1?x=y Bearer t0k application/json"},
		{Connection{URL: srv.URL + "/api/", Username: "u", Password: "p"}, "GET /api/changes/1?x=y Basic dTpw application/json"},
		// The connection's headers replace a step header of the same name.
		{Connection{URL: srv.URL + "/api/", Headers: "Accept: text/plain\n\nAuthorization: ApiKey k1"}, "GET /api/changes/1?x=y ApiKey k1 text/plain"},
	}
	for _, c := range cases {
		do(t, map[string]string{"method": "get", "urlSuffix": "/changes/1?x=y", "headers": `{"Accept": "application/json"}`}, &c.conn)
		if g := got.Load(); g != c.want {
			t.Errorf("got %q, want %q", g, c.want)
		}
	}
}

func TestURLWithoutConnection(t *testing.T) {
	var got atomic.Value
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization"))
	})
	if r := do(t, map[string]string{"url": srv.URL + "/health", "body": "{}"}, nil); !r.Passed {
		t.Fatalf("got %+v, want a pass", r)
	}
	if g := got.Load(); g != "POST /health " {
		t.Fatalf("got %q, want a POST to /health with no auth", g)
	}
}

func TestErrorLeavesOutTheQuery(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // nothing listens there now
	for _, u := range []string{srv.URL + "/ping?key=s3cr3t", "http://host/%zz?key=s3cr3t"} {
		if _, err := Do(context.Background(), map[string]string{"url": u}, nil); err == nil || strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%s: got %v, want an error without the query", u, err)
		}
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	var followed atomic.Bool
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next" {
			followed.Store(true)
			return
		}
		http.Redirect(w, r, "/next", http.StatusFound)
	})
	r := do(t, map[string]string{"url": srv.URL}, nil)
	if r.Status != http.StatusFound || r.Passed || followed.Load() {
		t.Fatalf("got %+v (followed %v), want a failed 302 that is not followed", r, followed.Load())
	}
}

func TestBodyCutAtOneMiB(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(strings.Repeat("a", 2<<20)))
	})
	r := do(t, map[string]string{"url": srv.URL, "successCriteria": "eq(length(root), 1048576)"}, nil)
	if !r.Passed || len(r.Excerpt(mask.New())) != 4096 {
		t.Fatalf("got %s with a %d-byte excerpt, want a pass on a 1 MiB root and a 4 KiB excerpt", r.Message, len(r.Excerpt(mask.New())))
	}
}

// TestMain lets the request-building tests reach their loopback httptest servers: the production
// dialer refuses loopback (that is the SSRF guard), which is exercised on its own in
// TestDialerRefusesLoopback below.
func TestMain(m *testing.M) {
	safedial.SetForTest(true)
	os.Exit(m.Run())
}

// TestDialerRefusesLoopback turns the real guard back on and checks that a pool: server
// HttpRequest@1 cannot be steered at a loopback address - the server's own host or a sidecar
// (SSRF finding 1).
func TestDialerRefusesLoopback(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {})
	safedial.SetForTest(false)
	t.Cleanup(func() { safedial.SetForTest(true) })
	_, err := Do(context.Background(), map[string]string{"url": srv.URL}, nil)
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("Do to a loopback address: %v, want it refused", err)
	}
}
