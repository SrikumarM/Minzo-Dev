// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case fails on its inputs before the fake's changing calls, which it records.
// The fake starts with automatic management on, so a case that got through would make a change.
func TestInvalidInputs(t *testing.T) {
	sizes := func(in, max string) map[string]string {
		return map[string]string{"drive": "C", "initialSize": in, "maximumSize": max}
	}
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "drive is required"},
		{"drive empty", map[string]string{"drive": ""}, "drive is required"},
		{"drive spaces", map[string]string{"drive": "   "}, "drive is required"},
		{"drive newline only", map[string]string{"drive": "\n"}, "drive is required"},
		{"automatic false alone", map[string]string{"automatic": "false"}, "drive is required"},
		{"state only", map[string]string{"state": "absent"}, "drive is required"},
		{"drive two letters", map[string]string{"drive": "CD"}, "the input drive"},
		{"drive a digit", map[string]string{"drive": "1"}, "the input drive"},
		{"drive a path", map[string]string{"drive": `C:\`}, "the input drive"},
		{"drive a file name", map[string]string{"drive": `C:\pagefile.sys`}, "the input drive"},
		{"drive relative", map[string]string{"drive": `..\C`}, "the input drive"},
		{"drive dotdot", map[string]string{"drive": ".."}, "the input drive"},
		{"drive UNC", map[string]string{"drive": `\\server\share`}, "the input drive"},
		{"drive device", map[string]string{"drive": `\\.\C:`}, "the input drive"},
		{"drive root", map[string]string{"drive": `\`}, "the input drive"},
		{"drive colon only", map[string]string{"drive": ":"}, "the input drive"},
		{"drive two colons", map[string]string{"drive": "C::"}, "the input drive"},
		{"drive non-ASCII letter", map[string]string{"drive": "É"}, "the input drive"},
		{"drive with a newline", map[string]string{"drive": "C\nD"}, "the input drive"},
		{"automatic yes", map[string]string{"automatic": "yes"}, "the input automatic"},
		{"automatic 1", map[string]string{"automatic": "1", "drive": "C"}, "the input automatic"},
		{"checkOnly-like value in automatic", map[string]string{"automatic": "on"}, "the input automatic"},
		{"state unknown", map[string]string{"drive": "C", "state": "removed"}, "the input state"},
		{"state injection", map[string]string{"drive": "C", "state": "present;echo INJECTED"}, "the input state"},
		{"automatic true with a drive", map[string]string{"automatic": "true", "drive": "C"}, "the input automatic"},
		{"automatic true with sizes", map[string]string{"automatic": "true", "initialSize": "16", "maximumSize": "16"}, "the input automatic"},
		{"automatic true with absent", map[string]string{"automatic": "true", "state": "absent"}, "the input automatic"},
		{"absent with sizes", map[string]string{"drive": "C", "state": "absent", "initialSize": "16", "maximumSize": "32"}, "the input state is absent"},
		{"initial only", map[string]string{"drive": "C", "initialSize": "16"}, "initialSize and maximumSize together"},
		{"maximum only", map[string]string{"drive": "C", "maximumSize": "16"}, "initialSize and maximumSize together"},
		{"initial abc", sizes("abc", "16"), "the input initialSize"},
		{"maximum abc", sizes("16", "abc"), "the input maximumSize"},
		{"initial -1", sizes("-1", "16"), "the input initialSize"},
		{"maximum -16", sizes("16", "-16"), "the input maximumSize"},
		{"initial below 16", sizes("15", "16"), "the input initialSize"},
		{"initial 1", sizes("1", "1"), "the input initialSize"},
		{"maximum huge", sizes("16", "99999999999999999999"), "the input maximumSize"},
		{"maximum over 16 TiB", sizes("16", "16777217"), "the input maximumSize"},
		{"initial over uint32", sizes("4294967296", "4294967296"), "the input initialSize"},
		{"initial float", sizes("16.5", "32"), "the input initialSize"},
		{"initial hex", sizes("0x10", "32"), "the input initialSize"},
		{"initial with unit", sizes("16MB", "32"), "the input initialSize"},
		{"initial whitespace inside", sizes("1 6", "32"), "the input initialSize"},
		{"initial with a newline", sizes("16\n32", "32"), "the input initialSize"},
		{"initial over maximum", sizes("4096", "2048"), "larger than the input maximumSize"},
		{"initial 0 maximum set", sizes("0", "2048"), "inputs initialSize and maximumSize are 0 and 2048"},
		{"initial set maximum 0", sizes("2048", "0"), "inputs initialSize and maximumSize are 2048 and 0"},
		{"initial spaces", sizes("   ", "16"), "initialSize and maximumSize together"},
	}
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "`", `'`, `"`, "|", "&", "C\n", "C:;x", "-C", "--", "C|x", "C&x") {
		cases = append(cases,
			checktest.Case{Name: "drive " + p, Inputs: map[string]string{"drive": p}, Want: "the input drive"},
			checktest.Case{Name: "absent drive " + p, Inputs: map[string]string{"drive": p, "state": "absent"}, Want: "the input drive"},
			checktest.Case{Name: "initialSize " + p, Inputs: sizes(p, "32"), Want: "the input initialSize"},
			checktest.Case{Name: "maximumSize " + p, Inputs: sizes("16", p), Want: "the input maximumSize"},
			checktest.Case{Name: "automatic " + p, Inputs: map[string]string{"automatic": p, "drive": "C"}, Want: "the input automatic"},
		)
	}
	// "C\n" trims to a valid drive, as the agent trims every input; it is no bad case.
	cases = slices.DeleteFunc(cases, func(c checktest.Case) bool { return c.Name == "drive C\n" || c.Name == "absent drive C\n" })
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{st: settings{Automatic: true}, afterOff: []pageFile{{`C:\pagefile.sys`, 0, 0}}, fixed: fixedCD}
		err := run(r, f)
		if err != nil && f.reads > 0 {
			f.calls = append(f.calls, "read before the input checks failed")
		}
		return f.calls, err
	})
}

// TestNUL: an environment variable cannot hold NUL, so the agent never passes one; the checks refuse it anyway.
func TestNUL(t *testing.T) {
	if _, err := drive("C\x00"); err == nil || !strings.Contains(err.Error(), "the input drive") {
		t.Errorf("drive: %v", err)
	}
	if _, err := sizeInput("initialSize", "16\x00"); err == nil || !strings.Contains(err.Error(), "the input initialSize") {
		t.Errorf("size: %v", err)
	}
}

// FuzzInputs: any inputs either succeed or fail; after a failure no changing call was made.
func FuzzInputs(f *testing.F) {
	f.Add("", "C", "present", "1024", "4096", false)
	f.Add("true", "", "present", "", "", false)
	f.Add("false", "D:", "absent", "", "", true)
	f.Add("", "", "", "", "", false)
	f.Add("yes", "C", "present", "16", "16", false)
	f.Add("", "x;echo INJECTED", "present", "16", "16", false)
	f.Add("", "$(echo INJECTED)", "absent", "", "", false)
	f.Add("", "C", "present", "-1", "99999999999999999999", false)
	f.Add("", "C", "present", "4096", "2048", false)
	f.Add("", "C", "present", "0", "16", false)
	f.Add("true", "C", "absent", "16", "", false)
	f.Add("", "-C", "present", "`", "\x00", true)
	f.Add("", `\\.\C:`, "bogus", "16\n", "|", false)
	f.Fuzz(func(t *testing.T, automatic, drive, state, initial, maximum string, checkOnly bool) {
		for _, v := range []string{automatic, drive, state, initial, maximum} {
			if strings.ContainsRune(v, 0) {
				t.Skip("an environment variable cannot hold NUL") // covered by TestInvalidInputs through the check
			}
		}
		task.Out = io.Discard
		setInputs(t, map[string]string{"automatic": automatic, "drive": drive, "state": state, "initialSize": initial, "maximumSize": maximum})
		fk := &fake{st: settings{Automatic: true}, afterOff: []pageFile{{`C:\pagefile.sys`, 0, 0}}, fixed: fixedCD}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk)
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("error %v after changing calls %q", err, fk.calls)
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		if err == nil {
			if _, verr := inputs(); verr != nil {
				t.Fatalf("run succeeded but the inputs fail: %v", verr)
			}
		}
	})
}
