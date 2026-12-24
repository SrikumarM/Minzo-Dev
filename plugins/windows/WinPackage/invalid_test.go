// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		{"arguments with a new line", with("arguments", "/S\n/D=C:\\x"), "the input arguments"},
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
		err := run(r, f, func(u, _ string) (string, error) {
			f.calls = append(f.calls, "download "+u)
			return msi, nil
		})
		return f.calls, err
	})
}
