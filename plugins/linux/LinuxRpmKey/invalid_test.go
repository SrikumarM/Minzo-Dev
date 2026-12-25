// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before rpm, gpg or a download runs; the fake records every call.
func TestInvalid(t *testing.T) {
	base := map[string]string{"KEY": "https://example.test/RPM-GPG-KEY", "STATE": "present", "VALIDATECERTS": "true", "FINGERPRINT": fprA}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"key missing", w("KEY", ""), "key is required"},
		{"key spaces", w("KEY", "   "), "key is required"},
		{"key newline", w("KEY", "\n"), "key is required"},
		{"key relative", w("KEY", "RPM-GPG-KEY"), "input key"},
		{"key dotdot", w("KEY", "/etc/../tmp/key"), "input key"},
		{"key root", w("KEY", "/"), "input key"},
		{"key trailing slash", w("KEY", "/etc/pki/"), "input key"},
		{"key ftp", w("KEY", "ftp://example.test/k"), "input key"},
		{"key http", w("KEY", "http://example.test/RPM-GPG-KEY"), "give an https URL"},
		{"key url no host", w("KEY", "https:///k"), "input key"},
		{"key url space", w("KEY", "https://example.test/a b"), "input key"},
		{"key url newline", w("KEY", "https://example.test/a\nb"), "input key"},
		{"key short id", w("KEY", "ABC123"), "input key"},
		{"key not hex", w("KEY", "GGGGGGGG"), "input key"},
		{"key huge", w("KEY", strings.Repeat("A", 100000)), "input key"},
		{"key gpg-pubkey name", w("KEY", "gpg-pubkey-fd431d51"), "input key"},
		{"state unknown", w("STATE", "latest"), "input state"},
		{"validateCerts yes", w("VALIDATECERTS", "yes"), "input validateCerts"},
		{"validateCerts 1", w("VALIDATECERTS", "1"), "input validateCerts"},
		{"fingerprint short", w("FINGERPRINT", "1111222233334444"), "input fingerprint"},
		{"fingerprint not hex", w("FINGERPRINT", strings.Repeat("Z", 40)), "input fingerprint"},
		{"fingerprint second bad", w("FINGERPRINT", fprA+"\nx;echo INJECTED"), "input fingerprint"},
		{"fingerprint with key id", w("KEY", fprA[32:]), "needs a key URL or file"},
	}
	cases = append(cases, negtest.Inject("KEY", base, "input key")...)
	cases = append(cases, negtest.Inject("STATE", base, "input state")...)
	cases = append(cases, negtest.Inject("FINGERPRINT", base, "input fingerprint")...)
	cases = append(cases, negtest.Inject("VALIDATECERTS", base, "input validateCerts")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		for _, k := range allInputs {
			if _, ok := os.LookupEnv("INPUT_" + k); !ok {
				t.Setenv("INPUT_"+k, "")
			}
		}
		e := newEnv()
		e.urls["https://example.test/RPM-GPG-KEY"] = keyText(fprA)
		return dir, func(checkOnly bool) (bool, []string, error) {
			changed, err := e.run(checkOnly)
			return changed, append(e.f.calls, e.fetched...), err
		}
	})
}

// Any inputs: no panic, and rpm, gpg or a download runs only when every input was valid.
func FuzzInputs(f *testing.F) {
	f.Add("https://example.test/RPM-GPG-KEY", "present", "true", fprA)
	f.Add(fprA[24:], "absent", "", "")
	f.Add("/etc/pki/rpm-gpg/RPM-GPG-KEY", "", "false", spaced(fprA))
	for _, bad := range []string{"x;echo INJECTED", "$(echo INJECTED)", "`echo INJECTED`", "x|y", "x&&y", "x'y", `x"y`, "x\ny", "-x", "--x", "..", "/", "yes", "-1"} {
		f.Add(bad, bad, bad, bad)
	}
	f.Fuzz(func(t *testing.T, k, state, validate, fpr string) {
		vals := []string{k, state, validate, fpr}
		for i, name := range allInputs {
			if strings.ContainsRune(vals[i], 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
			t.Setenv("INPUT_"+name, vals[i])
		}
		task.Out = io.Discard
		_, readErr := read()
		for _, checkOnly := range []bool{true, false} {
			e := newEnv(entry(fprB))
			e.urls["https://example.test/RPM-GPG-KEY"] = keyText(fprA)
			changed, err := e.run(checkOnly)
			if readErr != nil && (err == nil || len(e.f.calls) > 0 || len(e.fetched) > 0 || changed) {
				t.Fatalf("bad inputs %q: err %v, calls %q, changed %v", vals, err, e.f.calls, changed)
			}
			if checkOnly && len(e.f.changes()) > 0 {
				t.Fatalf("check-only ran %q", e.f.changes())
			}
		}
	})
}
