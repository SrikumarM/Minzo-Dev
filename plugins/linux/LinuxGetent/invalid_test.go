// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails with an error naming it before getent runs. getent only reads, so a call
// to it counts as the "changing call" the invalid cases must not make.
func TestInvalid(t *testing.T) {
	base := map[string]string{"DATABASE": "passwd"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"database missing", w("DATABASE", ""), "database is required"},
		{"database spaces", w("DATABASE", "   "), "database is required"},
		{"database newline", w("DATABASE", "\n"), "database is required"},
		{"database upper case", w("DATABASE", "PASSWD"), "input database"},
		{"database path", w("DATABASE", "/etc/passwd"), "input database"},
		{"database dot dot", w("DATABASE", ".."), "input database"},
		{"database two words", w("DATABASE", "passwd group"), "input database"},
		{"database too long", w("DATABASE", strings.Repeat("a", 33)), "input database"},
		{"key newline inside", w("KEY", "root\nweb"), "input key"},
		{"key tab", w("KEY", "root\tx"), "input key"},
		{"key escape", w("KEY", "root\x1b[31m"), "input key"},
		{"key option", w("KEY", "-s"), "input key"},
		{"key huge", w("KEY", strings.Repeat("a", 1025)), "input key"},
		{"split newline inside", w("SPLIT", "a\nb"), "input split"},
		{"split too long", w("SPLIT", strings.Repeat(":", 17)), "input split"},
		{"failKey yes", w("FAILKEY", "yes"), "input failKey"},
		{"failKey 1", w("FAILKEY", "1"), "input failKey"},
		{"service option", w("SERVICE", "-x"), "input service"},
		{"service path", w("SERVICE", "/lib/x.so"), "input service"},
		{"service spaces inside", w("SERVICE", "files dns"), "input service"},
	}
	cases = append(cases, negtest.Inject("DATABASE", base, "input database")...)
	cases = append(cases, negtest.Inject("SERVICE", base, "input service")...)
	cases = append(cases, negtest.Inject("FAILKEY", base, "input failKey")...)
	// Shell markers are harmless in a key or split (no shell runs, split never reaches getent); a line
	// break and NUL are refused in both, and a leading - in a key, which getent would read as an option.
	for _, p := range negtest.Injections {
		if strings.ContainsAny(p[1], "\n\x00") || strings.HasPrefix(p[1], "-") {
			cases = append(cases, negtest.Case{Name: "key " + p[0], In: w("KEY", p[1]), Want: "input key"})
		}
		if strings.ContainsAny(p[1], "\n\x00") {
			cases = append(cases, negtest.Case{Name: "split " + p[0], In: w("SPLIT", p[1]), Want: "input split"})
		}
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		return dir, func(checkOnly bool) (bool, []string, error) {
			t.Setenv("MZ_TEMP", dir+"/a")
			f := &fake{stdout: passwd}
			// run is what infoout.Main calls; checkOnly comes from the input, so the flag is not passed.
			err := run(f.run)
			return false, f.calls, err
		}
	})
}

// FuzzInputs: any inputs give success or an error, never a panic, and no getent call or output after a bad input.
func FuzzInputs(f *testing.F) {
	f.Add("passwd", "root", "", "", "")
	f.Add("ahosts", "localhost", " ", "false", "files")
	f.Add("", "", "", "", "")
	f.Add("PASSWD", "-x", "a\nb", "yes", "-s")
	f.Add("passwd", "root\n", "::", "1", "dns files")
	for _, p := range negtest.Injections {
		f.Add(p[1], p[1], p[1], p[1], p[1])
		f.Add("passwd", p[1], p[1], "", "")
	}
	f.Fuzz(func(t *testing.T, database, key, split, failKey, service string) {
		in := map[string]string{"DATABASE": database, "KEY": key, "SPLIT": split, "FAILKEY": failKey, "SERVICE": service}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
			t.Setenv("INPUT_"+k, v)
		}
		t.Setenv("MZ_TEMP", t.TempDir())
		var out strings.Builder
		task.Out = &out
		defer func() { task.Out = io.Discard }()
		_, inErr := readInputs()
		fk := &fake{stdout: passwd + strings.ReplaceAll(key, "\n", "") + "\n"}
		err := run(fk.run)
		if inErr != nil && (err == nil || len(fk.calls) != 0) {
			t.Fatalf("bad input %v: run error %v, calls %q", inErr, err, fk.calls)
		}
		if err != nil && strings.Contains(out.String(), "setvariable") {
			t.Fatalf("a failed run set outputs: %s", out.String())
		}
	})
}
