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

// requests is how many requests s got.
func (s *server) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.hits {
		n += c
	}
	return n
}

// TestInvalidInputs: a bad input fails before any request and any write.
func TestInvalidInputs(t *testing.T) {
	s := newServer(t)
	tmp := t.TempDir()
	sep := string(os.PathSeparator)
	dest := filepath.Join(tmp, "out.bin")
	good := s.URL + "/file.bin"
	base := func(kv ...string) map[string]string {
		m := map[string]string{"url": good, "dest": dest}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"url missing", map[string]string{"dest": dest}, "the input url is required"},
		{"url whitespace", base("url", "  \t "), "the input url is required"},
		{"url newline only", base("url", "\n"), "the input url is required"},
		{"url relative", base("url", "/file.bin"), "the input url"},
		{"url ftp", base("url", "ftp://example.com/x"), "the input url"},
		{"url file", base("url", "file:///etc/passwd"), "the input url"},
		{"url no host", base("url", "http:///x"), "the input url"},
		{"url opaque", base("url", "http:x"), "the input url"},
		{"url with a space", base("url", good+" x"), "the input url"},
		{"url with a new line", base("url", good+"\nhttp://evil"), "the input url"},
		{"url with a control character", base("url", good+"\x01"), "the input url"},
		{"url bad escape", base("url", "http://h/%zz"), "the input url"},
		{"url starts with dash", base("url", "-http://h/x"), "the input url"},
		{"dest missing", map[string]string{"url": good}, "the input dest is required"},
		{"dest whitespace", base("dest", "   "), "the input dest is required"},
		{"dest relative", base("dest", "out.bin"), "the input dest"},
		{"dest dot dot", base("dest", tmp+sep+".."+sep+"out.bin"), "the input dest"},
		{"dest device", base("dest", tmp+sep+"NUL"), "the input dest"},
		{"dest reserved", base("dest", tmp+sep+"a|b"), "the input dest"},
		{"dest stream", base("dest", tmp+sep+"a:b"), "the input dest"},
		{"dest with a new line", base("dest", dest+"\nx"), "the input dest"},
		{"dest starts with dash", base("dest", "-x"), "the input dest"},
		{"force yes", base("force", "yes"), "the input force"},
		{"checksumAlgorithm unknown", base("checksumAlgorithm", "crc32"), "the input checksumAlgorithm"},
		{"checksum short", base("checksum", "abc"), "the input checksum"},
		{"checksum not hex", base("checksum", strings.Repeat("z", 40)), "the input checksum"},
		{"checksum wrong length for algo", base("checksum", strings.Repeat("a", 40), "checksumAlgorithm", "sha256"), "the input checksum"},
		{"checksum unknown prefix", base("checksum", "crc:abcd"), "the input checksum"},
		{"checksum a URL", base("checksum", "sha256:"+good), "the input checksum"},
		{"checksum and checksumUrl", base("checksum", strings.Repeat("a", 40), "checksumUrl", good), "both set"},
		{"checksumUrl not a URL", base("checksumUrl", "sums.txt"), "the input checksumUrl"},
		{"checksumUrl with algo prefix", base("checksumUrl", "sha256:"+good), "the input checksumUrl"},
		{"urlMethod with a space", base("urlMethod", "GET X"), "the input urlMethod"},
		{"urlMethod digits", base("urlMethod", "1GET"), "the input urlMethod"},
		{"urlMethod too long", base("urlMethod", strings.Repeat("A", 33)), "the input urlMethod"},
		{"urlTimeout word", base("urlTimeout", "abc"), "the input urlTimeout"},
		{"urlTimeout negative", base("urlTimeout", "-1"), "the input urlTimeout"},
		{"urlTimeout huge", base("urlTimeout", "99999999999999999999"), "the input urlTimeout"},
		{"urlTimeout too big", base("urlTimeout", "9999999999"), "the input urlTimeout"},
		{"urlUsername with a new line", base("urlUsername", "joe\nx"), "the input urlUsername"},
		{"urlUsername with a colon", base("urlUsername", "joe:x"), "the input urlUsername"},
		{"urlPassword without user", base("urlPassword", "pw"), "the input urlPassword needs"},
		{"forceBasicAuth without user", base("forceBasicAuth", "true"), "the input forceBasicAuth needs"},
		{"forceBasicAuth yes", base("forceBasicAuth", "yes"), "the input forceBasicAuth"},
		{"headers without a colon", base("headers", "X-Test"), "the input headers"},
		{"headers bad name", base("headers", "X Test: 1"), "the input headers"},
		{"headers control", base("headers", "X-Test: a\x01b"), "the input headers"},
		{"headers injection", base("headers", "X-A: 1\r\nHost evil"), "the input headers"},
		{"httpAgent new line", base("httpAgent", "a\x1bb"), "the input httpAgent"},
		{"httpAgent twice", base("httpAgent", "a", "headers", "User-Agent: b"), "the input httpAgent"},
		{"followRedirects unknown", base("followRedirects", "yes"), "the input followRedirects"},
		{"maximumRedirection negative", base("maximumRedirection", "-1"), "the input maximumRedirection"},
		{"maximumRedirection huge", base("maximumRedirection", "1001"), "the input maximumRedirection"},
		{"maximumRedirection word", base("maximumRedirection", "many"), "the input maximumRedirection"},
		{"useProxy yes", base("useProxy", "yes"), "the input useProxy"},
		{"proxyUrl no scheme", base("proxyUrl", "proxy:3128"), "the input proxyUrl"},
		{"proxyUrl ftp", base("proxyUrl", "ftp://proxy:21"), "the input proxyUrl"},
		{"proxyUrl with a space", base("proxyUrl", "http://proxy:3128 x"), "the input proxyUrl"},
		{"proxyUrl bad", base("proxyUrl", "http://%zz"), "the input proxyUrl"},
		{"proxyUrl and useProxy false", base("proxyUrl", "http://proxy:3128", "useProxy", "false"), "the input useProxy is false"},
		{"proxyUsername without proxyUrl", base("proxyUsername", "pu"), "the input proxyUsername needs"},
		{"proxyPassword without user", base("proxyUrl", "http://proxy:3128", "proxyPassword", "pp"), "the input proxyPassword needs"},
		{"proxyUsername new line", base("proxyUrl", "http://proxy:3128", "proxyUsername", "a\nb"), "the input proxyUsername"},
		{"validateCerts yes", base("validateCerts", "yes"), "the input validateCerts"},
		{"clientCert relative", base("clientCert", "cert.pem"), "the input clientCert"},
		{"clientCert pfx", base("clientCert", tmp+sep+"c.pfx"), "PFX"},
		{"clientCert store", base("clientCert", `Cert:\CurrentUser\My\ABC`), "certificate store"},
		{"clientCert dot dot", base("clientCert", tmp+sep+".."+sep+"c.pem"), "the input clientCert"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "urlMethod " + p, Inputs: base("urlMethod", p), Want: "the input urlMethod"},
			checktest.Case{Name: "url " + p, Inputs: base("url", p), Want: "the input url"},
			checktest.Case{Name: "checksum " + p, Inputs: base("checksum", p), Want: "the input checksum"},
			checktest.Case{Name: "maximumRedirection " + p, Inputs: base("maximumRedirection", p), Want: "the input maximumRedirection"},
		)
		if !filepath.IsAbs(p) { // "/x" is a real path on Linux
			cases = append(cases, checktest.Case{Name: "dest " + p, Inputs: base("dest", p), Want: "the input dest"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		before, w := s.requests(), len(writes)
		err := run(r)
		var changes []string
		if n := s.requests() - before; n > 0 {
			changes = append(changes, fmt.Sprintf("%d requests", n))
		}
		changes = append(changes, writes[w:]...)
		return changes, err
	})
}

func FuzzInputs(f *testing.F) {
	f.Add("srv", "out.bin", "GET", "", "", "", "30", "50", "", "", "true")
	f.Add("srv", "out.bin", "POST", strings.Repeat("a", 40), "", "X-A: 1", "0", "0", "http://p:1", "joe", "false")
	f.Add("srv", "", "x;echo INJECTED", "$(echo INJECTED)", "srv", "`", "-1", "abc", "proxy:1", "a:b", "yes")
	f.Add("http://h/%zz", "..", "GET X", "md5:", "sums", "X Test: 1", "99999999999999999999", "1001", "ftp://p", "a\nb", "")
	f.Add("file:///etc/passwd", "a|b", "|", "sha256:srv", "ftp://x", "Host: x\r\nA", "1", "1", "http://%zz", "", "x")
	f.Fuzz(func(t *testing.T, url, rel, method, sum, sumURL, headers, timeout, maxRedir, proxy, user, force string) {
		task.Out = io.Discard
		// A valid timeout is kept short, so a fuzzed URL or proxy that drops packets cannot stall the run.
		if n, err := strconv.Atoi(strings.TrimSpace(timeout)); err == nil && (n == 0 || n > 2) {
			timeout = "2"
		}
		s := newServer(t)
		dir := t.TempDir()
		if url == "srv" {
			url = s.URL + "/file.bin"
		}
		if sumURL == "srv" {
			sumURL = s.URL + "/file.bin"
		}
		dest := dir + string(os.PathSeparator) + rel // not Join, which would clean away the .. the checks must see
		in := map[string]string{"url": url, "dest": dest, "urlMethod": method, "checksum": sum, "checksumUrl": sumURL, "headers": headers,
			"urlTimeout": timeout, "maximumRedirection": maxRedir, "proxyUrl": proxy, "urlUsername": user, "force": force}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		w := len(writes)
		err := run(&task.Run{})
		if err != nil && len(writes) > w {
			t.Fatalf("failed with %v after writing %v", err, writes[w:])
		}
		if err != nil && strings.Contains(err.Error(), "the input") && s.requests() > 0 {
			t.Fatalf("an input error %v after %d requests", err, s.requests())
		}
	})
}
