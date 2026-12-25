// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

func quiet(t *testing.T) *bytes.Buffer {
	var log bytes.Buffer
	old := task.Out
	task.Out = &log
	t.Cleanup(func() { task.Out = old })
	return &log
}

// noTemp fails when a temporary file is left in dir.
func noTemp(t *testing.T, dir string) {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("left behind: %s", e.Name())
		}
	}
}

func TestDownload(t *testing.T) {
	quiet(t)
	hits := 0
	content := "new content"
	mux := http.NewServeMux()
	mux.HandleFunc("/files/app.tar.gz", func(w http.ResponseWriter, r *http.Request) { hits++; io.WriteString(w, content) })
	mux.HandleFunc("/cd", func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Disposition", r.URL.Query().Get("cd"))
		io.WriteString(w, content)
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/files/app.tar.gz", http.StatusFound)
	})
	mux.HandleFunc("/gone", func(w http.ResponseWriter, r *http.Request) { hits++; http.NotFound(w, r) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	is := func(want string) func(string) (bool, error) {
		return func(p string) (bool, error) {
			b, err := os.ReadFile(p)
			return string(b) == want, err
		}
	}

	t.Run("new file", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "out.bin")
		r := &task.Run{}
		file, resp, err := Download(r, srv.URL+"/files/app.tar.gz", dest, Options{}, nil)
		if err != nil || file != dest || !r.Changed || resp.StatusCode != 200 {
			t.Fatalf("file %q changed %v err %v", file, r.Changed, err)
		}
		if b, _ := os.ReadFile(dest); string(b) != content {
			t.Errorf("content %q", b)
		}
		fi, _ := os.Stat(dest)
		if fi.Mode().Perm()&0o044 == 0 && os.PathSeparator == '/' {
			t.Errorf("mode %v, want 0644", fi.Mode())
		}
		noTemp(t, dir)
	})
	t.Run("same content", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "out.bin")
		os.WriteFile(dest, []byte(content), 0o600)
		r := &task.Run{}
		hits = 0
		if _, _, err := Download(r, srv.URL+"/files/app.tar.gz", dest, Options{}, nil); err != nil || r.Changed || hits != 1 {
			t.Fatalf("changed %v hits %d err %v", r.Changed, hits, err)
		}
		noTemp(t, dir)
	})
	t.Run("replace keeps mode", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "out.bin")
		os.WriteFile(dest, []byte("old"), 0o600)
		r := &task.Run{}
		if _, _, err := Download(r, srv.URL+"/files/app.tar.gz", dest, Options{}, nil); err != nil || !r.Changed {
			t.Fatalf("changed %v err %v", r.Changed, err)
		}
		if b, _ := os.ReadFile(dest); string(b) != content {
			t.Errorf("content %q", b)
		}
		if fi, _ := os.Stat(dest); os.PathSeparator == '/' && fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", fi.Mode())
		}
		noTemp(t, dir)
	})
	t.Run("matching file makes no request", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "out.bin")
		os.WriteFile(dest, []byte("kept"), 0o644)
		r := &task.Run{}
		hits = 0
		file, resp, err := Download(r, srv.URL+"/files/app.tar.gz", dest, Options{}, is("kept"))
		if err != nil || r.Changed || hits != 0 || resp != nil || file != dest {
			t.Fatalf("changed %v hits %d err %v", r.Changed, hits, err)
		}
	})
	t.Run("checksum mismatch keeps the old file", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "out.bin")
		os.WriteFile(dest, []byte("old"), 0o644)
		r := &task.Run{}
		_, _, err := Download(r, srv.URL+"/files/app.tar.gz", dest, Options{}, is("something else"))
		if err == nil || !strings.Contains(err.Error(), "wanted checksum") || r.Changed {
			t.Fatalf("changed %v err %v", r.Changed, err)
		}
		if b, _ := os.ReadFile(dest); string(b) != "old" {
			t.Errorf("content %q", b)
		}
		noTemp(t, dir)
	})
	t.Run("checksum of the download matches", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "out.bin")
		os.WriteFile(dest, []byte("old"), 0o644)
		r := &task.Run{}
		if _, _, err := Download(r, srv.URL+"/files/app.tar.gz", dest, Options{}, is(content)); err != nil || !r.Changed {
			t.Fatalf("changed %v err %v", r.Changed, err)
		}
	})
	t.Run("checkOnly", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "out.bin")
		r := &task.Run{CheckOnly: true}
		if _, _, err := Download(r, srv.URL+"/files/app.tar.gz", dest, Options{}, nil); err != nil || !r.Changed {
			t.Fatalf("changed %v err %v", r.Changed, err)
		}
		if _, err := os.Stat(dest); err == nil {
			t.Error("checkOnly wrote the file")
		}
		noTemp(t, dir)
	})
	t.Run("bad status", func(t *testing.T) {
		dir := t.TempDir()
		_, resp, err := Download(&task.Run{}, srv.URL+"/gone", filepath.Join(dir, "x"), Options{}, nil)
		if err == nil || resp == nil || resp.StatusCode != 404 {
			t.Fatalf("err %v", err)
		}
		if ents, _ := os.ReadDir(dir); len(ents) != 0 {
			t.Errorf("files left: %v", ents)
		}
	})
	t.Run("folder", func(t *testing.T) {
		for _, c := range []struct{ path, want, err string }{
			{"/files/app.tar.gz", "app.tar.gz", ""},
			{"/moved", "app.tar.gz", ""},
			{"/cd?cd=" + url.QueryEscape(`attachment; filename="report.csv"`), "report.csv", ""},
			{"/cd?cd=" + url.QueryEscape(`attachment; filename*=UTF-8''r%C3%A9sum%C3%A9.txt`), "r\u00e9sum\u00e9.txt", ""},
			{"/cd?cd=" + url.QueryEscape(`attachment; filename="../../etc/passwd"`), "", "not a plain file name"},
			{"/cd?cd=" + url.QueryEscape(`attachment; filename="..\\x"`), "", "not a plain file name"},
			{"/cd?cd=" + url.QueryEscape(`attachment; filename="c:x"`), "", "not a plain file name"},
			{"/cd?cd=", "cd", ""},
		} {
			dir := t.TempDir()
			file, _, err := Download(&task.Run{}, srv.URL+c.path, dir, Options{}, nil)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Errorf("%s: err %v", c.path, err)
				}
				if ents, _ := os.ReadDir(dir); len(ents) != 0 {
					t.Errorf("%s: files left: %v", c.path, ents)
				}
				continue
			}
			if err != nil || file != filepath.Join(dir, c.want) {
				t.Errorf("%s: file %q err %v", c.path, file, err)
			}
			noTemp(t, dir)
		}
	})
}

func TestFileName(t *testing.T) {
	u := func(s string) *url.URL { x, _ := url.Parse(s); return x }
	for _, c := range []struct {
		cd, url, want string
	}{
		{"", "http://h/a/b.zip", "b.zip"},
		{"", "http://h/a/b%20c.zip?x=1", "b c.zip"},
		{`inline; filename=x.txt`, "http://h/a/b.zip", "x.txt"},
		{`attachment; filename="a b.txt"`, "http://h/", "a b.txt"},
		{`attachment`, "http://h/a/b.zip", "b.zip"},
		{`not a header;;`, "http://h/a/b.zip", "b.zip"},
		{"", "http://h/", ""},
		{"", "http://h", ""},
		{"", "http://h/a%2F..", ""},
		{"", "http://h/a%5Cb", ""},
		{`attachment; filename="a/b"`, "http://h/x", ""},
		{`attachment; filename="a..b"`, "http://h/x", ""},
		{`attachment; filename=".."`, "http://h/x", ""},
		{`attachment; filename="a` + "\x01" + `"`, "http://h/x", ""},
	} {
		got, err := FileName(c.cd, u(c.url))
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("FileName(%q, %q) = %q, %v; want %q", c.cd, c.url, got, err, c.want)
		}
	}
}

func FuzzFileName(f *testing.F) {
	for _, s := range []string{`attachment; filename="a.txt"`, `attachment; filename*=UTF-8''%2E%2E%2Fx`, `x; filename=".."`, ""} {
		f.Add(s, "/a/b")
	}
	f.Fuzz(func(t *testing.T, cd, p string) {
		name, err := FileName(cd, &url.URL{Path: p})
		if err != nil {
			return
		}
		if name == "" || name == "." || strings.ContainsAny(name, `/\:`) || strings.Contains(name, "..") || filepath.Base(name) != name {
			t.Errorf("FileName(%q, %q) = %q", cd, p, name)
		}
	})
}

// A Private download is saved as 0600, so a secret file is never readable by others before its caller sets
// the wanted mode; without it a new file is 0644 and a replaced one keeps its mode.
func TestDownloadPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix modes")
	}
	quiet(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.URL.Path) }))
	defer srv.Close()
	dir := t.TempDir()
	for _, c := range []struct {
		name, old string
		private   bool
		want      fs.FileMode
	}{{"new", "", false, 0o644}, {"new private", "", true, 0o600}, {"replaced", "x", false, 0o640}, {"replaced private", "x", true, 0o600}} {
		dest := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "-"))
		if c.old != "" {
			if err := os.WriteFile(dest, []byte(c.old), 0o640); err != nil {
				t.Fatal(err)
			}
			os.Chmod(dest, 0o640)
		}
		if _, _, err := Download(&task.Run{}, srv.URL+"/"+c.name, dest, Options{Private: c.private}, nil); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if fi, err := os.Stat(dest); err != nil || fi.Mode().Perm() != c.want {
			t.Errorf("%s: mode %v (%v), want %v", c.name, fi.Mode().Perm(), err, c.want)
		}
	}
}
