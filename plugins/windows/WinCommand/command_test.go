// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

func TestRunCommandLine(t *testing.T) {
	log := capture(t)
	setInputs(t, map[string]string{"cmd": `whoami /groups /fo "csv"`, "chdir": `C:\work`, "stdin": "a\nb\n"})
	f := newFake()
	f.res = cmdrun.Result{RC: 0, Stdout: "out", Stderr: "warn"}
	r := &task.Run{}
	if err := run(r, f); err != nil {
		t.Fatal(err)
	}
	if !r.Changed || len(f.cmds) != 1 {
		t.Fatalf("changed %v, calls %q", r.Changed, f.calls)
	}
	c := f.cmds[0]
	if c.Line != `whoami /groups /fo "csv"` || len(c.Argv) != 0 || c.Dir != `C:\work` || c.Stdin != "a\nb\n" {
		t.Errorf("cmd %+v", c)
	}
	for name, want := range map[string]string{"rc": "0", "stdout": "out", "stderr": "warn", "skipped": "false"} {
		if got, _ := output(log.String(), name); got != want {
			t.Errorf("output %s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"start", "end", "delta"} {
		if v, ok := output(log.String(), name); !ok || v == "" {
			t.Errorf("output %s not set", name)
		}
	}
}

func TestRunArgv(t *testing.T) {
	capture(t)
	setInputs(t, map[string]string{"argv": "C:\\Program Files\\App\\app.exe\r\n\r\n--name\n  two words  \nC:\\dir with space\\\nsay \"hi\"\n"})
	f := newFake()
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	want := `"C:\Program Files\App\app.exe" --name "two words" "C:\dir with space\\" "say \"hi\""`
	if len(f.calls) != 1 || f.calls[0] != want {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
}

func TestCheckOnlyRunsNothing(t *testing.T) {
	log := capture(t)
	setInputs(t, map[string]string{"cmd": "whoami"})
	f := newFake()
	r := &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil {
		t.Fatal(err)
	}
	if !r.Changed || len(f.calls) != 0 || !strings.Contains(log.String(), "Would run whoami") {
		t.Errorf("changed %v calls %q log %s", r.Changed, f.calls, log)
	}
	if _, ok := output(log.String(), "start"); ok {
		t.Error("start set for a run that did not happen")
	}
}

func TestGates(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   map[string]string
		runs bool
	}{
		{"creates exists", map[string]string{"creates": `C:\done.txt`}, false},
		{"creates missing", map[string]string{"creates": `C:\new.txt`}, true},
		{"removes exists", map[string]string{"removes": `C:\done.txt`}, true},
		{"removes missing", map[string]string{"removes": `C:\new.txt`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, checkOnly := range []bool{false, true} {
				log := capture(t)
				tc.in["cmd"] = "whoami"
				setInputs(t, tc.in)
				f := newFake()
				r := &task.Run{CheckOnly: checkOnly}
				if err := run(r, f); err != nil {
					t.Fatal(err)
				}
				if r.Changed != tc.runs || len(f.calls) != map[bool]int{true: 1}[tc.runs && !checkOnly] {
					t.Errorf("checkOnly %v: changed %v calls %q", checkOnly, r.Changed, f.calls)
				}
				if got, _ := output(log.String(), "skipped"); got != map[bool]string{true: "false", false: "true"}[tc.runs] {
					t.Errorf("checkOnly %v: skipped %q", checkOnly, got)
				}
			}
		})
	}
}

// TestFailureSetsOutputs: a command that exits with another code fails the step, with rc and the output set.
func TestFailureSetsOutputs(t *testing.T) {
	log := capture(t)
	setInputs(t, map[string]string{"cmd": "whoami /bad"})
	f := newFake()
	f.res = cmdrun.Result{RC: 3, Stderr: "bad option"}
	f.err = errors.New("the command exited with code 3")
	r := &task.Run{}
	err := run(r, f)
	if err == nil || !strings.Contains(err.Error(), "code 3") || !r.Changed {
		t.Fatalf("err %v changed %v", err, r.Changed)
	}
	if rc, _ := output(log.String(), "rc"); rc != "3" {
		t.Errorf("rc %q", rc)
	}
	if e, _ := output(log.String(), "stderr"); e != "bad option" {
		t.Errorf("stderr %q", e)
	}
}

func TestMissingProgram(t *testing.T) {
	for _, in := range []map[string]string{{"cmd": "nosuchtool /x"}, {"argv": "nosuchtool\n/x"}} {
		capture(t)
		setInputs(t, map[string]string{"cmd": "", "argv": ""})
		setInputs(t, in)
		f := newFake()
		r := &task.Run{}
		err := run(r, f)
		if err == nil || !strings.Contains(err.Error(), "nosuchtool") || !strings.Contains(err.Error(), "not found") || r.Changed || len(f.calls) > 0 {
			t.Errorf("%v: err %v changed %v calls %q", in, err, r.Changed, f.calls)
		}
	}
}

// TestRelativeProgramFromChdir: Windows starts a relative program path from the working folder, so the
// check looks for it there.
func TestRelativeProgramFromChdir(t *testing.T) {
	capture(t)
	setInputs(t, map[string]string{"cmd": `tools\x.exe /q`, "chdir": `C:\work`})
	f := newFake()
	f.files[`C:\work\tools\x.exe`] = `C:\work\tools\x.exe`
	if err := run(&task.Run{}, f); err != nil || len(f.calls) != 1 || f.calls[0] != `tools\x.exe /q` {
		t.Errorf("err %v calls %q", err, f.calls)
	}
}

func TestBatchFileInArgvRefused(t *testing.T) {
	for _, prog := range []string{"setup.bat", "build"} {
		capture(t)
		setInputs(t, map[string]string{"argv": prog + "\nx&echo INJECTED"})
		f := newFake()
		err := run(&task.Run{}, f)
		if err == nil || !strings.Contains(err.Error(), "batch file") || len(f.calls) > 0 {
			t.Errorf("%s: err %v calls %q", prog, err, f.calls)
		}
	}
	// cmd.exe given as argv is refused too: in `"a\"&whoami&\"b"` it sees \" as no escape, so & would run whoami.
	capture(t)
	setInputs(t, map[string]string{"argv": "cmd\n/c\necho\na\"&echo INJECTED&\"b"})
	f0 := newFake()
	f0.files["cmd"] = `C:\Windows\System32\CMD.EXE`
	if err := run(&task.Run{}, f0); err == nil || !strings.Contains(err.Error(), "its own rules") || len(f0.calls) > 0 {
		t.Errorf("cmd.exe in argv: err %v calls %q", err, f0.calls)
	}
	// As a command line it runs, as written.
	capture(t)
	setInputs(t, map[string]string{"argv": "", "cmd": `setup.bat "a b"`})
	f := newFake()
	if err := run(&task.Run{}, f); err != nil || len(f.calls) != 1 {
		t.Errorf("cmd with a batch file: err %v calls %q", err, f.calls)
	}
}

func TestOutputEncoding(t *testing.T) {
	for _, tc := range []struct{ enc, out, want string }{
		{"utf-16", "h\x00\xe9\x00\r\x00\n\x00", "hé"},
		{"UTF-16LE", "\xff\xfeh\x00i\x00", "hi"},
		{"utf-16be", "\x00h\x00i", "hi"},
		{"windows-1252", "\x80 5", "cp1252:€ 5"},
		{"cp437", "x", "cp437:x"},
		{"850", "x", "cp850:x"},
		{"utf-8", "ok\xff", "ok\uFFFD"},
	} {
		log := capture(t)
		setInputs(t, map[string]string{"cmd": "whoami", "outputEncodingOverride": tc.enc})
		f := newFake()
		f.res = cmdrun.Result{Stdout: tc.out, Stderr: tc.out}
		if err := run(&task.Run{}, f); err != nil {
			t.Fatalf("%s: %v", tc.enc, err)
		}
		if got, _ := output(log.String(), "stdout"); got != task.Escape(tc.want) {
			t.Errorf("%s: stdout %q, want %q", tc.enc, got, tc.want)
		}
		if got, _ := output(log.String(), "stderr"); got != task.Escape(tc.want) {
			t.Errorf("%s: stderr %q, want %q", tc.enc, got, tc.want)
		}
	}
	// Without the input the output is kept as the command wrote it.
	log := capture(t)
	setInputs(t, map[string]string{"cmd": "whoami", "outputEncodingOverride": ""})
	f := newFake()
	f.res = cmdrun.Result{Stdout: "\x80"}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	if got, _ := output(log.String(), "stdout"); got != "\x80" {
		t.Errorf("stdout %q", got)
	}
}

func TestProgram(t *testing.T) {
	for in, want := range map[string]string{`whoami /all`: "whoami", `  "C:\Program Files\x.exe" /q`: `C:\Program Files\x.exe`,
		`""`: "", `x`: "x", "a\tb": "a"} {
		if got := program(in); got != want {
			t.Errorf("program(%q) = %q, want %q", in, got, want)
		}
	}
}
