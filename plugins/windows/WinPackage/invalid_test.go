// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Find and the stat of a local installer are the reads allowed; Exec and the download
// are the changing calls. Entries named in installed exist as MSI products.
func TestInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	msi := filepath.Join(dir, "app.msi")
	os.WriteFile(msi, nil, 0o644)
	sep := string(os.PathSeparator)
	ok := map[string]string{"productId": code, "path": msi}
	with := func(k, v string) map[string]string {
		m := map[string]string{k: v}
		for k2, v2 := range ok {
			if k2 != k {
				m[k2] = v2
			}
		}
		return m
	}
	cases := []checktest.Case{
		{"productId missing", map[string]string{"path": msi}, "productId is required"},
		{"productId spaces", with("productId", "   "), "productId is required"},
		{"productId newline only", with("productId", "\n"), "productId is required"},
		{"productId with a new line", with("productId", code+"\n/i x.msi"), "the input productId"},
		{"productId with a backslash", with("productId", `..\Other`), "the input productId"},
		{"productId too long", with("productId", strings.Repeat("p", 256)), "the input productId"},
		{"state unknown", with("state", "installed"), "the input state"},
		{"path missing", map[string]string{"productId": code}, "path is required"},
		{"path relative", with("path", "app.msi"), "the input path"},
		{"path dot segments", with("path", dir+sep+"x"+sep+".."+sep+"app.msi"), "the input path"},
		{"path device", with("path", `\\.\pipe\app.msi`), "the input path"},
		{"path with a quote", with("path", dir+sep+`a" /i "b.msi`), "the input path"},
		{"path with a new line", with("path", dir+sep+"a\nb.msi"), "the input path"},
		{"path a script", with("path", dir+sep+"setup.ps1"), "the input path"},
		{"path a double extension", with("path", dir+sep+"app.msi.txt"), "the input path"},
		{"path missing file with a payload", with("path", dir+sep+"x&echo INJECTED.msi"), "cannot be read"},
		{"url http", with("path", "http://example.test/app.msi"), "the input path"},
		{"url ftp", with("path", "ftp://example.test/app.msi"), "the input path"},
		{"url file", with("path", "file:///C:/app.msi"), "the input path"},
		{"url without host", with("path", "https:///app.msi"), "the input path"},
		{"url with user info", with("path", "https://user:secret@example.test/app.msi"), "the input path"},
		{"url not an installer", with("path", "https://example.test/app.zip"), "the input path"},
		{"arguments with a tab", with("arguments", "/S\t/D=C:\\x"), "the input arguments"},
		{"arguments list with a control character", with("arguments", "/S\n/D=\x1b"), "the input arguments"},
		{"productId and creates missing", map[string]string{"path": msi}, "productId is required"},
		{"remove without productId from a URL", map[string]string{"path": "https://example.test/app.msi", "state": "absent", "createsPath": msi}, "productId is required"},
		{"remove without productId or path", map[string]string{"state": "absent", "createsService": "MzSvc"}, "productId is required"},
		{"remove an msix without productId", map[string]string{"path": dir + sep + "app.msix", "state": "absent", "createsPath": msi}, "productId is required"},
		{"remove an msi by path with arguments", map[string]string{"path": msi, "state": "absent", "createsPath": msi, "arguments": "/x"}, "the input arguments"},
		{"provider unknown", with("provider", "deb"), "the input provider"},
		{"provider not the file's", with("provider", "registry"), "the input provider"},
		{"provider msp with an msi", with("provider", "msp"), "the input provider"},
		{"msp productId not a code", map[string]string{"path": dir + sep + "fix.msp", "productId": "Patch1"}, "the input productId"},
		{"msix productId wildcard", map[string]string{"path": dir + sep + "app.msix", "productId": "Contoso*"}, "the input productId"},
		{"msix productId short", map[string]string{"path": dir + sep + "app.msix", "productId": "ab"}, "the input productId"},
		{"msix with arguments", map[string]string{"path": dir + sep + "app.msix", "productId": "Contoso.App", "arguments": "/S"}, "the input arguments"},
		{"msix with chdir", map[string]string{"path": dir + sep + "app.msix", "productId": "Contoso.App", "chdir": dir}, "the input chdir"},
		{"msix with waitForChildren", map[string]string{"path": dir + sep + "app.msix", "productId": "Contoso.App", "waitForChildren": "true"}, "the input waitForChildren"},
		{"msix with logPath", map[string]string{"path": dir + sep + "app.msix", "productId": "Contoso.App", "logPath": dir + sep + "l.log"}, "the input logPath"},
		{"logPath with an exe", map[string]string{"path": dir + sep + "setup.exe", "productId": "Tool", "logPath": dir + sep + "l.log"}, "the input logPath"},
		{"logPath relative", with("logPath", "install.log"), "the input logPath"},
		{"logPath with a quote", with("logPath", dir+sep+`a" /i "b.log`), "the input logPath"},
		{"chdir relative", with("chdir", "work"), "the input chdir"},
		{"chdir dot segments", with("chdir", dir+sep+".."+sep+"x"), "the input chdir"},
		{"chdir with a new line", with("chdir", dir+"\nx"), "the input chdir"},
		{"createsPath relative", with("createsPath", "app.exe"), "the input createsPath"},
		{"createsPath device", with("createsPath", `\\.\pipe\x`), "the input createsPath"},
		{"createsVersion without createsPath", with("createsVersion", "1.0"), "createsVersion needs the input createsPath"},
		{"createsVersion a word", map[string]string{"productId": code, "path": msi, "createsPath": msi, "createsVersion": "latest"}, "the input createsVersion"},
		{"createsVersion five parts", map[string]string{"productId": code, "path": msi, "createsPath": msi, "createsVersion": "1.2.3.4.5"}, "the input createsVersion"},
		{"createsVersion too big", map[string]string{"productId": code, "path": msi, "createsPath": msi, "createsVersion": "70000.1"}, "the input createsVersion"},
		{"createsVersion negative", map[string]string{"productId": code, "path": msi, "createsPath": msi, "createsVersion": "-1"}, "the input createsVersion"},
		{"createsService with a backslash", with("createsService", `..\Svc`), "the input createsService"},
		{"createsService with a new line", with("createsService", "Svc\nx"), "the input createsService"},
		{"createsService too long", with("createsService", strings.Repeat("s", 257)), "the input createsService"},
		{"waitForChildren yes", with("waitForChildren", "yes"), "the input waitForChildren"},
		{"urlMethod with a space", with("urlMethod", "GET /x"), "the input urlMethod"},
		{"urlTimeout word", with("urlTimeout", "abc"), "urlTimeout"},
		{"urlTimeout negative", with("urlTimeout", "-1"), "urlTimeout"},
		{"maximumRedirection too many", with("maximumRedirection", "1001"), "maximumRedirection"},
		{"followRedirects unknown", with("followRedirects", "some"), "followRedirects"},
		{"urlPassword without a user", with("urlPassword", "secret"), "urlPassword"},
		{"urlUsername with a colon", with("urlUsername", "a:b"), "urlUsername"},
		{"forceBasicAuth without a user", with("forceBasicAuth", "true"), "forceBasicAuth"},
		{"forceBasicAuth yes", with("forceBasicAuth", "yes"), "forceBasicAuth"},
		{"headers not a header", with("headers", "no colon here"), "headers"},
		{"headers with a bad name", with("headers", "X Y: 1"), "headers"},
		{"httpAgent with a control character", with("httpAgent", "a\x1bb"), "httpAgent"},
		{"useProxy maybe", with("useProxy", "maybe"), "useProxy"},
		{"proxyUrl ftp", with("proxyUrl", "ftp://proxy.test:21"), "proxyUrl"},
		{"proxyUrl with useProxy false", map[string]string{"productId": code, "path": msi, "proxyUrl": "http://proxy.test:3128", "useProxy": "false"}, "proxyUrl"},
		{"proxyUsername without proxyUrl", with("proxyUsername", "u"), "proxyUsername"},
		{"proxyPassword without a user", map[string]string{"productId": code, "path": msi, "proxyUrl": "http://proxy.test:3128", "proxyPassword": "p"}, "proxyPassword"},
		{"validateCerts maybe", with("validateCerts", "maybe"), "validateCerts"},
		{"clientCert pfx", with("clientCert", dir+sep+"c.pfx"), "clientCert"},
		{"clientCert relative", with("clientCert", "c.pem"), "clientCert"},
		{"expectedReturnCodes word", with("expectedReturnCodes", "0,ok"), "expectedReturnCodes"},
		{"expectedReturnCodes fraction", with("expectedReturnCodes", "1.5"), "expectedReturnCodes"},
		{"expectedReturnCodes overflow", with("expectedReturnCodes", "99999999999999999999"), "expectedReturnCodes"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "remove msi " + p, Inputs: map[string]string{"productId": p, "state": "absent"}, Want: "productId"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{installed: map[string]*entry{}}
		for _, p := range checktest.Injections {
			f.installed[p] = &entry{Name: "App", MSI: true}
		}
		err := run(r, f, func(u, _ string, _ httpget.Options) (string, error) {
			f.calls = append(f.calls, "download "+u)
			return msi, nil
		})
		return f.calls, err
	})
}

// FuzzInputs: any inputs give success or an error, never a panic, and inputs that fail their checks make
// no changing call (exec, package add or remove, download). {dir} is the sandbox with app.msi in it.
func FuzzInputs(f *testing.F) {
	f.Add(code, "{dir}/app.msi", "", "", "", "", "", "", "", "")
	f.Add(code, "", "absent", "msi", "", "", "", "", "", "{dir}/x.log")
	f.Add("", "{dir}/app.msi", "absent", "", "", "{dir}/app.msi", "", "", "", "")
	f.Add("", "{dir}/setup.exe", "", "registry", "/S\n/D=C:\\A B", "{dir}/app.exe", "1.2.3.4", "MzSvc", "{dir}", "")
	f.Add("Contoso.App", "https://example.test/app.msix", "", "msix", "", "", "", "", "", "")
	f.Add(code, "https://example.test/fix.msp", "", "msp", "", "", "", "", "", "")
	f.Add("", "", "", "", "", "", "1.0", "", "", "")
	f.Add("\n", "\n", "\n", "\n", "\n", "\n", "\n", "\n", "\n", "\n")
	f.Add("-x", "-x", "-x", "-x", "-x", "-x", "-x", "-x", "-x", "-x")
	f.Add("Tool", "{dir}/../app.msi", "installed", "deb", "a\tb", "rel", "70000", `a\b`, "rel", "rel")
	for _, v := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)") {
		f.Add(v, v, v, v, v, v, v, v, v, v)
		f.Add(v, "{dir}/"+v+".msi", "", "", v, "", "", v, "", "")
	}
	dir := f.TempDir()
	os.WriteFile(filepath.Join(dir, "app.msi"), nil, 0o644)
	f.Fuzz(func(t *testing.T, id, path, state, provider, args, createsPath, createsVersion, createsService, chdir, logPath string) {
		in := map[string]string{"productId": id, "path": path, "state": state, "provider": provider, "arguments": args,
			"createsPath": createsPath, "createsVersion": createsVersion, "createsService": createsService, "chdir": chdir, "logPath": logPath}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
			in[k] = strings.ReplaceAll(v, "{dir}", dir)
		}
		setInputs(t, in)
		task.Out = io.Discard
		_, bad := read()
		fk := &fake{installed: map[string]*entry{}, versions: map[string]string{}, services: map[string]bool{}}
		if id != "" {
			fk.installs = strings.TrimSpace(id)
		}
		err := run(&task.Run{}, fk, func(u, _ string, _ httpget.Options) (string, error) {
			fk.calls = append(fk.calls, "download "+u)
			return filepath.Join(dir, "app.msi"), nil
		})
		if bad != nil && (err == nil || len(fk.calls) > 0) {
			t.Fatalf("inputs that fail (%v) gave err %v and calls %q", bad, err, fk.calls)
		}
	})
}
