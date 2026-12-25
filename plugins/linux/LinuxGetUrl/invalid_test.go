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
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "x") })
	base := map[string]string{"URL": s.URL + "/f.txt", "DEST": "{dir}/out"}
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
		{"dest missing", w("DEST", ""), "dest is required"},
		{"dest spaces", w("DEST", "  "), "dest is required"},
		{"dest only a newline", w("DEST", "\n"), "dest is required"},
		{"dest relative", w("DEST", "out"), "input dest"},
		{"dest dot slash", w("DEST", "./out"), "input dest"},
		{"dest dot dot", w("DEST", ".."), "input dest"},
		{"dest with a dot dot part", w("DEST", "{dir}/../out"), "input dest"},
		{"force yes", w("FORCE", "yes"), "input force"},
		{"backup 1", w("BACKUP", "1"), "input backup"},
		{"checksum no algorithm", w("CHECKSUM", "abcdef"), "input checksum"},
		{"checksum unknown algorithm", w("CHECKSUM", "md4:00"), "input checksum"},
		{"checksum short", w("CHECKSUM", "sha256:abc"), "input checksum"},
		{"checksum not hex", w("CHECKSUM", "md5:"+strings.Repeat("z", 32)), "input checksum"},
		{"checksum empty value", w("CHECKSUM", "sha256:"), "input checksum"},
		{"checksum ftp list", w("CHECKSUM", "sha256:ftp://example.com/SUMS"), "input checksum"},
		{"checksum injection", w("CHECKSUM", "sha256:$(echo INJECTED)"), "input checksum"},
		{"mode 999", w("MODE", "999"), "input mode"},
		{"mode u+x", w("MODE", "u+x"), "input mode"},
		{"mode -1", w("MODE", "-1"), "input mode"},
		{"mode 17777", w("MODE", "17777"), "input mode"},
		{"owner unknown", w("OWNER", "no-such-user"), "owner"},
		{"owner with a colon", w("OWNER", "root:root"), "owner"},
		{"owner negative", w("OWNER", "-1"), "owner"},
		{"group unknown", w("GROUP", "no-such-group"), "group"},
		{"headers no colon", w("HEADERS", "NoColon"), "input headers"},
		{"headers bad name", w("HEADERS", "Bad Name: v"), "input headers"},
		{"headers control", w("HEADERS", "X-A: a\x01b"), "input headers"},
		{"urlUsername colon", w("URLUSERNAME", "a:b"), "input urlUsername"},
		{"urlUsername newline", w("URLUSERNAME", "a\nb"), "input urlUsername"},
		{"clientCert missing", w("CLIENTCERT", "{dir}/nope"), "input clientCert"},
		{"clientCert a folder", w("CLIENTCERT", "{dir}"), "input clientCert"},
		{"clientKey without clientCert", w("CLIENTKEY", "{dir}/f"), "clientKey needs clientCert"},
		{"caPath missing", w("CAPATH", "{dir}/nope"), "input caPath"},
		{"timeout abc", w("TIMEOUT", "abc"), "input timeout"},
		{"timeout 0", w("TIMEOUT", "0"), "input timeout"},
		{"timeout -1", w("TIMEOUT", "-1"), "input timeout"},
		{"timeout 86401", w("TIMEOUT", "86401"), "input timeout"},
		{"timeout huge", w("TIMEOUT", strings.Repeat("9", 25)), "input timeout"},
		{"httpAgent control", w("HTTPAGENT", "a\x01b"), "input httpAgent"},
		{"unredirectedHeaders space", w("UNREDIRECTEDHEADERS", "a b"), "input unredirectedHeaders"},
		{"forceBasicAuth yes", w("FORCEBASICAUTH", "yes"), "input forceBasicAuth"},
		{"useProxy 1", w("USEPROXY", "1"), "input useProxy"},
		{"validateCerts maybe", w("VALIDATECERTS", "maybe"), "input validateCerts"},
		{"useNetrc no", w("USENETRC", "no"), "input useNetrc"},
		{"decompress 2", w("DECOMPRESS", "2"), "input decompress"},
	}
	cases = append(cases, negtest.Inject("URL", base, "input url")...)
	cases = append(cases, negtest.Inject("DEST", base, "input dest")...)
	cases = append(cases, negtest.Inject("CHECKSUM", base, "input checksum")...)
	cases = append(cases, negtest.Inject("MODE", base, "input mode")...)
	cases = append(cases, negtest.Inject("OWNER", base, "owner")...)
	cases = append(cases, negtest.Inject("TIMEOUT", base, "input timeout")...)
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
