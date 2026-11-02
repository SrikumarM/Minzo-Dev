// SPDX-License-Identifier: Apache-2.0

package objects_test

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/objects/objectstest"
)

func TestFileKeyAndName(t *testing.T) {
	for _, name := range []string{"dev-build.zip", "a b.txt", "100%.bin", "ünï.tar.gz", "5.tar.gz"} {
		key := objects.FileKey("alpha", "app ci", 7, "drop", 3, name)
		if got, ok := objects.FileName(key); !ok || got != name {
			t.Errorf("FileName(%q) = %q, %v; want %q", key, got, ok, name)
		}
		if strings.Count(key, "/") != 5 {
			t.Errorf("key %q has %d separators, want 5", key, strings.Count(key, "/"))
		}
	}
	if n, ok := objects.FileName(objects.Key("alpha", "app ci", 7, "drop", 3)); ok {
		t.Errorf("an archive key reads as the file %q", n)
	}
	if _, ok := objects.FileName("cache/1/abc/3.tar.gz"); ok {
		t.Error("a cache key reads as a file")
	}
}

func TestCheckFileName(t *testing.T) {
	for _, ok := range []string{"dev-build.zip", "a b.txt", "ünï.bin", strings.Repeat("n", 255)} {
		if err := objects.CheckFileName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "a:b", "a*b", "a\tb", "a\x00b", "a\xffb", strings.Repeat("n", 256)} {
		if objects.CheckFileName(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// The S3 store signs the Content-Type of an upload and the Content-Disposition of a download.
func TestS3NamedURLs(t *testing.T) {
	s := objectstest.S3(t)
	var _ objects.NamedStore = s
	ctx := context.Background()
	key := objects.FileKey("alpha", "app", 7, "build", 3, "dev build.zip")
	body := []byte("PK")

	u, err := s.PresignPutAs(ctx, key, int64(len(body)), "application/zip", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code := put(t, u, body); code != http.StatusForbidden {
		t.Errorf("PUT without the signed Content-Type = %d, want 403", code)
	}
	req, _ := http.NewRequest(http.MethodPut, u, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/zip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT with the Content-Type = %d", resp.StatusCode)
	}

	g, err := s.PresignGetAs(ctx, key, "dev build.zip", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// The store signs the response override, so the browser saves the object under that name.
	pu, err := url.Parse(g)
	if err != nil {
		t.Fatal(err)
	}
	if cd := pu.Query().Get("response-content-disposition"); cd != `attachment; filename="dev build.zip"` {
		t.Errorf("response-content-disposition %q", cd)
	}
	if code, got := get(t, g); code != http.StatusOK || !bytes.Equal(got, body) {
		t.Fatalf("GET = %d %q", code, got)
	}
}
