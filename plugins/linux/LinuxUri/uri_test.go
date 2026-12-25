// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

func TestGetJSON(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "cookie-value-1"})
		http.SetCookie(w, &http.Cookie{Name: "lang", Value: "en"})
		http.SetCookie(w, &http.Cookie{Name: "seven", Value: "1234567"})
		http.SetCookie(w, &http.Cookie{Name: "eight", Value: "12345678"})
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"a": 1, "b": [true]}`)
	})
	buf := inputs(t, map[string]string{"url": s.URL + "/items", "returnContent": "true"})
	changed, out, err := runTask(t, false)
	if err != nil || changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if out["status"] != "200" || out["content"] != `{"a": 1, "b": [true]}` || out["json"] != `{"a":1,"b":[true]}` ||
		out["redirected"] != "false" || out["url"] != s.URL+"/items" || out["cookies"] != `{"eight":"12345678","lang":"en","seven":"1234567","sid":"cookie-value-1"}` || out["elapsed"] != "0" {
		t.Errorf("outputs %v", out)
	}
	if data, err := os.ReadFile(out["resultFile"]); err != nil || string(data) != `{"a":1,"b":[true]}` {
		t.Errorf("resultFile %q, %v", data, err)
	}
	if !strings.Contains(buf.String(), "##mz[task.setsecret]cookie-value-1\n") || !strings.Contains(buf.String(), "##mz[task.setsecret]12345678\n") {
		t.Errorf("a cookie of 8 or more characters is not masked:\n%s", buf)
	}
	// A short value such as lang=en is no secret, and masking it would hide every "en" in the job log.
	if strings.Contains(buf.String(), "##mz[task.setsecret]en\n") || strings.Contains(buf.String(), "##mz[task.setsecret]1234567\n") {
		t.Errorf("a cookie shorter than 8 characters is masked:\n%s", buf)
	}
	if s.last().method != "GET" {
		t.Errorf("method %s", s.last().method)
	}
	// Without returnContent the body is neither read nor given.
	inputs(t, map[string]string{"url": s.URL})
	if _, out, err = runTask(t, false); err != nil || out["content"] != "" || out["json"] != "" || out["status"] != "200" {
		t.Errorf("outputs %v, %v", out, err)
	}
}

func TestPost(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		fmt.Fprint(w, "made")
	})
	in := map[string]string{"url": s.URL, "method": "post", "body": `{"x": 1}`, "bodyFormat": "json", "statusCode": "200, 201"}
	buf := inputs(t, in)
	changed, out, err := runTask(t, true)
	if err != nil || !changed || s.hits() != 0 || !strings.Contains(buf.String(), "Would send POST "+s.URL) {
		t.Fatalf("checkOnly: changed %v, err %v, %d requests\n%s", changed, err, s.hits(), buf)
	}
	if out["status"] != "" {
		t.Errorf("checkOnly outputs %v", out)
	}
	changed, out, err = runTask(t, false)
	if err != nil || !changed || out["status"] != "201" {
		t.Fatalf("changed %v, err %v, outputs %v", changed, err, out)
	}
	if got := s.last(); got.method != "POST" || got.body != `{"x": 1}` || got.header.Get("Content-Type") != "application/json" {
		t.Errorf("request %+v", got)
	}
	// A second identical POST is a change again, as the method says.
	if changed, _, err = runTask(t, false); !changed || err != nil {
		t.Errorf("second POST: changed %v, %v", changed, err)
	}
}

func TestBodies(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {})
	inputs(t, map[string]string{"url": s.URL, "method": "PUT", "bodyFormat": "form-urlencoded", "body": `{"a": "b c", "n": 2}`})
	if _, _, err := runTask(t, false); err != nil {
		t.Fatal(err)
	}
	if got := s.last(); got.body != "a=b+c&n=2" || got.header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Errorf("form %+v", got)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	os.WriteFile("body.txt", []byte("  from a file\n"), 0o644)
	for _, in := range []map[string]string{{"src": "body.txt"}, {"src": filepath.Join(dir, "body.txt"), "remoteSrc": "true"}} {
		in["url"], in["method"] = s.URL, "PATCH"
		inputs(t, in)
		if _, _, err := runTask(t, false); err != nil {
			t.Fatal(err)
		}
		if got := s.last(); got.body != "  from a file\n" || got.method != "PATCH" {
			t.Errorf("src %v: %+v", in, got)
		}
	}
}

func TestStatusMismatch(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		fmt.Fprint(w, "no such item")
	})
	dest := filepath.Join(t.TempDir(), "f")
	inputs(t, map[string]string{"url": s.URL + "/x", "returnContent": "true", "dest": dest})
	_, out, err := runTask(t, false)
	if err == nil || !strings.Contains(err.Error(), "404") || out["status"] != "404" || out["content"] != "no such item" {
		t.Fatalf("err %v, outputs %v", err, out)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Error("a failed response was saved")
	}
}

func TestRedirects(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/r" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		fmt.Fprint(w, r.Method)
	})
	for _, c := range []struct {
		method, policy, status string
		want                   string // status, redirected, last method
	}{
		{"GET", "", "", "200 true GET"},
		{"GET", "urllib2", "", "200 true GET"},
		{"GET", "none", "302", "302 false GET"},
		{"POST", "safe", "302", "302 false POST"},
		{"POST", "all", "", "200 true GET"},
		{"HEAD", "safe", "", "200 true HEAD"},
	} {
		inputs(t, map[string]string{"url": s.URL + "/r", "method": c.method, "followRedirects": c.policy, "statusCode": c.status})
		_, out, err := runTask(t, false)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		if got := out["status"] + " " + out["redirected"] + " " + s.last().method; got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
		if c.status == "302" && out["location"] != "/final" {
			t.Errorf("%+v: location %q", c, out["location"])
		}
	}
	inputs(t, map[string]string{"url": s.URL + "/r", "followRedirects": "none"})
	if _, _, err := runTask(t, false); err == nil || !strings.Contains(err.Error(), "302") {
		t.Errorf("a redirect not followed and not expected: %v", err)
	}
}

// unredirectedHeaders keeps headers off redirects, and no way of following sends the credentials to another host.
func TestRedirectHeadersAndCredentials(t *testing.T) {
	other := newServer(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "other") })
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/final", http.StatusTemporaryRedirect)
		case "/away":
			// Another host name, not only another port: Go's own redirects compare host names.
			http.Redirect(w, r, strings.Replace(other.URL, "127.0.0.1", "localhost", 1)+"/final", http.StatusFound)
		}
	})
	for _, strip := range []string{"", "X-Drop"} {
		in := map[string]string{"headers": "X-Drop: d\nX-Keep: k\nAuthorization: Bearer tok-123", "unredirectedHeaders": strip}
		in["url"] = s.URL + "/same"
		inputs(t, in)
		if _, _, err := runTask(t, false); err != nil {
			t.Fatal(err)
		}
		h := s.last().header
		if s.last().path != "/final" || h.Get("X-Keep") != "k" || (h.Get("X-Drop") == "") != (strip != "") || h.Get("Authorization") != "Bearer tok-123" {
			t.Errorf("strip %q, same host: %v %v", strip, s.last().path, h)
		}
		in["url"], in["urlUsername"], in["urlPassword"], in["forceBasicAuth"] = s.URL+"/away", "joe", "pw-456", "true"
		in["headers"] = "X-Drop: d\nAuthorization: Bearer tok-123\nCookie: c=1"
		inputs(t, in)
		if _, _, err := runTask(t, false); err != nil {
			t.Fatal(err)
		}
		if h := s.last().header; !strings.HasPrefix(h.Get("Authorization"), "Bearer") && !strings.HasPrefix(h.Get("Authorization"), "Basic") {
			t.Errorf("strip %q: the url's own host got no credentials: %v", strip, h)
		}
		if h := other.last().header; h.Get("Authorization") != "" || h.Get("Cookie") != "" || (h.Get("X-Drop") == "") != (strip != "") {
			t.Errorf("strip %q: the other host got %v", strip, h)
		}
	}
}

func TestDest(t *testing.T) {
	body := "v1"
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
	dir := t.TempDir()
	dest := filepath.Join(dir, "out.txt")
	inputs(t, map[string]string{"url": s.URL + "/name.json", "dest": dest, "mode": "0600"})
	if changed, _, err := runTask(t, true); err != nil || !changed {
		t.Fatalf("checkOnly: changed %v, err %v", changed, err)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("checkOnly saved the file")
	}
	if changed, _, err := runTask(t, false); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if data, _ := os.ReadFile(dest); string(data) != "v1" {
		t.Errorf("saved %q", data)
	}
	if fi, _ := os.Stat(dest); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if changed, _, err := runTask(t, false); err != nil || changed {
		t.Errorf("second run: changed %v, err %v", changed, err)
	}
	body = "v2"
	if changed, _, err := runTask(t, true); err != nil || !changed {
		t.Errorf("checkOnly with new content: changed %v, err %v", changed, err)
	}
	if data, _ := os.ReadFile(dest); string(data) != "v1" {
		t.Errorf("checkOnly wrote %q", data)
	}
	// A folder gets a file named after the URL.
	inputs(t, map[string]string{"url": s.URL + "/name.json?x=1", "dest": dir})
	if changed, _, err := runTask(t, false); err != nil || !changed {
		t.Fatalf("folder: changed %v, err %v", changed, err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "name.json")); string(data) != "v2" {
		t.Errorf("folder: saved %q", data)
	}
}

func TestGates(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {})
	t.Chdir(t.TempDir())
	os.WriteFile("here", nil, 0o644)
	for _, in := range []map[string]string{{"creates": "her*"}, {"removes": "gone"}, {"creates": "here", "removes": "here"}} {
		in["url"], in["method"] = s.URL, "DELETE"
		inputs(t, in)
		changed, _, err := runTask(t, false)
		if err != nil || changed || s.hits() != 0 {
			t.Errorf("%v: changed %v, err %v, %d requests", in, changed, err, s.hits())
		}
	}
	inputs(t, map[string]string{"url": s.URL, "method": "DELETE", "creates": "gone", "removes": "here"})
	if changed, _, err := runTask(t, false); err != nil || !changed || s.hits() != 1 {
		t.Errorf("open gates: changed %v, err %v, %d requests", changed, err, s.hits())
	}
}

func TestHeaderInputs(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {})
	inputs(t, map[string]string{"url": s.URL, "force": "true", "httpAgent": "mz-test/1", "decompress": "false"})
	if _, _, err := runTask(t, false); err != nil {
		t.Fatal(err)
	}
	h := s.last().header
	if h.Get("Cache-Control") != "no-cache" || h.Get("User-Agent") != "mz-test/1" || h.Get("Accept-Encoding") != "identity" {
		t.Errorf("headers %v", h)
	}
	inputs(t, map[string]string{"url": s.URL, "force": "true", "httpAgent": "mz-test/1", "headers": "Cache-Control: max-age=0\nUser-Agent: mine"})
	runTask(t, false)
	if h := s.last().header; h.Get("Cache-Control") != "max-age=0" || h.Get("User-Agent") != "mine" || h.Get("Accept-Encoding") != "gzip" {
		t.Errorf("headers given win: %v", h)
	}
}

// The password never reaches the log other than in its setsecret line, nor an error.
func TestSecrets(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "joe" || p != "pw-789" {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(500)
	})
	for _, in := range []map[string]string{
		{"url": s.URL, "urlUsername": "joe", "urlPassword": "pw-789"},
		{"url": strings.Replace(s.URL, "://", "://joe:pw-789@", 1)},
		{"url": s.URL, "headers": "X-Api-Key: pw-789"},
	} {
		buf := inputs(t, in)
		_, out, err := runTask(t, false)
		if err == nil || strings.Contains(err.Error(), "pw-789") || strings.Contains(out["url"], "pw-789") {
			t.Errorf("%v: err %v, outputs %v", in, err, out)
		}
		lines := strings.Split(buf.String(), "\n")
		if !strings.HasPrefix(lines[0], "##mz[task.setsecret]pw-789") || strings.Contains(strings.Join(lines[1:], "\n"), "pw-789") {
			t.Errorf("%v: log\n%s", in, buf)
		}
	}
}

func TestNetrc(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "nu" || p != "np-1" {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(401)
		}
	})
	buf := inputs(t, map[string]string{"url": s.URL})
	rc := filepath.Join(t.TempDir(), "netrc")
	os.WriteFile(rc, []byte("machine other login a password b\nmachine 127.0.0.1\n  login nu\n  password np-1\ndefault login d password dp\n"), 0o600)
	t.Setenv("NETRC", rc)
	if _, _, err := runTask(t, false); err != nil || !strings.Contains(buf.String(), "##mz[task.setsecret]np-1") {
		t.Errorf("err %v\n%s", err, buf)
	}
	t.Setenv("INPUT_USENETRC", "false")
	if _, _, err := runTask(t, false); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("useNetrc false: %v", err)
	}
}

func TestTLS(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "tls") }))
	defer s.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0o644)
	for in, ok := range map[string]bool{"": false, "validateCerts=false": true, "caPath": true} {
		m := map[string]string{"url": s.URL, "returnContent": "true"}
		switch in {
		case "validateCerts=false":
			m["validateCerts"] = "false"
		case "caPath":
			m["caPath"] = ca
		}
		inputs(t, m)
		_, out, err := runTask(t, false)
		if (err == nil) != ok || ok && out["content"] != "tls" {
			t.Errorf("%s: err %v, outputs %v", in, err, out)
		}
	}
}

func TestTimeout(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(1500 * time.Millisecond) })
	inputs(t, map[string]string{"url": s.URL, "timeout": "1"})
	start := time.Now()
	if _, _, err := runTask(t, false); err == nil || time.Since(start) > 1400*time.Millisecond {
		t.Errorf("err %v after %v", err, time.Since(start))
	}
}

func TestUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets are for Linux agents")
	}
	sock := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{}
	hs := httptest.NewUnstartedServer(s.wrap(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "via socket "+r.Host) }))
	hs.Listener.Close()
	hs.Listener = l
	hs.Start()
	defer hs.Close()
	saved := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = saved })
	inputs(t, map[string]string{"url": "http://docker/v1/info", "unixSocket": sock, "returnContent": "true"})
	_, out, err := runTask(t, false)
	if err != nil || out["content"] != "via socket docker" || s.last().path != "/v1/info" {
		t.Errorf("err %v, outputs %v", err, out)
	}
}

func TestClip(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, strings.Repeat("a\n", 20000)) })
	buf := inputs(t, map[string]string{"url": s.URL, "returnContent": "true"})
	_, out, err := runTask(t, false)
	if err != nil || len(task.Escape(out["content"])) > maxContent || len(out["content"]) < maxContent/4 || !strings.Contains(buf.String(), "first") {
		t.Errorf("err %v, content %d bytes", err, len(out["content"]))
	}
	if got, cut := clip("héllo", 3); got != "hé" || !cut {
		t.Errorf("clip %q %v", got, cut)
	}
}

// Cookies and a Location from the server can be as big as the headers Go accepts (1 MiB): over one logging
// command line or the job's output cap, so those outputs are left empty instead.
func TestBigHeaderOutputs(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		for i := range 20 {
			http.SetCookie(w, &http.Cookie{Name: fmt.Sprintf("c%d", i), Value: strings.Repeat("v", 3000)})
		}
		w.Header().Set("Location", "/"+strings.Repeat("l", 40000))
	})
	inputs(t, map[string]string{"url": s.URL})
	_, out, err := runTask(t, false)
	if err != nil || out["status"] != "200" || out["cookies"] != "" || out["location"] != "" {
		t.Errorf("err %v, status %q, cookies %d bytes, location %d bytes", err, out["status"], len(out["cookies"]), len(out["location"]))
	}
}
