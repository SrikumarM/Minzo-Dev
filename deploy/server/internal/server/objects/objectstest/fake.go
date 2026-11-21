// SPDX-License-Identifier: Apache-2.0

// Package objectstest is an in-memory object store behind a real HTTP server, for tests in which
// an agent fetches the presigned URLs itself. It checks no signature, expiry or size: those
// refusals are proven against a real store (internal/server/objects tests).
package objectstest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/objects"
)

// Request is one request the fake served.
type Request struct {
	Method        string
	Key           string
	ContentLength int64
	Header        http.Header
}

// Fake implements objects.Store.
type Fake struct {
	srv *httptest.Server

	mu       sync.Mutex
	objects  map[string][]byte
	requests []Request
	presigns []string      // keys a URL was issued for
	failNext []int         // statuses the next requests answer
	held     chan struct{} // while set, each request waits until it is closed
}

// New starts a fake; it stops when the test ends.
func New(t interface{ Cleanup(func()) }) *Fake {
	f := &Fake{objects: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

var _ objects.Store = (*Fake)(nil)

const prefix = "/bucket/"

func (f *Fake) url(key string) string {
	sig := make([]byte, 16)
	_, _ = rand.Read(sig)
	f.mu.Lock()
	f.presigns = append(f.presigns, key)
	f.mu.Unlock()
	// The query mimics a SigV4 URL, so tests can check that signatures never reach a log.
	return f.srv.URL + prefix + url.PathEscape(key) + "?X-Amz-Credential=fake&X-Amz-Signature=" + hex.EncodeToString(sig)
}

func (f *Fake) PresignPut(_ context.Context, key string, _ int64, _ time.Duration) (string, error) {
	return f.url(key), nil
}

func (f *Fake) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	return f.url(key), nil
}

func (f *Fake) Size(_ context.Context, key string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[key]
	if !ok {
		return 0, objects.ErrNotFound
	}
	return int64(len(b)), nil
}

func (f *Fake) Delete(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
	return nil
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	key, err := url.PathUnescape(strings.TrimPrefix(r.URL.EscapedPath(), prefix))
	if err != nil {
		http.Error(w, "bad key", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.requests = append(f.requests, Request{Method: r.Method, Key: key, ContentLength: r.ContentLength, Header: r.Header.Clone()})
	fail := 0
	if len(f.failNext) > 0 {
		fail, f.failNext = f.failNext[0], f.failNext[1:]
	}
	held := f.held
	f.mu.Unlock()
	if held != nil {
		select {
		case <-held:
		case <-r.Context().Done():
			return
		}
	}
	if fail != 0 {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(fail)
		return
	}
	switch r.Method {
	case http.MethodPut:
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		f.Put(key, b)
	case http.MethodGet:
		f.mu.Lock()
		b, ok := f.objects[key]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// Put stores (or replaces) an object directly.
func (f *Fake) Put(key string, b []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = b
}

// Get returns an object's bytes.
func (f *Fake) Get(key string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[key]
	return b, ok
}

// Keys lists the stored keys in order.
func (f *Fake) Keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	keys := make([]string, 0, len(f.objects))
	for k := range f.objects {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Requests returns the HTTP requests served so far.
func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// Presigned returns the keys a URL was issued for, in order.
func (f *Fake) Presigned() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.presigns)
}

// FailNext makes the next HTTP requests answer these statuses, one each.
func (f *Fake) FailNext(status ...int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failNext = append(f.failNext, status...)
}

// Hold makes every request wait, before it is served, until release is called or its client
// goes away. release may be called more than once.
func (f *Fake) Hold() (release func()) {
	ch := make(chan struct{})
	f.mu.Lock()
	f.held = ch
	f.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			if f.held == ch {
				f.held = nil
			}
			f.mu.Unlock()
			close(ch)
		})
	}
}

// S3 returns a store on a new bucket of the S3-compatible service named by MZ_TEST_S3_ENDPOINT
// (scripts/testdb.sh starts one). Without that variable the test is skipped, unless
// MZ_REQUIRE_S3=1, which scripts/dev.sh sets while the service runs.
func S3(t testing.TB) *objects.S3 {
	t.Helper()
	endpoint := os.Getenv("MZ_TEST_S3_ENDPOINT")
	if endpoint == "" {
		if os.Getenv("MZ_REQUIRE_S3") == "1" {
			t.Fatal("MZ_REQUIRE_S3=1 but MZ_TEST_S3_ENDPOINT is not set")
		}
		t.Skip("MZ_TEST_S3_ENDPOINT is not set; run scripts/testdb.sh start, then the tests through scripts/dev.sh")
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	s, err := objects.NewS3(context.Background(), objects.S3Options{Endpoint: endpoint, Bucket: "t-" + hex.EncodeToString(b), Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureBucket(context.Background()); err != nil {
		t.Fatalf("test bucket: %v", err)
	}
	return s
}

// Upload streams r into key and returns its size, as the S3 store's Upload does.
func (f *Fake) Upload(_ context.Context, key string, r io.Reader) (int64, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	f.Put(key, b)
	return int64(len(b)), nil
}
