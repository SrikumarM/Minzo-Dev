// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case fails before robocopy runs at all, also with checkOnly; Stat is the only
// read allowed. The fake has C:\src and D:\dst as folders.
func TestInvalidInputs(t *testing.T) {
	with := func(kv ...string) map[string]string {
		m := map[string]string{"source": `C:\src`, "destination": `D:\dst`}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "source is required"},
		{"source missing", map[string]string{"destination": `D:\dst`}, "source is required"},
		{"destination missing", map[string]string{"source": `C:\src`}, "destination is required"},
		{"source spaces", with("source", "   "), "source is required"},
		{"source new line only", with("source", "\n"), "source is required"},
		{"destination tab only", with("destination", "\t"), "destination is required"},
		{"source relative", with("source", "src"), "the input source"},
		{"source dot relative", with("source", `.\src`), "the input source"},
		{"source parent", with("source", `..\src`), "the input source"},
		{"source dot-dot inside", with("source", `C:\a\..\Windows`), "the input source"},
		{"source drive relative", with("source", `C:src`), "the input source"},
		{"source rooted without drive", with("source", `\src`), "the input source"},
		{"source unix path", with("source", `/etc`), "the input source"},
		{"source switch", with("source", `/MIR`), "the input source"},
		{"source dash", with("source", `-src`), "the input source"},
		{"source device path", with("source", `\\?\C:\src`), "the input source"},
		{"source device name", with("source", `C:\src\NUL`), "the input source"},
		{"source server only", with("source", `\\server`), "the input source"},
		{"source with a new line", with("source", "C:\\src\nD:\\x"), "the input source"},
		{"source pipe", with("source", `C:\src|echo INJECTED`), "the input source"},
		{"source quote", with("source", `C:\src" /MIR "`), "the input source"},
		{"source control character", with("source", "C:\\src\x01"), "the input source"},
		{"destination trailing dot", with("destination", `D:\dst.`), "the input destination"},
		{"destination wildcard", with("destination", `D:\d*`), "the input destination"},
		{"destination stream", with("destination", `D:\dst:x`), "the input destination"},
		{"destination equals source", with("destination", `c:/SRC/`), "source and destination are the same"},
		{"destination inside source", with("destination", `C:\src\copy`), "is inside the source"},
		{"source inside destination", with("source", `D:\dst\in`), "holds the source"},
		{"destination drive root", with("destination", `E:\`), "the root of a drive or share"},
		{"destination share root", with("destination", `\\fs\share`), "the root of a drive or share"},
		{"destination Windows folder", with("destination", `C:\Windows`), "in the Windows folder"},
		{"destination in System32", with("destination", `c:\windows\system32\x`), "in the Windows folder"},
		{"mode unknown", with("mode", "sync"), "the input mode"},
		{"mode payload", with("mode", "copy;echo INJECTED"), "the input mode"},
		{"mirror without recurse", with("mode", "mirror", "recurse", "false"), "the inputs mode and recurse conflict"},
		{"recurse yes", with("recurse", "yes"), "the input recurse"},
		{"recurse 1", with("recurse", "1"), "the input recurse"},
		{"retries abc", with("retries", "abc"), "the input retries"},
		{"retries negative", with("retries", "-1"), "the input retries"},
		{"retries huge", with("retries", "99999999999999999999"), "the input retries"},
		{"retries too many", with("retries", "101"), "the input retries"},
		{"retries payload", with("retries", "1 /MIR"), "the input retries"},
		{"wait too long", with("wait", "601"), "the input wait"},
		{"wait fraction", with("wait", "1.5"), "the input wait"},
		{"wait payload", with("wait", "$(echo INJECTED)"), "the input wait"},
		{"multithread zero", with("multithread", "0"), "the input multithread"},
		{"multithread too many", with("multithread", "129"), "the input multithread"},
		{"multithread word", with("multithread", "max"), "the input multithread"},
		{"files switch", with("files", "/MIR"), "the input files"},
		{"files switch on a later line", with("files", "*.dll\n/PURGE"), "the input files"},
		{"files dash", with("files", "-x"), "the input files"},
		{"files path", with("files", `bin\*.dll`), "the input files"},
		{"files pipe", with("files", "*.dll|echo INJECTED"), "the input files"},
		{"files quote", with("files", `a"b`), "the input files"},
		{"files dots", with("files", ".."), "the input files"},
		{"files control character", with("files", "a\x1bb"), "the input files"},
		{"exclude files switch", with("excludeFiles", "/XD"), "the input excludeFiles"},
		{"exclude files drive", with("excludeFiles", "C:x"), "the input excludeFiles"},
		{"exclude dirs switch", with("excludeDirs", "/S"), "the input excludeDirs"},
		{"exclude dirs dash", with("excludeDirs", "-x"), "the input excludeDirs"},
		{"exclude dirs relative path", with("excludeDirs", `obj\Debug`), "the input excludeDirs"},
		{"exclude dirs dot-dot", with("excludeDirs", `C:\src\..\x`), "the input excludeDirs"},
		{"exclude dirs pipe", with("excludeDirs", "a|b"), "the input excludeDirs"},
		{"check only maybe", with("checkOnly", "maybe"), "the input checkOnly"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake(1, sum(english, [6]int{1, 1}, [6]int{1, 1}))
		// checkOnly goes through task.Main in the agent; read it here as Main does.
		if _, _, err := task.Bool("checkOnly"); err != nil {
			return nil, err
		}
		err := run(r, f)
		var calls []string
		for _, c := range f.calls {
			calls = append(calls, strings.Join(c, " "))
		}
		return calls, err
	})
}

var fuzzInputs = []string{"source", "destination", "mode", "files", "excludeFiles", "excludeDirs", "recurse", "retries", "wait", "multithread"}

// switches are the robocopy switches this task may pass.
var switches = []string{"/MIR", "/E", "/R:", "/W:", "/MT:", "/L", "/NP", "/NDL", "/NJH", "/BYTES", "/UNICODE", "/XF", "/XD"}

// FuzzInputs: any inputs either fail with no robocopy run, or give one run whose only switches are the
// task's own, with no control character, and the destination neither the source nor inside or above it.
func FuzzInputs(f *testing.F) {
	f.Add(`C:\src`, `D:\dst`, "mirror", "*.dll", "*.pdb", "obj", "true", "1", "1", "8")
	f.Add(`\\fs\share\a`, `D:\dst`, "copy", "", "", `C:\src\cache`, "", "", "", "")
	f.Add(`C:\src`, `C:\src\x`, "copy", "", "", "", "", "", "", "")
	f.Add(`D:\dst\x`, `D:\dst`, "copy", "", "", "", "", "", "", "")
	f.Add(`C:\src`, `E:\`, "copy", "", "", "", "", "", "", "")
	f.Add(`C:\src`, `C:\Windows\x`, "copy", "", "", "", "", "", "", "")
	f.Add(`C:\src`, `D:\dst`, "mirror", "", "", "", "false", "", "", "")
	f.Add(`C:\src`, `D:\dst`, "copy", "/MIR", "-x", "/S", "yes", "-1", "abc", "0")
	f.Add("C:\\src\n/MIR", "D:\\dst\x00", "copy;echo INJECTED", "$(echo INJECTED)", "a`b", `a"b`, "", "99999999999999999999", "1 /W:0", "129")
	f.Add(`..\src`, `\\?\D:\dst`, "", "*.dll\n/PURGE", "x|y", `obj\Debug`, "", "", "", "")
	f.Fuzz(func(t *testing.T, src, dst, mode, files, exclF, exclD, recurse, retries, wait, threads string) {
		task.Out = &strings.Builder{}
		for i, v := range []string{src, dst, mode, files, exclF, exclD, recurse, retries, wait, threads} {
			// os.Setenv refuses a NUL byte, as Windows does, so the agent could never pass one either.
			v = strings.ReplaceAll(v, "\x00", "")
			key := "INPUT_" + task.EnvName(fuzzInputs[i])
			old, had := os.LookupEnv(key)
			os.Setenv(key, v)
			defer func() {
				if had {
					os.Setenv(key, old)
				} else {
					os.Unsetenv(key)
				}
			}()
		}
		fk := &fake{paths: map[string]bool{}, code: 1, out: sum(english, [6]int{1, 1}, [6]int{1, 1})}
		fk.statDirs = true
		r := &task.Run{}
		err := run(r, fk)
		if err != nil {
			if len(fk.calls) > 0 || r.Changed {
				t.Fatalf("error %v after robocopy ran %q", err, fk.calls)
			}
			return
		}
		if len(fk.calls) != 1 {
			t.Fatalf("%d robocopy runs", len(fk.calls))
		}
		a := fk.calls[0]
		for i, s := range a {
			if strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				t.Fatalf("argument %d %q holds a control character", i, s)
			}
			if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "/") && !slices.ContainsFunc(switches, func(w string) bool {
				return s == w || strings.HasSuffix(w, ":") && strings.HasPrefix(s, w)
			}) {
				t.Fatalf("argument %d %q could be read as a switch: %q", i, s, a)
			}
		}
		s, d := strings.ToLower(a[0]), strings.ToLower(a[1])
		if s == d || inside(s, d) || inside(d, s) || root(a[1]) || inside(d, `c:\windows`) {
			t.Fatalf("source %q and destination %q passed", a[0], a[1])
		}
	})
}
