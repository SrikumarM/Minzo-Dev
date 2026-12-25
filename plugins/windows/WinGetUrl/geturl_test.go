// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

var inputNames = []string{"url", "dest", "force", "checksum", "checksumAlgorithm", "checksumUrl", "urlMethod", "urlTimeout",
	"urlUsername", "urlPassword", "forceBasicAuth", "headers", "httpAgent", "followRedirects", "maximumRedirection", "useProxy",
	"proxyUrl", "proxyUsername", "proxyPassword", "validateCerts", "clientCert"}

// writes are the files writeFile was called for.
var writes []string

func init() {
	writeFile = func(p string, src io.Reader) error {
		writes = append(writes, p)
		return textfile.WriteFrom(p, src)
	}
}

func setInputs(t testing.TB, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
}

type result struct {
	log     string
	changed bool
	err     error
	out     map[string]string
}

func runWith(t *testing.T, in map[string]string, checkOnly bool) result {
	t.Helper()
	setInputs(t, in)
	var buf bytes.Buffer
	task.Out = &buf
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	return result{buf.String(), r.Changed, err, outputs(buf.String())}
}

// outputs reads the output variables a run set.
func outputs(log string) map[string]string {
	un := strings.NewReplacer("%0D", "\r", "%0A", "\n", "%3B", ";", "%5D", "]", "%25", "%")
	out := map[string]string{}
	for _, l := range strings.Split(log, "\n") {
		if rest, ok := strings.CutPrefix(l, "##mz[task.setvariable variable="); ok {
			name, value, _ := strings.Cut(rest, ";isOutput=true]")
			out[name] = un.Replace(value)
		}
	}
	return out
}

// server serves files by path and counts requests by method.
type server struct {
	*httptest.Server
	mu      sync.Mutex
	files   map[string]string
	hits    map[string]int // by method
	header  map[string]http.Header
	lastMod time.Time
}

func newServer(t *testing.T) *server {
	s := &server{files: map[string]string{"/file.bin": "first content\n"}, hits: map[string]int{}, header: map[string]http.Header{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.hits[r.Method]++
		s.header[r.URL.Path] = r.Header.Clone()
		switch {
		case r.URL.Path == "/redirect":
			http.Redirect(w, r, "/file.bin", http.StatusFound)
			return
		case r.URL.Path == "/redirect2":
			http.Redirect(w, r, "/redirect", http.StatusFound)
			return
		case r.URL.Path == "/nohead" && r.Method == http.MethodHead:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		case r.URL.Path == "/auth":
			if u, p, ok := r.BasicAuth(); !ok || u != "joe" || p != " p@ss;word " {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		case r.URL.Path == "/disposition":
			w.Header().Set("Content-Disposition", `attachment; filename="`+r.URL.Query().Get("name")+`"`)
		}
		body, ok := s.files[r.URL.Path]
		if r.URL.Path == "/nohead" || r.URL.Path == "/auth" || r.URL.Path == "/disposition" {
			body, ok = s.files["/file.bin"], true
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		if !s.lastMod.IsZero() {
			w.Header().Set("Last-Modified", s.lastMod.UTC().Format(http.TimeFormat))
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[method]
}

func (s *server) set(path, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[path] = body
}

func sha1hex(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

func sha256hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestDownload(t *testing.T) {
	s := newServer(t)
	dest := filepath.Join(t.TempDir(), "out.bin")
	in := map[string]string{"url": s.URL + "/file.bin", "dest": dest}
	writes = nil

	res := runWith(t, in, true)
	if res.err != nil || !res.changed || !strings.Contains(res.log, "Would save") || len(writes) != 0 {
		t.Fatalf("checkOnly: %+v writes %v", res, writes)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("checkOnly created the file")
	}

	res = runWith(t, in, false)
	b, _ := os.ReadFile(dest)
	if res.err != nil || !res.changed || string(b) != "first content\n" {
		t.Fatalf("download: %+v, file %q", res, b)
	}
	want := map[string]string{"dest": dest, "statusCode": "200", "size": "14", "url": s.URL + "/file.bin",
		"checksumSrc": sha1hex("first content\n"), "checksumDest": sha1hex("first content\n")}
	for k, v := range want {
		if res.out[k] != v {
			t.Errorf("output %s = %q, want %q", k, res.out[k], v)
		}
	}

	res = runWith(t, in, false)
	if res.err != nil || res.changed || len(writes) != 1 {
		t.Fatalf("second run: %+v writes %v", res, writes)
	}

	// A changed file is replaced and keeps its mode, as textfile.Write places it.
	os.Chmod(dest, 0o640)
	s.set("/file.bin", "second content\n")
	if res = runWith(t, in, true); res.err != nil || !res.changed || len(writes) != 1 {
		t.Fatalf("checkOnly replace: %+v", res)
	}
	if res = runWith(t, in, false); res.err != nil || !res.changed || len(writes) != 2 {
		t.Fatalf("replace: %+v", res)
	}
	b, _ = os.ReadFile(dest)
	fi, _ := os.Stat(dest)
	if string(b) != "second content\n" || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o640 {
		t.Errorf("replaced file %q mode %v", b, fi.Mode())
	}
}

func TestSymlinkDestKept(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a privilege on Windows")
	}
	s := newServer(t)
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real.bin"), filepath.Join(dir, "link.bin")
	os.WriteFile(real, []byte("old"), 0o644)
	os.Symlink(real, link)
	if res := runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": link}, false); res.err != nil || !res.changed {
		t.Fatalf("%+v", res)
	}
	fi, _ := os.Lstat(link)
	b, _ := os.ReadFile(real)
	if fi.Mode()&os.ModeSymlink == 0 || string(b) != "first content\n" {
		t.Errorf("link %v, target %q", fi.Mode(), b)
	}
}

func TestChecksum(t *testing.T) {
	s := newServer(t)
	body := "first content\n"
	dir := t.TempDir()
	dest := filepath.Join(dir, "out.bin")
	writes = nil

	// A file that already matches is kept without a request.
	os.WriteFile(dest, []byte(body), 0o644)
	res := runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "checksum": "sha256:" + sha256hex(body)}, false)
	if res.err != nil || res.changed || s.count("GET") != 0 || res.out["checksumDest"] != sha256hex(body) {
		t.Fatalf("matching file: %+v, %d requests", res, s.count("GET"))
	}

	// A file that does not match is downloaded; the bare hex takes checksumAlgorithm.
	os.WriteFile(dest, []byte("other"), 0o644)
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "checksum": sha256hex(body), "checksumAlgorithm": "sha256"}, false)
	if b, _ := os.ReadFile(dest); res.err != nil || !res.changed || string(b) != body || res.out["checksumSrc"] != sha256hex(body) {
		t.Fatalf("mismatching file: %+v", res)
	}

	// A download with another checksum fails and leaves the old file.
	os.WriteFile(dest, []byte("other"), 0o644)
	writes = nil
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "checksum": "md5:" + strings.Repeat("0", 32)}, false)
	if b, _ := os.ReadFile(dest); res.err == nil || !strings.Contains(res.err.Error(), "left as it was") || string(b) != "other" || len(writes) != 0 {
		t.Fatalf("wrong checksum: %+v, file %q", res, b)
	}

	// checksumUrl: the file is listed by the URL's last part.
	s.set("/SHA256SUMS", sha256hex("x")+"  other.bin\n"+sha256hex(body)+" *file.bin\n")
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "checksumUrl": s.URL + "/SHA256SUMS", "checksumAlgorithm": "sha256"}, false)
	if res.err != nil || !res.changed || res.out["checksumDest"] != sha256hex(body) {
		t.Fatalf("checksumUrl: %+v", res)
	}
	s.set("/SHA256SUMS", sha256hex("x")+"  other.bin\n")
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "checksumUrl": s.URL + "/SHA256SUMS", "checksumAlgorithm": "sha256"}, false)
	if res.err == nil || !strings.Contains(res.err.Error(), `"file.bin"`) {
		t.Fatalf("checksumUrl without the file: %+v", res)
	}
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "checksumUrl": s.URL + "/missing"}, false)
	if res.err == nil || !strings.Contains(res.err.Error(), "404") {
		t.Fatalf("checksumUrl 404: %+v", res)
	}
}

func TestChecksumURLOtherHostGetsNoCredentials(t *testing.T) {
	s, other := newServer(t), newServer(t)
	body := "first content\n"
	other.set("/sums", sha1hex(body)+"  auth\n")
	s.set("/sums", sha1hex(body)+"  auth\n")
	dest := filepath.Join(t.TempDir(), "out.bin")
	in := map[string]string{"url": s.URL + "/auth", "dest": dest, "urlUsername": "joe", "urlPassword": " p@ss;word ", "forceBasicAuth": "true",
		"checksumUrl": other.URL + "/sums", "headers": "Cookie: a=b\nX-Keep: 1"}
	if res := runWith(t, in, false); res.err != nil || !res.changed {
		t.Fatalf("%+v", res)
	}
	if h := other.header["/sums"]; h.Get("Authorization") != "" || h.Get("Cookie") != "" || h.Get("X-Keep") != "1" {
		t.Errorf("the checksum host got %v", h)
	}
	// On the same host, they are sent.
	in["checksumUrl"] = s.URL + "/sums"
	if res := runWith(t, in, false); res.err != nil {
		t.Fatalf("%+v", res)
	}
	if h := s.header["/sums"]; h.Get("Authorization") == "" || h.Get("Cookie") != "a=b" {
		t.Errorf("the same host got %v", h)
	}
	// An Authorization header line is kept from another host too.
	in["checksumUrl"], in["headers"], in["urlUsername"], in["urlPassword"], in["forceBasicAuth"] = other.URL+"/sums", "Authorization: Bearer tok", "", "", ""
	in["url"] = s.URL + "/file.bin"
	other.set("/sums", sha1hex(body)+"  file.bin\n")
	os.Remove(dest) // else the matching file is kept without a download
	if res := runWith(t, in, false); res.err != nil {
		t.Fatalf("%+v", res)
	}
	if a := other.header["/sums"].Get("Authorization"); a != "" {
		t.Errorf("the checksum host got the Authorization header %q", a)
	}
	if a := s.header["/file.bin"].Get("Authorization"); a != "Bearer tok" {
		t.Errorf("the download got Authorization %q", a)
	}
}

func TestForceFalse(t *testing.T) {
	s := newServer(t)
	dir := t.TempDir()
	dest := filepath.Join(dir, "out.bin")
	os.WriteFile(dest, []byte("local copy"), 0o644)
	now := time.Now()
	os.Chtimes(dest, now, now)

	s.lastMod = now.Add(-time.Hour)
	res := runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "force": "false"}, false)
	if b, _ := os.ReadFile(dest); res.err != nil || res.changed || s.count("GET") != 0 || s.count("HEAD") != 1 || string(b) != "local copy" {
		t.Fatalf("older on the server: %+v, GET %d HEAD %d", res, s.count("GET"), s.count("HEAD"))
	}
	if res.out["checksumDest"] != sha1hex("local copy") || res.out["statusCode"] != "200" {
		t.Errorf("outputs %v", res.out)
	}

	s.lastMod = now.Add(time.Hour)
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "force": "false"}, false)
	if b, _ := os.ReadFile(dest); res.err != nil || !res.changed || string(b) != "first content\n" {
		t.Fatalf("newer on the server: %+v", res)
	}

	// No Last-Modified, or a server that refuses HEAD: downloaded and compared.
	s.lastMod = time.Time{}
	res = runWith(t, map[string]string{"url": s.URL + "/nohead", "dest": dest, "force": "false"}, false)
	if res.err != nil || res.changed || !strings.Contains(res.log, "HEAD request") {
		t.Fatalf("no HEAD: %+v", res)
	}
	get := s.count("GET")
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "force": "false"}, false)
	if res.err != nil || res.changed || s.count("GET") != get+1 {
		t.Fatalf("no Last-Modified: %+v", res)
	}

	// A missing file needs no HEAD.
	head := s.count("HEAD")
	if res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": filepath.Join(dir, "new.bin"), "force": "false"}, false); res.err != nil || !res.changed || s.count("HEAD") != head {
		t.Fatalf("missing file: %+v", res)
	}

	// A folder: the HEAD answer names the file.
	s.lastMod = now.Add(-time.Hour)
	os.WriteFile(filepath.Join(dir, "file.bin"), []byte("kept"), 0o644)
	os.Chtimes(filepath.Join(dir, "file.bin"), now, now)
	get = s.count("GET")
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dir, "force": "false"}, false)
	if res.err != nil || res.changed || s.count("GET") != get || res.out["dest"] != filepath.Join(dir, "file.bin") {
		t.Fatalf("folder: %+v", res)
	}
}

func TestFolderDest(t *testing.T) {
	s := newServer(t)
	dir := t.TempDir()
	res := runWith(t, map[string]string{"url": s.URL + "/disposition?name=named.txt", "dest": dir}, false)
	if b, _ := os.ReadFile(filepath.Join(dir, "named.txt")); res.err != nil || !res.changed || string(b) != "first content\n" {
		t.Fatalf("Content-Disposition: %+v", res)
	}
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dir}, false)
	if res.err != nil || !res.changed || res.out["dest"] != filepath.Join(dir, "file.bin") {
		t.Fatalf("URL name: %+v", res)
	}
	writes = nil
	for _, name := range []string{"CON", "nul.txt", "..", "a:b", "x/../y", "x/y"} {
		res = runWith(t, map[string]string{"url": s.URL + "/disposition?name=" + name, "dest": dir}, false)
		if res.err == nil || len(writes) != 0 {
			t.Errorf("server name %q: %+v", name, res)
		}
	}
}

func TestStatusAndRedirects(t *testing.T) {
	s := newServer(t)
	dest := filepath.Join(t.TempDir(), "out.bin")
	res := runWith(t, map[string]string{"url": s.URL + "/missing", "dest": dest}, false)
	if res.err == nil || res.out["statusCode"] != "404" || res.changed {
		t.Fatalf("404: %+v", res)
	}
	res = runWith(t, map[string]string{"url": s.URL + "/redirect", "dest": dest}, false)
	if res.err != nil || res.out["url"] != s.URL+"/file.bin" {
		t.Fatalf("redirect: %+v", res)
	}
	for _, in := range []map[string]string{{"followRedirects": "none"}, {"maximumRedirection": "0"}} {
		in["url"], in["dest"] = s.URL+"/redirect", dest
		if res = runWith(t, in, false); res.err == nil || res.out["statusCode"] != "302" {
			t.Errorf("%v: %+v", in, res)
		}
	}
	res = runWith(t, map[string]string{"url": s.URL + "/redirect2", "dest": dest, "maximumRedirection": "1"}, false)
	if res.err == nil || !strings.Contains(res.err.Error(), "stopped after 1") {
		t.Errorf("redirect limit: %+v", res)
	}
	// A POST is not redirected with the default safe policy.
	res = runWith(t, map[string]string{"url": s.URL + "/redirect", "dest": dest, "urlMethod": "post"}, false)
	if res.err == nil || res.out["statusCode"] != "302" {
		t.Errorf("POST redirect: %+v", res)
	}
	if res = runWith(t, map[string]string{"url": s.URL + "/redirect", "dest": dest, "urlMethod": "POST", "followRedirects": "all"}, false); res.err != nil {
		t.Errorf("POST redirect all: %+v", res)
	}
}

func TestAuthHeadersAndSecrets(t *testing.T) {
	s := newServer(t)
	dest := filepath.Join(t.TempDir(), "out.bin")
	in := map[string]string{"url": s.URL + "/auth", "dest": dest, "urlUsername": "joe", "urlPassword": " p@ss;word ", "forceBasicAuth": "true",
		"headers": "X-Test: one\nAccept: application/octet-stream", "httpAgent": "mz-agent/1"}
	res := runWith(t, in, false)
	if res.err != nil || !res.changed {
		t.Fatalf("%+v", res)
	}
	h := s.header["/auth"]
	if h.Get("X-Test") != "one" || h.Get("Accept") != "application/octet-stream" || h.Get("User-Agent") != "mz-agent/1" {
		t.Errorf("headers %v", h)
	}
	if !strings.HasPrefix(res.log, "##mz[task.setsecret] p@ss%3Bword \n") {
		t.Errorf("the password is not masked first: %q", res.log)
	}
	if strings.Count(res.log, "p@ss") != 1 {
		t.Errorf("the password shows in the log: %q", res.log)
	}

	// A password in the URL is masked, and kept out of the url output.
	u := strings.Replace(s.URL, "http://", "http://joe:%20p%40ss%3Bword%20@", 1) + "/auth"
	res = runWith(t, map[string]string{"url": u, "dest": dest, "forceBasicAuth": "false"}, false)
	if !strings.HasPrefix(res.log, "##mz[task.setsecret] p@ss%3Bword \n") || strings.Count(res.log, "p@ss") != 1 {
		t.Errorf("URL password: %+v", res)
	}
	// Without forceBasicAuth the server's 403 is not a 401 challenge, so the request fails: no credentials leak in the error.
	if res.err == nil || strings.Contains(res.err.Error(), "p@ss") || strings.Contains(res.err.Error(), "%40") {
		t.Errorf("error %v", res.err)
	}
}

func TestMethod(t *testing.T) {
	s := newServer(t)
	dest := filepath.Join(t.TempDir(), "out.bin")
	res := runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "urlMethod": "POST"}, true)
	if res.err != nil || !res.changed || s.count("POST") != 0 || !strings.Contains(res.log, "Would download") {
		t.Fatalf("checkOnly POST: %+v", res)
	}
	res = runWith(t, map[string]string{"url": s.URL + "/file.bin", "dest": dest, "urlMethod": "post"}, false)
	if res.err != nil || !res.changed || s.count("POST") != 1 {
		t.Fatalf("POST: %+v", res)
	}
}

func TestTLS(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("tls")) }))
	defer s.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	if res := runWith(t, map[string]string{"url": s.URL + "/x", "dest": dest}, false); res.err == nil || !strings.Contains(res.err.Error(), "certificate") {
		t.Errorf("an unknown certificate is accepted: %v", res.err)
	}
	if res := runWith(t, map[string]string{"url": s.URL + "/x", "dest": dest, "validateCerts": "false"}, false); res.err != nil || !res.changed {
		t.Errorf("validateCerts false: %+v", res)
	}
	res := runWith(t, map[string]string{"url": s.URL + "/x", "dest": dest, "validateCerts": "false", "clientCert": filepath.Join(t.TempDir(), "missing.pem")}, false)
	if res.err == nil || !strings.Contains(res.err.Error(), "client certificate") {
		t.Errorf("a missing client certificate: %+v", res)
	}
}

func TestProxy(t *testing.T) {
	var got *http.Request
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Write([]byte("via proxy"))
	}))
	defer proxy.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	in := map[string]string{"url": "http://download.invalid/file.bin", "dest": dest, "proxyUrl": proxy.URL, "proxyUsername": "pu", "proxyPassword": "pp"}
	res := runWith(t, in, false)
	if b, _ := os.ReadFile(dest); res.err != nil || string(b) != "via proxy" || got == nil || got.URL.Host != "download.invalid" {
		t.Fatalf("%+v %v", res, got)
	}
	if a := got.Header.Get("Proxy-Authorization"); a != "Basic cHU6cHA=" {
		t.Errorf("Proxy-Authorization %q", a)
	}
	if !strings.Contains(res.log, "##mz[task.setsecret]pp\n") {
		t.Error("the proxy password is not masked")
	}
}

func TestTimeout(t *testing.T) {
	done := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-done:
		}
	}))
	defer s.Close()
	defer close(done)
	start := time.Now()
	res := runWith(t, map[string]string{"url": s.URL + "/slow", "dest": filepath.Join(t.TempDir(), "x"), "urlTimeout": "1"}, false)
	if res.err == nil || time.Since(start) > 4*time.Second {
		t.Errorf("timeout: %+v after %v", res, time.Since(start))
	}
}
