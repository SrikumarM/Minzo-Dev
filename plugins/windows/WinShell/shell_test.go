// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"unicode/utf16"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

const psFile = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`

// decodeCommand is the reverse of encodeCommand.
func decodeCommand(t *testing.T, b64 string) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(b)%2 != 0 {
		t.Fatalf("not UTF-16LE base64: %q %v", b64, err)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return string(utf16.Decode(u))
}

// script is the script an encoded PowerShell command line carries.
func script(t *testing.T, line string) string {
	t.Helper()
	_, b64, ok := strings.Cut(line, " -EncodedCommand ")
	if !ok {
		t.Fatalf("no -EncodedCommand in %s", line)
	}
	return decodeCommand(t, b64)
}

func TestPowerShell(t *testing.T) {
	log := capture(t)
	text := "using namespace System.IO\n$x = 'it''s \"quoted\" & `tick` $(Get-Date) é 😀'\r\nWrite-Output $x | Out-String"
	setInputs(t, map[string]string{"cmd": text, "chdir": `C:\work`, "stdin": "in\n"})
	f := newFake()
	f.res = cmdrun.Result{Stdout: "out"}
	r := &task.Run{}
	if err := run(r, f); err != nil {
		t.Fatal(err)
	}
	if !r.Changed || len(f.cmds) != 1 {
		t.Fatalf("changed %v calls %q", r.Changed, f.calls)
	}
	c := f.cmds[0]
	if want := `"` + psFile + `" -NoLogo -NonInteractive -OutputFormat Text -EncodedCommand `; !strings.HasPrefix(c.Line, want) {
		t.Errorf("line %s, want it to start with %s", c.Line, want)
	}
	if got := script(t, c.Line); got != scriptHead+text {
		t.Errorf("script %q, want %q", got, scriptHead+text)
	}
	if c.Dir != `C:\work` || c.Stdin != "in\n" || len(c.Argv) > 0 {
		t.Errorf("cmd %+v", c)
	}
	if !strings.Contains(log.String(), "PowerShell script:\n  using namespace System.IO\n  $x = ") {
		t.Errorf("log does not show the script: %s", log)
	}
	if got, _ := output(log.String(), "stdout"); got != "out" {
		t.Errorf("stdout %q", got)
	}
}

func TestShellKinds(t *testing.T) {
	for _, tc := range []struct {
		name, exe, noProfile, text, want string
	}{
		{"pwsh", "pwsh", "", "Get-Date", `"C:\Program Files\PowerShell\7\pwsh.exe" -NoLogo -NonInteractive -OutputFormat Text -EncodedCommand `},
		{"powershell no profile", "", "true", "Get-Date", `"` + psFile + `" -NoLogo -NonInteractive -NoProfile -OutputFormat Text -EncodedCommand `},
		{"pwsh path", `C:\pwsh.exe`, "false", "Get-Date", `"C:\pwsh.exe" -NoLogo -NonInteractive -OutputFormat Text -EncodedCommand `},
		{"cmd", "cmd", "", `echo "a b" & ver > "C:\out dir\x.txt"`, `"C:\Windows\system32\cmd.exe" /s /c "echo "a b" & ver > "C:\out dir\x.txt""`},
		{"cmd no autorun", "CMD.EXE", "true", "echo %PATH%", `"C:\Windows\system32\cmd.exe" /d /s /c "echo %PATH%"`},
		{"other", `C:\Tools\sh.exe`, "", "-c 'echo hi; ls'", `"C:\Tools\sh.exe" -c 'echo hi; ls'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture(t)
			setInputs(t, map[string]string{"cmd": tc.text, "executable": tc.exe, "noProfile": tc.noProfile})
			f := newFake()
			if err := run(&task.Run{}, f); err != nil {
				t.Fatal(err)
			}
			if len(f.calls) != 1 {
				t.Fatalf("calls %q", f.calls)
			}
			line := f.calls[0]
			if strings.HasSuffix(tc.want, "-EncodedCommand ") {
				if !strings.HasPrefix(line, tc.want) || script(t, line) != scriptHead+tc.text {
					t.Errorf("line %s, want %s<encoded>", line, tc.want)
				}
			} else if line != tc.want {
				t.Errorf("line %s, want %s", line, tc.want)
			}
		})
	}
}

// TestHeadHidesScript: cmdrun logs the first 200 bytes of the line; with the shortest PowerShell line
// they hold only the encoded head, the same for every script, so no part of a script reaches the log encoded.
func TestHeadHidesScript(t *testing.T) {
	var first string
	for _, text := range []string{"a", "$password = 'hunter2'", strings.Repeat("x", 500)} {
		for _, exe := range []string{`C:\pwsh.exe`, "powershell.exe"} {
			line, err := shell{text: text, kind: powershell}.line(exe)
			if err != nil || len(line) < 200 {
				t.Fatalf("line %s, %v", line, err)
			}
			if exe == `C:\pwsh.exe` {
				if first == "" {
					first = line[:200]
				} else if line[:200] != first {
					t.Errorf("the first 200 bytes differ by script:\n%s\n%s", first, line[:200])
				}
			}
			_, b64, _ := strings.Cut(line[:200], " -EncodedCommand ")
			if 4*len(scriptHead)*2/3 < len(b64) {
				t.Errorf("%s: %d base64 characters are logged, more than the head's %d", exe, len(b64), 4*len(scriptHead)*2/3)
			}
		}
	}
}

func TestEncodeCommand(t *testing.T) {
	if got := encodeCommand("dir"); got != "ZABpAHIA" {
		t.Errorf("encodeCommand(dir) = %s", got)
	}
	if got := decodeCommand(t, encodeCommand("é😀\r\n")); got != "é😀\r\n" {
		t.Errorf("round trip %q", got)
	}
}

func TestCheckOnlyRunsNothing(t *testing.T) {
	log := capture(t)
	setInputs(t, map[string]string{"cmd": "Remove-Item C:\\minzo-plugin-test\\x"})
	f := newFake()
	r := &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil {
		t.Fatal(err)
	}
	if !r.Changed || len(f.calls) != 0 || !strings.Contains(log.String(), "Would run") {
		t.Errorf("changed %v calls %q log %s", r.Changed, f.calls, log)
	}
}

func TestGates(t *testing.T) {
	for _, tc := range []struct {
		gate, path string
		runs       bool
	}{{"creates", `C:\done.txt`, false}, {"creates", `C:\new.txt`, true}, {"removes", `C:\done.txt`, true}, {"removes", `C:\new.txt`, false}} {
		for _, checkOnly := range []bool{false, true} {
			log := capture(t)
			setInputs(t, map[string]string{"cmd": "echo hi", "executable": "cmd", "creates": "", "removes": ""})
			setInputs(t, map[string]string{tc.gate: tc.path})
			f := newFake()
			r := &task.Run{CheckOnly: checkOnly}
			if err := run(r, f); err != nil {
				t.Fatal(err)
			}
			wantCalls := 0
			if tc.runs && !checkOnly {
				wantCalls = 1
			}
			skipped, _ := output(log.String(), "skipped")
			if r.Changed != tc.runs || len(f.calls) != wantCalls || skipped != map[bool]string{true: "false", false: "true"}[tc.runs] {
				t.Errorf("%s %s checkOnly %v: changed %v calls %q skipped %s", tc.gate, tc.path, checkOnly, r.Changed, f.calls, skipped)
			}
		}
	}
}

func TestMissingShell(t *testing.T) {
	for _, exe := range []string{"bash", `C:\nothere\pwsh.exe`} {
		capture(t)
		setInputs(t, map[string]string{"cmd": "echo hi", "executable": exe})
		f := newFake()
		r := &task.Run{}
		err := run(r, f)
		if err == nil || !strings.Contains(err.Error(), "the input executable was not found") || r.Changed || len(f.calls) > 0 {
			t.Errorf("%s: err %v changed %v calls %q", exe, err, r.Changed, f.calls)
		}
	}
	// powershell.exe missing too, the default.
	capture(t)
	setInputs(t, map[string]string{"cmd": "echo hi", "executable": ""})
	f := newFake()
	delete(f.files, "powershell.exe")
	if err := run(&task.Run{}, f); err == nil || !strings.Contains(err.Error(), "powershell.exe") || len(f.calls) > 0 {
		t.Errorf("default shell missing: err %v calls %q", err, f.calls)
	}
}

// TestFailureSetsOutputs: a failing script fails the step with rc and a cleaned stderr set.
func TestFailureSetsOutputs(t *testing.T) {
	log := capture(t)
	setInputs(t, map[string]string{"cmd": "Write-Error boom; exit 4"})
	f := newFake()
	f.res = cmdrun.Result{RC: 4, Stderr: clixmlSample}
	f.err = errors.New("the command exited with code 4")
	r := &task.Run{}
	if err := run(r, f); err == nil || !r.Changed {
		t.Fatalf("err %v changed %v", err, r.Changed)
	}
	if rc, _ := output(log.String(), "rc"); rc != "4" {
		t.Errorf("rc %q", rc)
	}
	if e, _ := output(log.String(), "stderr"); e != task.Escape("boom\r\nAt line:2 char:1") {
		t.Errorf("stderr %q", e)
	}
	// cmd's stderr is never read as CLIXML.
	log = capture(t)
	setInputs(t, map[string]string{"executable": "cmd", "cmd": "type nothere"})
	f = newFake()
	f.res = cmdrun.Result{RC: 1, Stderr: clixmlSample}
	f.err = errors.New("the command exited with code 1")
	run(&task.Run{}, f)
	if e, _ := output(log.String(), "stderr"); e != task.Escape(clixmlSample) {
		t.Errorf("cmd stderr %q", e)
	}
}

func TestOutputEncoding(t *testing.T) {
	log := capture(t)
	setInputs(t, map[string]string{"cmd": "wmic os get caption", "outputEncodingOverride": "utf-16"})
	f := newFake()
	f.res = cmdrun.Result{Stdout: "\xff\xfeo\x00k\x00\r\x00\n\x00"}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	if got, _ := output(log.String(), "stdout"); got != "ok" {
		t.Errorf("stdout %q", got)
	}
}

const clixmlSample = "#< CLIXML\r\n<Objs Version=\"1.1.0.1\" xmlns=\"http://schemas.microsoft.com/powershell/2004/04\">" +
	"<Obj S=\"progress\" RefId=\"0\"><TN RefId=\"0\"><T>System.Management.Automation.PSCustomObject</T></TN>" +
	"<MS><I64 N=\"SourceId\">1</I64><PR N=\"Record\"><AV>Preparing modules for first use.</AV><S N=\"x\">no</S></PR></MS></Obj>" +
	"<S S=\"Error\">boom_x000D__x000A_</S><S S=\"Error\">At line:2 char:1_x000D__x000A_</S></Objs>"

func TestClixmlText(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{clixmlSample, "boom\r\nAt line:2 char:1"},
		{"plain error", "plain error"},
		{"#< CLIXML\r\n<Objs><S S=\"warning\">caf_x00E9_ _xD83D__xDE00_ a_b _x12_</S></Objs>", "café 😀 a_b _x12_"},
		{"#< CLIXML\r\n<Objs><S S=\"Error\">open", "#< CLIXML\r\n<Objs><S S=\"Error\">open"},
		{"#< CLIXML\r\n<Objs><S S=\"Error\">a &amp; b</S></Objs>\r\n#< CLIXML\r\n<Objs><S S=\"Error\">c</S></Objs>", "a & bc"},
		{"", ""},
	} {
		if got := clixmlText(tc.in); got != tc.want {
			t.Errorf("clixmlText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
