// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: a bad input fails before any request and any write.
func TestInvalidInputs(t *testing.T) {
	s := newServer(t)
	tmp := t.TempDir()
	sep := string(os.PathSeparator)
	t.Setenv("MZ_TEMP", tmp)
	good := s.URL + "/created"
	base := func(kv ...string) map[string]string {
		m := map[string]string{"url": good, "method": "POST", "statusCode": "201", "dest": filepath.Join(tmp, "a.txt")}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"url missing", map[string]string{"method": "POST"}, "the input url is required"},
		{"url whitespace", base("url", " \t "), "the input url is required"},
		{"url newline only", base("url", "\r\n"), "the input url is required"},
		{"url relative", base("url", "/x"), "the input url"},
		{"url ftp", base("url", "ftp://h/x"), "the input url"},
		{"url no host", base("url", "https://"), "the input url"},
		{"url with a space", base("url", good+" x"), "the input url"},
		{"url with a new line", base("url", good+"\nx"), "the input url"},
		{"url bad escape", base("url", "http://h/%zz"), "the input url"},
		{"method with a space", base("method", "PO ST"), "the input method"},
		{"method with a new line", base("method", "GET\nX"), "the input method"},
		{"method with a colon", base("method", "GET:"), "the input method"},
		{"contentType bad", base("contentType", "json"), "the input contentType"},
		{"contentType new line", base("contentType", "text/plain\nX-A: 1"), "the input contentType"},
		{"contentType twice", base("contentType", "text/plain", "headers", "Content-Type: text/html"), "the input contentType"},
		{"statusCode word", base("statusCode", "ok"), "the input statusCode"},
		{"statusCode negative", base("statusCode", "-1"), "the input statusCode"},
		{"statusCode 99", base("statusCode", "99"), "the input statusCode"},
		{"statusCode 600", base("statusCode", "200, 600"), "the input statusCode"},
		{"statusCode huge", base("statusCode", "99999999999999999999"), "the input statusCode"},
		{"returnContent yes", base("returnContent", "yes"), "the input returnContent"},
		{"dest relative", base("dest", "a.txt"), "the input dest"},
		{"dest dot dot", base("dest", tmp+sep+".."+sep+"a.txt"), "the input dest"},
		{"dest device", base("dest", tmp+sep+"COM1"), "the input dest"},
		{"dest a folder", base("dest", tmp), "a folder"},
		{"dest with a new line", base("dest", tmp+sep+"a\nb"), "the input dest"},
		{"creates relative", base("creates", "x"), "the input creates"},
		{"creates reserved", base("creates", tmp+sep+"a*"), "the input creates"},
		{"removes relative", base("removes", "..\\x"), "the input removes"},
		{"removes device", base("removes", tmp+sep+"aux.txt"), "the input removes"},
		{"headers bad", base("headers", "no colon"), "the input headers"},
		{"headers control", base("headers", "X-A: \x7f"), "the input headers"},
		{"urlTimeout word", base("urlTimeout", "soon"), "the input urlTimeout"},
		{"urlTimeout negative", base("urlTimeout", "-5"), "the input urlTimeout"},
		{"maximumRedirection negative", base("maximumRedirection", "-1"), "the input maximumRedirection"},
		{"followRedirects unknown", base("followRedirects", "some"), "the input followRedirects"},
		{"urlUsername colon", base("urlUsername", "a:b"), "the input urlUsername"},
		{"urlPassword without user", base("urlPassword", "x"), "the input urlPassword needs"},
		{"forceBasicAuth without user", base("forceBasicAuth", "true"), "the input forceBasicAuth needs"},
		{"httpAgent control", base("httpAgent", "a\tb"), "the input httpAgent"},
		{"useProxy yes", base("useProxy", "yes"), "the input useProxy"},
		{"proxyUrl no scheme", base("proxyUrl", "proxy:8080"), "the input proxyUrl"},
		{"proxyUrl and no proxy", base("proxyUrl", "http://p:1", "useProxy", "false"), "the input useProxy is false"},
		{"proxyUsername alone", base("proxyUsername", "u"), "the input proxyUsername needs"},
		{"proxyPassword alone", base("proxyUrl", "http://p:1", "proxyPassword", "x"), "the input proxyPassword needs"},
		{"validateCerts yes", base("validateCerts", "yes"), "the input validateCerts"},
		{"clientCert relative", base("clientCert", "c.pem"), "the input clientCert"},
		{"clientCert p12", base("clientCert", tmp+sep+"c.P12"), "PFX"},
		{"clientCert store", base("clientCert", "cert:/LocalMachine/My/AB"), "certificate store"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "method " + p, Inputs: base("method", p), Want: "the input method"},
			checktest.Case{Name: "url " + p, Inputs: base("url", p), Want: "the input url"},
			checktest.Case{Name: "statusCode " + p, Inputs: base("statusCode", p), Want: "the input statusCode"},
			checktest.Case{Name: "contentType " + p, Inputs: base("contentType", p), Want: "the input contentType"},
		)
		if !filepath.IsAbs(p) { // "/x" is a real path on Linux
			for _, in := range []string{"dest", "creates", "removes"} {
				cases = append(cases, checktest.Case{Name: in + " " + p, Inputs: base(in, p), Want: "the input " + in})
			}
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		before, w := s.requests(), len(writes)
		err := run(r)
		var changes []string
		if n := s.requests() - before; n > 0 {
			changes = append(changes, fmt.Sprintf("%d requests", n))
		}
		return append(changes, writes[w:]...), err
	})
}

func FuzzInputs(f *testing.F) {
	f.Add("srv", "POST", "{}", "application/json", "", "201", "a.txt", "", "30", "")
	f.Add("srv", "GET", "", "", "X-A: 1", "200,201", "", "a.txt", "0", "http://p:1")
	f.Add("srv", "x;echo INJECTED", "$(echo INJECTED)", "`", "|", "&", "..", "-x", "-1", "proxy:1")
	f.Add("http://h/%zz", "PO ST", "\n", "json", "Host x", "99", "a|b", "CON", "abc", "ftp://p")
	f.Add("file:///etc/passwd", "DELETE", "x", "text/plain\nX: 1", "A: \x01", "600", "a\nb", "a:b", "99999999999999999999", "http://%zz")
	f.Fuzz(func(t *testing.T, url, method, body, ctype, headers, codes, dest, creates, timeout, proxy string) {
		task.Out = io.Discard
		if n, err := strconv.Atoi(strings.TrimSpace(timeout)); err == nil && (n == 0 || n > 2) {
			timeout = "2" // a fuzzed URL or proxy that drops packets cannot stall the run
		}
		s := newServer(t)
		dir := t.TempDir()
		if url == "srv" {
			url = s.URL + "/created"
		}
		rel := func(p string) string {
			if p == "" {
				return ""
			}
			return dir + string(os.PathSeparator) + p // not Join, which would clean away the .. the checks must see
		}
		in := map[string]string{"url": url, "method": method, "body": body, "contentType": ctype, "headers": headers, "statusCode": codes,
			"dest": rel(dest), "creates": rel(creates), "urlTimeout": timeout, "proxyUrl": proxy}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		before, w := s.requests(), len(writes)
		r := &task.Run{}
		err := run(r)
		if err != nil && strings.Contains(err.Error(), "the input") && (s.requests() > before || len(writes) > w || r.Changed) {
			t.Fatalf("an input error %v after a change", err)
		}
		if err != nil && len(writes) > w {
			t.Fatalf("failed with %v after writing %v", err, writes[w:])
		}
	})
}
