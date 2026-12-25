// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

var allInputs = []string{"ID", "URL", "DATA", "FILE", "KEYSERVER", "KEYRING", "STATE", "VALIDATECERTS"}

// Every bad input fails before gpg, a download or a file write; the fake records every call.
func TestInvalid(t *testing.T) {
	base := map[string]string{"ID": fprA[24:], "URL": "https://example.test/key.asc", "KEYRING": "{dir}/ring.gpg", "STATE": "present", "VALIDATECERTS": "true"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"no source", w("URL", ""), "needs one of the inputs"},
		{"no source spaces", w("URL", "   "), "needs one of the inputs"},
		{"no source newline", w("URL", "\n"), "needs one of the inputs"},
		{"url and data", w("DATA", armored(fprA)), "only one of the inputs url, data"},
		{"url and file", w("FILE", "/tmp/k.gpg"), "only one of the inputs url, file"},
		{"data and keyserver", w("URL", "", "DATA", armored(fprA), "KEYSERVER", "keys.example.test"), "only one of the inputs data, keyserver"},
		{"keyserver without id", w("URL", "", "ID", "", "KEYSERVER", "keys.example.test"), "id is required with keyserver"},
		{"absent without id", w("URL", "", "ID", "", "STATE", "absent"), "id is required for state absent"},
		{"absent with url", w("STATE", "absent"), "state absent takes only id and keyring, not url"},
		{"id short", w("ID", "ABC123"), "input id"},
		{"id 12 digits", w("ID", "0123456789AB"), "input id"},
		{"id not hex", w("ID", "GGGGGGGG"), "input id"},
		{"id huge", w("ID", strings.Repeat("A", 100000)), "input id"},
		{"id with spaces", w("ID", "AAAA AAAA"), "input id"},
		{"url ftp", w("URL", "ftp://example.test/k"), "input url"},
		{"url http", w("URL", "http://example.test/key.asc"), "not an https URL"},
		{"url relative", w("URL", "key.asc"), "input url"},
		{"url no host", w("URL", "https:///k"), "input url"},
		{"url with space", w("URL", "https://example.test/a b"), "input url"},
		{"url with newline", w("URL", "https://example.test/a\nb"), "input url"},
		{"data not armored", w("URL", "", "DATA", "mQINBF..."), "input data"},
		{"data private key", w("URL", "", "DATA", "-----BEGIN PGP PRIVATE KEY BLOCK-----\nx"), "input data"},
		{"file relative", w("URL", "", "FILE", "k.gpg"), "input file"},
		{"file dotdot", w("URL", "", "FILE", "/etc/../tmp/k.gpg"), "input file"},
		{"file root", w("URL", "", "FILE", "/"), "input file"},
		{"file trailing slash", w("URL", "", "FILE", "/tmp/k/"), "input file"},
		{"keyserver path", w("URL", "", "KEYSERVER", "hkps://keys.example.test/x/y"), "input keyserver"},
		{"keyserver file url", w("URL", "", "KEYSERVER", "file:///etc/passwd"), "input keyserver"},
		{"keyserver dash", w("URL", "", "KEYSERVER", "-keys"), "input keyserver"},
		{"keyserver huge port", w("URL", "", "KEYSERVER", "keys.example.test:123456"), "input keyserver"},
		{"keyring relative", w("KEYRING", "ring.gpg"), "input keyring"},
		{"keyring dotdot", w("KEYRING", "{dir}/../ring.gpg"), "input keyring"},
		{"keyring root", w("KEYRING", "/"), "input keyring"},
		{"keyring passwd", w("KEYRING", "/etc/passwd"), "must end in .gpg"},
		{"keyring folder", w("KEYRING", "{dir}/"), "input keyring"},
		{"state unknown", w("STATE", "latest"), "input state"},
		{"state injection", w("STATE", "present;echo INJECTED"), "input state"},
		{"validateCerts yes", w("VALIDATECERTS", "yes"), "input validateCerts"},
		{"validateCerts 1", w("VALIDATECERTS", "1"), "input validateCerts"},
	}
	cases = append(cases, negtest.Inject("ID", base, "input id")...)
	cases = append(cases, negtest.Inject("URL", base, "input url")...)
	cases = append(cases, negtest.Inject("KEYSERVER", w("URL", ""), "input keyserver")...)
	cases = append(cases, negtest.Inject("KEYRING", base, "input keyring")...)
	cases = append(cases, negtest.Inject("FILE", w("URL", ""), "input file")...)
	cases = append(cases, negtest.Inject("STATE", base, "input state")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		for _, k := range allInputs {
			if _, ok := os.LookupEnv("INPUT_" + k); !ok {
				t.Setenv("INPUT_"+k, "")
			}
		}
		trustedFile, trustedDir = filepath.Join(dir, "trusted.gpg"), filepath.Join(dir, "trusted.gpg.d")
		t.Cleanup(func() { trustedFile, trustedDir = "/etc/apt/trusted.gpg", "/etc/apt/trusted.gpg.d" })
		e := newEnv()
		e.urls["https://example.test/key.asc"] = armored(fprA)
		return dir, func(checkOnly bool) (bool, []string, error) {
			changed, err := e.run(checkOnly)
			return changed, append(e.f.calls, e.fetched...), err
		}
	})
}

// Any inputs: no panic, and gpg, a download or a write happens only when every input was valid.
func FuzzInputs(f *testing.F) {
	f.Add(fprA[24:], "https://example.test/key.asc", "", "", "", "/tmp/mz-fuzz/ring.gpg", "present", "true")
	f.Add("", "", armored(fprA), "", "", "", "", "")
	f.Add(fprA, "", "", "", "", "", "absent", "")
	f.Add(fprA[32:], "", "", "", "hkps://keys.example.test", "", "", "false")
	for _, bad := range []string{"x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "x|y", "x&&y", "x'y", `x"y`, "x\ny", "-x", "--x", "..", "/", "yes", "-1"} {
		f.Add(bad, bad, bad, bad, bad, bad, bad, bad)
	}
	f.Fuzz(func(t *testing.T, id, u, data, file, keyserver, keyring, state, validate string) {
		vals := []string{id, u, data, file, keyserver, keyring, state, validate}
		for i, k := range allInputs {
			if strings.ContainsRune(vals[i], 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
			t.Setenv("INPUT_"+k, vals[i])
		}
		dir := t.TempDir()
		trustedFile, trustedDir = filepath.Join(dir, "trusted.gpg"), filepath.Join(dir, "trusted.gpg.d")
		defer func() { trustedFile, trustedDir = "/etc/apt/trusted.gpg", "/etc/apt/trusted.gpg.d" }()
		task.Out = io.Discard
		defer func() { task.Out = os.Stdout }()
		_, readErr := read()
		for _, checkOnly := range []bool{true, false} {
			e := newEnv()
			e.urls["https://example.test/key.asc"] = armored(fprA)
			task.Out = io.Discard
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, system{gpg: e.f, fetch: func(string, bool) ([]byte, error) { e.fetched = append(e.fetched, "x"); return nil, io.EOF }, root: func() bool { return false }}) // no root: a change stops before any write
			if readErr != nil && (err == nil || len(e.f.calls) > 0 || len(e.fetched) > 0 || r.Changed) {
				t.Fatalf("bad inputs %q: err %v, calls %q, changed %v", vals, err, e.f.calls, r.Changed)
			}
			if checkOnly && len(e.f.changes()) > 0 {
				t.Fatalf("check-only wrote %q", e.f.changes())
			}
		}
	})
}
