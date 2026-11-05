// SPDX-License-Identifier: Apache-2.0

package objects_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/objects/objectstest"
)

func put(t *testing.T, u string, body []byte) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, u, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}

func get(t *testing.T, u string) (int, []byte) {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestS3(t *testing.T) {
	s := objectstest.S3(t)
	ctx := context.Background()
	key := objects.Key("alpha", "app ci", 7, "drop", 3)
	body := []byte("archive bytes")

	u, err := s.PresignPut(ctx, key, int64(len(body)), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code := put(t, u, append(body, 'x')); code != http.StatusForbidden {
		t.Errorf("PUT one byte longer than signed = %d, want 403", code)
	}
	if code := put(t, u, body); code != http.StatusOK {
		t.Fatalf("PUT = %d", code)
	}
	if n, err := s.Size(ctx, key); err != nil || n != int64(len(body)) {
		t.Fatalf("Size = %d, %v", n, err)
	}

	g, err := s.PresignGet(ctx, key, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, b := get(t, g); code != http.StatusOK || !bytes.Equal(b, body) {
		t.Fatalf("GET = %d %q", code, b)
	}
	bad, _ := url.Parse(g)
	q := bad.Query()
	q.Set("X-Amz-Signature", "0000000000000000000000000000000000000000000000000000000000000000")
	bad.RawQuery = q.Encode()
	if code, _ := get(t, bad.String()); code != http.StatusForbidden {
		t.Errorf("GET with a changed signature = %d, want 403", code)
	}

	short, err := s.PresignGet(ctx, key, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	if code, _ := get(t, short); code != http.StatusForbidden {
		t.Errorf("GET after expiry = %d, want 403", code)
	}

	if err := s.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Size(ctx, key); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("Size after delete = %v, want ErrNotFound", err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Errorf("Delete of a missing key = %v", err)
	}
}

func TestKey(t *testing.T) {
	if got, want := objects.Key("alpha", "a/b c", 12, "drop", 34), "alpha/a%2Fb%20c/12/drop/34.tar.gz"; got != want {
		t.Errorf("Key = %q, want %q", got, want)
	}
}

// TestUpload: a stream of several parts arrives whole; a stream that fails leaves no object.
func TestUpload(t *testing.T) {
	s := objectstest.S3(t)
	ctx := context.Background()
	data := bytes.Repeat([]byte("0123456789abcdef"), (8<<20)/16*2+100)
	n, err := s.Upload(ctx, "big", bytes.NewReader(data))
	if err != nil || n != int64(len(data)) {
		t.Fatalf("upload: %d %v", n, err)
	}
	r, err := s.Get(ctx, "big")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	r.Close()
	if !bytes.Equal(got, data) {
		t.Fatalf("read back %d bytes", len(got))
	}
	if n, err := s.Upload(ctx, "empty", bytes.NewReader(nil)); err != nil || n != 0 {
		t.Fatalf("empty: %d %v", n, err)
	}
	broken := io.MultiReader(bytes.NewReader(data[:100]), iotest{})
	if _, err := s.Upload(ctx, "broken", broken); err == nil {
		t.Fatal("a failed stream uploaded")
	}
	if _, err := s.Size(ctx, "broken"); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("broken object: %v", err)
	}
}

type iotest struct{}

func (iotest) Read([]byte) (int, error) { return 0, errors.New("dump failed") }
