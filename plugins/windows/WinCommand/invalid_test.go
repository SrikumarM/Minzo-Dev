// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
	"minzo.dev/plugins/windows/internal/cmdline"
)

// TestInvalidInputs: every case fails before any command runs, also check-only.
func TestInvalidInputs(t *testing.T) {
	cmd := func(k, v string) map[string]string { return map[string]string{"cmd": "whoami", k: v} }
	long := strings.Repeat("a", cmdline.MaxLine)
	cases := []checktest.Case{
		{"nothing to run", map[string]string{}, "cmd or the input argv is required"},
		{"cmd spaces", map[string]string{"cmd": "   "}, "cmd or the input argv is required"},
		{"cmd newline only", map[string]string{"cmd": "\n"}, "cmd or the input argv is required"},
		{"argv blank lines", map[string]string{"argv": "\n \n\t\n"}, "cmd or the input argv is required"},
		{"cmd and argv", map[string]string{"cmd": "whoami", "argv": "whoami"}, "not both"},
		{"cmd two lines", map[string]string{"cmd": "whoami\nwhoami /all"}, "the input cmd"},
		{"cmd carriage return", map[string]string{"cmd": "whoami\r/all"}, "the input cmd"},
		{"cmd quote not closed", map[string]string{"cmd": `"C:\Program Files\x.exe /q`}, "the input cmd"},
		{"cmd empty program", map[string]string{"cmd": `"" /q`}, "the input cmd names no program"},
		{"cmd program dash", map[string]string{"cmd": "-x whoami"}, "the input cmd"},
		{"cmd too long", map[string]string{"cmd": "whoami " + long}, "the input cmd"},
		{"cmd unknown program", map[string]string{"cmd": "x;echo INJECTED"}, "the input cmd"},
		{"cmd payload program", map[string]string{"cmd": "$(echo INJECTED)"}, "the input cmd"},
		{"cmd backtick program", map[string]string{"cmd": "`whoami`"}, "the input cmd"},
		{"cmd pipe program", map[string]string{"cmd": "|whoami"}, "the input cmd"},
		{"argv program quote", map[string]string{"argv": "who\"ami\n/all"}, "the input argv"},
		{"argv program dash", map[string]string{"argv": "-whoami"}, "the input argv"},
		{"argv too long", map[string]string{"argv": "whoami\n" + long}, "the input argv"},
		{"argv batch file", map[string]string{"argv": "setup.bat\nx&echo INJECTED"}, "the input argv"},
		{"argv unknown program", map[string]string{"argv": "x&echo INJECTED"}, "the input argv"},
		{"chdir relative", cmd("chdir", `work`), "the input chdir"},
		{"chdir dot", cmd("chdir", "."), "the input chdir"},
		{"chdir rooted without drive", cmd("chdir", `\work`), "the input chdir"},
		{"chdir unix", cmd("chdir", "/tmp"), "the input chdir"},
		{"chdir dotdot", cmd("chdir", `C:\work\..\Windows`), "the input chdir"},
		{"chdir newline", cmd("chdir", "C:\\work\nC:\\"), "the input chdir"},
		{"chdir missing", cmd("chdir", `C:\nothere`), "the input chdir"},
		{"chdir payload", cmd("chdir", `C:\x;echo INJECTED`), "the input chdir"},
		{"chdir dash", cmd("chdir", "-x"), "the input chdir"},
		{"creates dotdot", cmd("creates", `..\done.txt`), "the input creates"},
		{"creates newline", cmd("creates", "a\nb"), "the input creates"},
		{"removes dotdot", cmd("removes", `C:\a\..\..\b`), "the input removes"},
		{"removes newline", cmd("removes", "a\r\nb"), "the input removes"},
		{"encoding unknown", cmd("outputEncodingOverride", "utf-9"), "the input outputEncodingOverride"},
		{"encoding zero", cmd("outputEncodingOverride", "0"), "the input outputEncodingOverride"},
		{"encoding negative", cmd("outputEncodingOverride", "-1"), "the input outputEncodingOverride"},
		{"encoding huge", cmd("outputEncodingOverride", "99999999999999999999"), "the input outputEncodingOverride"},
		{"encoding word", cmd("outputEncodingOverride", "abc"), "the input outputEncodingOverride"},
		{"encoding not installed", cmd("outputEncodingOverride", "9999"), "the input outputEncodingOverride"},
		{"encoding payload", cmd("outputEncodingOverride", "utf-8;echo INJECTED"), "the input outputEncodingOverride"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, f)
		return f.calls, err
	})
}

// TestCheckOnlyInput: a checkOnly that is not true or false fails as task.Main reads it, before run.
func TestCheckOnlyInput(t *testing.T) {
	t.Setenv("INPUT_CHECKONLY", "yes")
	if _, _, err := task.Bool("checkOnly"); err == nil || !strings.Contains(err.Error(), "checkOnly") {
		t.Errorf("err %v", err)
	}
}

// TestPayloadsStayData: payloads in arguments, stdin and the gates are data. They reach the program as
// written, and no shell reads them.
func TestPayloadsStayData(t *testing.T) {
	task.Out = io.Discard
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "x\"y", `\"`, "'") {
		setInputs(t, map[string]string{"argv": "whoami\n" + p, "stdin": p, "creates": `C:\new` + p})
		f := newFake()
		if err := run(&task.Run{}, f); err != nil || len(f.calls) != 1 {
			t.Fatalf("payload %q: err %v calls %q", p, err, f.calls)
		}
		if back := parseLine(f.calls[0]); len(back) != 2 || back[1] != p || f.cmds[0].Stdin != p {
			t.Errorf("payload %q: line %s splits to %q; stdin %q", p, f.calls[0], back, f.cmds[0].Stdin)
		}
	}
}

func FuzzInputs(f *testing.F) {
	f.Add("whoami /all", "", `C:\work`, "", "", "a\n", "", "false")
	f.Add("", "whoami\n/groups", "", `C:\done.txt`, "", "", "utf-16", "true")
	f.Add("", "C:\\Program Files\\App\\app.exe\na b\n\"q\"", "", "", `C:\new.txt`, "", "cp437", "false")
	f.Add("x;echo INJECTED", "", "work", "..\\x", "", "", "utf-9", "false")
	f.Add("whoami", "whoami", `C:\work\..`, "a\nb", "", "$(echo INJECTED)", "0", "true")
	f.Add("\"whoami", "-x", `\\`, "", "a\r\nb", "`x`", "-1", "false")
	f.Add("", "setup.bat\nx&echo INJECTED", "", "", "", "|", "9999", "false")
	f.Fuzz(func(t *testing.T, cmd, argv, chdir, creates, removes, stdin, enc, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"cmd": cmd, "argv": argv, "chdir": chdir, "creates": creates, "removes": removes,
			"stdin": stdin, "outputEncodingOverride": enc}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL character")
			}
		}
		setInputs(t, in)
		fk := newFake()
		r := &task.Run{CheckOnly: checkOnly == "true"}
		err := run(r, fk)
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %q", err, fk.calls)
		}
		if r.CheckOnly && len(fk.calls) > 0 {
			t.Fatalf("check-only run made the changing calls %q", fk.calls)
		}
		if err == nil && !r.CheckOnly && r.Changed != (len(fk.calls) == 1) {
			t.Fatalf("changed %v with the calls %q", r.Changed, fk.calls)
		}
	})
}
