// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

var inputNames = []string{"url", "method", "body", "contentType", "headers", "statusCode", "returnContent", "dest", "creates", "removes",
	"followRedirects", "maximumRedirection", "urlTimeout", "urlUsername", "urlPassword", "forceBasicAuth", "httpAgent", "useProxy",
	"proxyUrl", "proxyUsername", "proxyPassword", "validateCerts", "clientCert"}

var writes []string

func init() {
	writeFile = func(p string, d []byte) error {
		writes = append(writes, p)
		return textfile.Write(p, d)
	}
}

func setInputs(t testing.TB, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
	t.Setenv("MZ_TEMP", t.TempDir())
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

// server answers /json, /text, /big, /created and /redirect, and keeps the last request of each method.
type server struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
	last map[string]*http.Request
	body map[string]string
}

func newServer(t testing.TB) *server {
	s := &server{hits: map[string]int{}, last: map[string]*http.Request{}, body: map[string]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.hits[r.Method]++
		s.last[r.Method], s.body[r.Method] = r, string(b)
		s.mu.Unlock()
		switch r.URL.Path {
		case "/json":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Write([]byte(`{"name": "mz", "list": [1, 2]}`))
		case "/bigjson":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"a":"` + strings.Repeat("x", 40<<10) + `"}`))
		case "/big":
			w.Write([]byte(strings.Repeat("y", 40<<10)))
		case "/binary":
			w.Write([]byte{0xff, 0xfe, 0})
		case "/created":
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte("made " + r.Method + " " + string(b)))
		case "/redirect":
			http.Redirect(w, r, "/json", http.StatusFound)
		case "/missing":
			http.Error(w, "no such thing", http.StatusNotFound)
		default:
			w.Write([]byte("text answer"))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) count(m string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[m]
}

func (s *server) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.hits {
		n += c
	}
	return n
}

func TestGetJSON(t *testing.T) {
	s := newServer(t)
	res := runWith(t, map[string]string{"url": s.URL + "/json", "returnContent": "true"}, false)
	if res.err != nil || res.changed {
		t.Fatalf("%+v", res)
	}
	if _, ok := res.out["content"]; ok || res.out["status"] != "200" || res.out["json"] != `{"name":"mz","list":[1,2]}` ||
		res.out["elapsed"] == "" || res.out["location"] != "" {
		t.Errorf("outputs %v", res.out)
	}
	if b, err := os.ReadFile(res.out["resultFile"]); err != nil || string(b) != `{"name":"mz","list":[1,2]}` {
		t.Errorf("resultFile %q %v", b, err)
	}
	// Without returnContent the answer is not an output.
	res = runWith(t, map[string]string{"url": s.URL + "/json"}, false)
	if res.err != nil || res.out["content"] != "" || res.out["json"] != "" || res.out["status"] != "200" {
		t.Errorf("no returnContent: %+v", res)
	}
	// A text answer sets no json.
	res = runWith(t, map[string]string{"url": s.URL + "/text", "returnContent": "true"}, true)
	if res.err != nil || res.out["content"] != "text answer" || res.out["json"] != "" || res.out["resultFile"] != "" {
		t.Errorf("text: %+v", res)
	}
}

func TestLargeAnswers(t *testing.T) {
	s := newServer(t)
	res := runWith(t, map[string]string{"url": s.URL + "/big", "returnContent": "true"}, false)
	if _, ok := res.out["content"]; res.err != nil || ok || !strings.Contains(res.log, "over the") {
		t.Errorf("big text: %+v", res.out)
	}
	res = runWith(t, map[string]string{"url": s.URL + "/bigjson", "returnContent": "true"}, false)
	if _, ok := res.out["json"]; res.err != nil || ok || res.out["resultFile"] == "" {
		t.Errorf("big json: %v", res.out)
	}
	if b, _ := os.ReadFile(res.out["resultFile"]); len(b) < 40<<10 || len(b) > infoout.JSONMax*4 {
		t.Errorf("resultFile holds %d bytes", len(b))
	}
	res = runWith(t, map[string]string{"url": s.URL + "/binary", "returnContent": "true"}, false)
	if _, ok := res.out["content"]; res.err != nil || ok || !strings.Contains(res.log, "not UTF-8") {
		t.Errorf("binary: %+v", res)
	}
}

func TestPost(t *testing.T) {
	s := newServer(t)
	in := map[string]string{"url": s.URL + "/created", "method": "post", "body": `  {"a": 1}` + "\n", "contentType": "application/json",
		"statusCode": "200, 201", "returnContent": "true"}
	res := runWith(t, in, true)
	if res.err != nil || !res.changed || s.requests() != 0 || !strings.Contains(res.log, "Would send POST "+s.URL+"/created") {
		t.Fatalf("checkOnly: %+v", res)
	}
	res = runWith(t, in, false)
	if res.err != nil || !res.changed || res.out["status"] != "201" || res.out["content"] != `made POST   {"a": 1}` {
		t.Fatalf("POST: %+v", res)
	}
	if ct := s.last["POST"].Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type %q", ct)
	}
	// A status not in statusCode fails, with the outputs set.
	in["statusCode"] = "200"
	res = runWith(t, in, false)
	if res.err == nil || res.out["status"] != "201" || res.out["content"] == "" || !res.changed {
		t.Errorf("unexpected status: %+v", res)
	}
	res = runWith(t, map[string]string{"url": s.URL + "/missing"}, false)
	if res.err == nil || !strings.Contains(res.err.Error(), "404") || res.out["status"] != "404" || res.changed {
		t.Errorf("404: %+v", res)
	}
	for _, m := range []string{"HEAD", "OPTIONS", "TRACE"} {
		if res = runWith(t, map[string]string{"url": s.URL + "/text", "method": m}, true); res.err != nil || res.changed || s.count(m) != 1 {
			t.Errorf("%s in checkOnly: %+v", m, res)
		}
	}
	if res = runWith(t, map[string]string{"url": s.URL + "/text", "method": "delete"}, false); res.err != nil || !res.changed || s.count("DELETE") != 1 {
		t.Errorf("DELETE: %+v", res)
	}
}

func TestCreatesRemoves(t *testing.T) {
	s := newServer(t)
	dir := t.TempDir()
	there, gone := filepath.Join(dir, "there"), filepath.Join(dir, "gone")
	os.WriteFile(there, nil, 0o644)
	for _, in := range []map[string]string{{"creates": there}, {"removes": gone}} {
		in["url"], in["method"] = s.URL+"/created", "POST"
		if res := runWith(t, in, false); res.err != nil || res.changed || s.requests() != 0 {
			t.Errorf("%v: %+v", in, res)
		}
	}
	for _, in := range []map[string]string{{"creates": gone}, {"removes": there}} {
		in["url"], in["method"], in["statusCode"] = s.URL+"/created", "POST", "201"
		if res := runWith(t, in, false); res.err != nil || !res.changed {
			t.Errorf("%v: %+v", in, res)
		}
	}
	if s.count("POST") != 2 {
		t.Errorf("%d POSTs", s.count("POST"))
	}
}

func TestDest(t *testing.T) {
	s := newServer(t)
	dest := filepath.Join(t.TempDir(), "answer.json")
	in := map[string]string{"url": s.URL + "/json", "dest": dest}
	writes = nil
	res := runWith(t, in, true)
	if _, err := os.Stat(dest); res.err != nil || !res.changed || err == nil || len(writes) != 0 || !strings.Contains(res.log, "Would save") {
		t.Fatalf("checkOnly: %+v", res)
	}
	if res = runWith(t, in, false); res.err != nil || !res.changed {
		t.Fatalf("write: %+v", res)
	}
	if b, _ := os.ReadFile(dest); string(b) != `{"name": "mz", "list": [1, 2]}` {
		t.Errorf("dest %q", b)
	}
	if res = runWith(t, in, false); res.err != nil || res.changed || len(writes) != 1 {
		t.Fatalf("second run: %+v", res)
	}
	// A changed answer replaces the file through textfile.Write, which keeps its mode.
	os.Chmod(dest, 0o600)
	in["url"] = s.URL + "/text"
	if res = runWith(t, in, false); res.err != nil || !res.changed || len(writes) != 2 {
		t.Fatalf("replace: %+v", res)
	}
	if fi, _ := os.Stat(dest); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// A failed request writes nothing.
	in["url"] = s.URL + "/missing"
	if res = runWith(t, in, false); res.err == nil || len(writes) != 2 {
		t.Errorf("404 with dest: %+v", res)
	}
}

func TestRedirectsAndHeaders(t *testing.T) {
	s := newServer(t)
	res := runWith(t, map[string]string{"url": s.URL + "/redirect", "followRedirects": "none", "statusCode": "302"}, false)
	if res.err != nil || res.out["status"] != "302" || res.out["location"] != "/json" {
		t.Errorf("not followed: %+v", res)
	}
	res = runWith(t, map[string]string{"url": s.URL + "/redirect", "returnContent": "true"}, false)
	if res.err != nil || res.out["status"] != "200" || res.out["json"] == "" {
		t.Errorf("followed: %+v", res)
	}
	res = runWith(t, map[string]string{"url": s.URL + "/text", "headers": "X-One: 1\nAuthorization: Bearer tok", "httpAgent": "mz/2",
		"urlUsername": "joe", "urlPassword": "pw;1", "forceBasicAuth": "true"}, false)
	h := s.last["GET"].Header
	if res.err != nil || h.Get("X-One") != "1" || h.Get("User-Agent") != "mz/2" {
		t.Errorf("headers %v: %+v", h, res)
	}
	if u, p, ok := s.last["GET"].BasicAuth(); !ok || u != "joe" || p != "pw;1" {
		t.Errorf("basic auth %q %q", u, p)
	}
	if !strings.HasPrefix(res.log, "##mz[task.setsecret]pw%3B1\n") {
		t.Errorf("the password is not masked first: %q", res.log)
	}
}
