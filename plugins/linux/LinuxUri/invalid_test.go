// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before any request and before the sandbox changes, also with checkOnly.
func TestInvalid(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {})
	base := map[string]string{"URL": s.URL + "/x", "METHOD": "POST", "DEST": "{dir}/out"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"url missing", w("URL", ""), "url is required"},
		{"url spaces", w("URL", "   "), "url is required"},
		{"url only a newline", w("URL", "\n"), "url is required"},
		{"url without scheme", w("URL", "example.com/x"), "input url"},
		{"url ftp", w("URL", "ftp://example.com/x"), "input url"},
		{"url file", w("URL", "file:///etc/passwd"), "input url"},
		{"url without host", w("URL", "http:///x"), "input url"},
		{"url with a space", w("URL", s.URL+"/a b"), "input url"},
		{"url with a newline", w("URL", s.URL+"/a\nb"), "input url"},
		{"method with a space", w("METHOD", "GE T"), "input method"},
		{"method digit first", w("METHOD", "1GET"), "input method"},
		{"method too long", w("METHOD", strings.Repeat("A", 40)), "input method"},
		{"bodyFormat unknown", w("BODYFORMAT", "xml"), "input bodyFormat"},
		{"bodyFormat multipart", w("BODYFORMAT", "form-multipart"), "input bodyFormat"},
		{"body not JSON", w("BODYFORMAT", "json", "BODY", "{"), "not valid JSON"},
		{"body form not JSON", w("BODYFORMAT", "form-urlencoded", "BODY", "{a"), "not valid JSON"},
		{"body and src", w("BODY", "x", "SRC", "{dir}/f"), "body or src"},
		{"src missing", w("SRC", "{dir}/nope"), "input src"},
		{"src a folder", w("SRC", "{dir}"), "input src"},
		{"src dot dot", w("SRC", "../f"), "input src"},
		{"src remote relative", w("SRC", "f", "REMOTESRC", "true"), "input src"},
		{"remoteSrc without src", w("REMOTESRC", "true"), "remoteSrc needs src"},
		{"remoteSrc yes", w("REMOTESRC", "yes", "SRC", "{dir}/f"), "input remoteSrc"},
		{"statusCode abc", w("STATUSCODE", "abc"), "input statusCode"},
		{"statusCode -1", w("STATUSCODE", "-1"), "input statusCode"},
		{"statusCode 99", w("STATUSCODE", "200,99"), "input statusCode"},
		{"statusCode 600", w("STATUSCODE", "600"), "input statusCode"},
		{"statusCode huge", w("STATUSCODE", strings.Repeat("9", 25)), "input statusCode"},
		{"returnContent yes", w("RETURNCONTENT", "yes"), "input returnContent"},
		{"dest relative", w("DEST", "out"), "input dest"},
		{"dest dot slash", w("DEST", "./out"), "input dest"},
		{"dest dot dot", w("DEST", "{dir}/../out"), "input dest"},
		{"mode without dest", w("DEST", "", "MODE", "0644"), "set dest too"},
		{"owner without dest", w("DEST", "", "OWNER", "0"), "set dest too"},
		{"mode 999", w("MODE", "999"), "input mode"},
		{"mode u+x", w("MODE", "u+x"), "input mode"},
		{"mode -1", w("MODE", "-1"), "input mode"},
		{"owner unknown", w("OWNER", "no-such-user"), "owner"},
		{"owner negative", w("OWNER", "-1"), "owner"},
		{"group unknown", w("GROUP", "no-such-group"), "group"},
		{"creates bad pattern", w("CREATES", "[a-"), "input creates"},
		{"removes bad pattern", w("REMOVES", "["), "input removes"},
		{"followRedirects unknown", w("FOLLOWREDIRECTS", "maybe"), "input followRedirects"},
		{"followRedirects yes", w("FOLLOWREDIRECTS", "yes"), "input followRedirects"},
		{"unredirectedHeaders space", w("UNREDIRECTEDHEADERS", "a b"), "input unredirectedHeaders"},
		{"unredirectedHeaders colon", w("UNREDIRECTEDHEADERS", "X-A:"), "input unredirectedHeaders"},
		{"urlUsername colon", w("URLUSERNAME", "a:b"), "input urlUsername"},
		{"urlUsername newline", w("URLUSERNAME", "a\nb"), "input urlUsername"},
		{"headers no colon", w("HEADERS", "NoColon"), "input headers"},
		{"headers bad name", w("HEADERS", "Bad Name: v"), "input headers"},
		{"headers control", w("HEADERS", "X-A: a\x01b"), "input headers"},
		{"clientCert missing", w("CLIENTCERT", "{dir}/nope"), "input clientCert"},
		{"clientKey without clientCert", w("CLIENTKEY", "{dir}/f"), "clientKey needs clientCert"},
		{"caPath missing", w("CAPATH", "{dir}/nope"), "input caPath"},
		{"caPath a folder", w("CAPATH", "{dir}"), "input caPath"},
		{"timeout abc", w("TIMEOUT", "abc"), "input timeout"},
		{"timeout 0", w("TIMEOUT", "0"), "input timeout"},
		{"timeout -1", w("TIMEOUT", "-1"), "input timeout"},
		{"timeout 86401", w("TIMEOUT", "86401"), "input timeout"},
		{"timeout huge", w("TIMEOUT", strings.Repeat("9", 25)), "input timeout"},
		{"httpAgent control", w("HTTPAGENT", "a\x01b"), "input httpAgent"},
		{"forceBasicAuth yes", w("FORCEBASICAUTH", "yes"), "input forceBasicAuth"},
		{"useProxy 1", w("USEPROXY", "1"), "input useProxy"},
		{"validateCerts maybe", w("VALIDATECERTS", "maybe"), "input validateCerts"},
		{"useNetrc no", w("USENETRC", "no"), "input useNetrc"},
		{"decompress 2", w("DECOMPRESS", "2"), "input decompress"},
		{"force yes", w("FORCE", "yes"), "input force"},
		{"unixSocket relative", w("UNIXSOCKET", "s.sock"), "input unixSocket"},
		{"unixSocket a file", w("UNIXSOCKET", "{dir}/f"), "not a socket"},
		{"unixSocket missing", w("UNIXSOCKET", "{dir}/nope"), "not a socket"},
	}
	cases = append(cases, negtest.Inject("URL", base, "input url")...)
	cases = append(cases, negtest.Inject("METHOD", base, "input method")...)
	cases = append(cases, negtest.Inject("DEST", base, "input dest")...)
	cases = append(cases, negtest.Inject("FOLLOWREDIRECTS", base, "input followRedirects")...)
	cases = append(cases, negtest.Inject("STATUSCODE", base, "input statusCode")...)
	cases = append(cases, negtest.Inject("TIMEOUT", base, "input timeout")...)
	cases = append(cases, negtest.Inject("UNIXSOCKET", base, "input unixSocket")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("NETRC", filepath.Join(dir, "none"))
		before := s.hits()
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			var calls []string
			for i := before; i < s.hits(); i++ {
				calls = append(calls, fmt.Sprintf("request %d", i))
			}
			return r.Changed, calls, err
		}
	})
}
