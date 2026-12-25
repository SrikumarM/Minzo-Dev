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

// TestInvalidInputs: every case fails before anything runs, also check-only.
func TestInvalidInputs(t *testing.T) {
	ps := func(k, v string) map[string]string { return map[string]string{"cmd": "Get-Date", k: v} }
	withCmd := func(text string) map[string]string { return map[string]string{"cmd": text, "executable": "cmd"} }
	cases := []checktest.Case{
		{"cmd missing", map[string]string{}, "the input cmd is required"},
		{"cmd spaces", map[string]string{"cmd": "  \t "}, "the input cmd is required"},
		{"cmd newline only", map[string]string{"cmd": "\r\n\n"}, "the input cmd is required"},
		{"cmd too long for PowerShell", ps("cmd", strings.Repeat("a", 13000)), "the input cmd is too long"},
		{"cmd too long for cmd", withCmd("echo " + strings.Repeat("a", maxCmdLine)), "the input cmd"},
		{"cmd several lines for cmd", withCmd("echo a\necho b"), "the input cmd has several lines"},
		{"cmd carriage return for cmd", withCmd("echo a\recho b"), "the input cmd has several lines"},
		{"cmd several lines for another shell", map[string]string{"cmd": "-c a\nb", "executable": `C:\Tools\sh.exe`}, "the input cmd has several lines"},
		{"cmd too long for another shell", map[string]string{"cmd": strings.Repeat("a", cmdline.MaxLine), "executable": `C:\Tools\sh.exe`}, "the input cmd"},
		{"executable quote", ps("executable", `C:\a"b.exe`), "the input executable"},
		{"executable newline", ps("executable", "cmd\npwsh"), "the input executable"},
		{"executable dash", ps("executable", "-cmd"), "the input executable"},
		{"executable relative path", ps("executable", `tools\sh.exe`), "the input executable"},
		{"executable unix path", ps("executable", "/bin/sh"), "the input executable"},
		{"executable dotdot", ps("executable", `C:\Tools\..\Windows\cmd.exe`), "the input executable"},
		{"executable not found", ps("executable", "bash"), "the input executable"},
		{"executable payload", ps("executable", "cmd;echo INJECTED"), "the input executable"},
		{"executable subshell", ps("executable", "$(echo INJECTED)"), "the input executable"},
		{"executable backtick", ps("executable", "`cmd`"), "the input executable"},
		{"executable pipe", ps("executable", "cmd|x"), "the input executable"},
		{"executable ampersand", ps("executable", "cmd&x"), "the input executable"},
		{"noProfile yes", ps("noProfile", "yes"), "the input noProfile"},
		{"noProfile 1", ps("noProfile", "1"), "the input noProfile"},
		{"noProfile with another shell", map[string]string{"cmd": "x", "executable": `C:\Tools\sh.exe`, "noProfile": "true"}, "the input noProfile"},
		{"chdir relative", ps("chdir", "work"), "the input chdir"},
		{"chdir rooted without drive", ps("chdir", `\work`), "the input chdir"},
		{"chdir dotdot", ps("chdir", `C:\work\..`), "the input chdir"},
		{"chdir newline", ps("chdir", "C:\\work\n"+`C:\`), "the input chdir"},
		{"chdir missing", ps("chdir", `C:\nothere`), "the input chdir"},
		{"chdir payload", ps("chdir", `C:\$(echo INJECTED)`), "the input chdir"},
		{"chdir dash", ps("chdir", "-x"), "the input chdir"},
		{"creates dotdot", ps("creates", `..\x`), "the input creates"},
		{"creates newline", ps("creates", "x\ny"), "the input creates"},
		{"removes dotdot", ps("removes", `C:\..`), "the input removes"},
		{"removes newline", ps("removes", "x\r\ny"), "the input removes"},
		{"encoding unknown", ps("outputEncodingOverride", "utf-9"), "the input outputEncodingOverride"},
		{"encoding zero", ps("outputEncodingOverride", "0"), "the input outputEncodingOverride"},
		{"encoding negative", ps("outputEncodingOverride", "-5"), "the input outputEncodingOverride"},
		{"encoding huge", ps("outputEncodingOverride", "70000"), "the input outputEncodingOverride"},
		{"encoding not installed", ps("outputEncodingOverride", "cp9999"), "the input outputEncodingOverride"},
		{"encoding payload", ps("outputEncodingOverride", "utf-8&echo INJECTED"), "the input outputEncodingOverride"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, f)
		return f.calls, err
	})
}

// TestPayloadsStayData: the script is the user's on purpose; payloads in it reach PowerShell unchanged
// inside the encoded command, and never change the command line around it.
func TestPayloadsStayData(t *testing.T) {
	task.Out = io.Discard
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "\" -Command calc", "'@\n\"@") {
		setInputs(t, map[string]string{"cmd": p, "stdin": p})
		f := newFake()
		if err := run(&task.Run{}, f); err != nil || len(f.calls) != 1 {
			t.Fatalf("payload %q: err %v calls %q", p, err, f.calls)
		}
		head, b64, _ := strings.Cut(f.calls[0], " -EncodedCommand ")
		if head != `"`+psFile+`" -NoLogo -NonInteractive -OutputFormat Text` || strings.ContainsAny(b64, " \t\"") ||
			decodeCommand(t, b64) != scriptHead+p || f.cmds[0].Stdin != p {
			t.Errorf("payload %q: line %s", p, f.calls[0])
		}
	}
}

func FuzzInputs(f *testing.F) {
	f.Add("Get-Date", "", "", `C:\work`, "", "", "", "", "false")
	f.Add("echo hi & ver", "cmd", "true", "", `C:\done.txt`, "", "a\n", "cp850", "true")
	f.Add("-c 'ls'", `C:\Tools\sh.exe`, "", "", "", `C:\new.txt`, "", "utf-16", "false")
	f.Add("x;echo INJECTED", "cmd;echo INJECTED", "yes", "work", "..\\x", "a\nb", "$(echo INJECTED)", "utf-9", "false")
	f.Add("a\nb", "cmd", "", `C:\work\..`, "", "", "`x`", "0", "true")
	f.Add("\n", "-x", "1", `\\`, "", "", "|", "-1", "false")
	f.Add(strings.Repeat("é", 13000), "pwsh", "false", "", "", "", "", "9999", "false")
	f.Fuzz(func(t *testing.T, cmd, exe, noProfile, chdir, creates, removes, stdin, enc, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"cmd": cmd, "executable": exe, "noProfile": noProfile, "chdir": chdir, "creates": creates,
			"removes": removes, "stdin": stdin, "outputEncodingOverride": enc}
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
