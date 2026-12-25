// SPDX-License-Identifier: Apache-2.0

package cmdrun

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
)

func capture(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	old := task.Out
	task.Out = &b
	t.Cleanup(func() { task.Out = old })
	return &b
}

func TestSplit(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
		bad  bool
	}{
		{in: "", want: nil},
		{in: "  \t\n ", want: nil},
		{in: "echo hi there", want: []string{"echo", "hi", "there"}},
		{in: "  a\t b\r\nc  ", want: []string{"a", "b", "c"}},
		{in: `echo 'a b' "c d"`, want: []string{"echo", "a b", "c d"}},
		{in: `''`, want: []string{""}},
		{in: `a "" b`, want: []string{"a", "", "b"}},
		{in: `a'b'"c"d`, want: []string{"abcd"}},
		{in: `'$HOME \n "x"'`, want: []string{`$HOME \n "x"`}},
		{in: `"a\"b\\c\$d\e"`, want: []string{`a"b\c$d\e`}},
		{in: `a\ b \'c`, want: []string{"a b", "'c"}},
		{in: "a\\\nb", want: []string{"ab"}},
		{in: "\"a\\\nb\"", want: []string{"ab"}},
		{in: `echo $HOME *`, want: []string{"echo", "$HOME", "*"}},
		{in: `'open`, bad: true},
		{in: `"open`, bad: true},
		{in: `"a\"`, bad: true},
		{in: `end\`, bad: true},
	} {
		got, err := split(tc.in)
		if tc.bad {
			if err == nil {
				t.Errorf("split(%q) = %q, want an error", tc.in, got)
			}
			continue
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("split(%q) = %q, %v, want %q", tc.in, got, err, tc.want)
		}
	}
}

// quote is the reverse of split, for the fuzz test.
func quote(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}

func FuzzSplit(f *testing.F) {
	for _, s := range []string{"", "a b", `'a b' "c\"d" e\ f`, "a\\\nb", `"x`, `'`, `\`, "\"a\\\n\""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		words, err := split(s)
		if err != nil {
			return
		}
		again, err := split(quote(words))
		if err != nil || !slices.Equal(again, words) {
			t.Fatalf("split(%q) = %q, but split of it quoted = %q, %v", s, words, again, err)
		}
	})
}

func TestProgram(t *testing.T) {
	for in, want := range map[string]string{
		`cmd.exe /c dir`:                    "cmd.exe",
		`  "C:\Program Files\x.exe" /q "a"`: `C:\Program Files\x.exe`,
		`"unclosed`:                         "unclosed",
		`ping`:                              "ping",
		"\t ":                               "",
		``:                                  "",
	} {
		if got := program(in); got != want {
			t.Errorf("program(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSummary(t *testing.T) {
	long := strings.Repeat("é", 150)
	for _, tc := range []struct {
		c    Cmd
		want string
	}{
		{Cmd{Argv: []string{"echo", "hi"}}, "echo hi"},
		{Cmd{Line: "ls -l\n"}, "ls -l"},
		{Cmd{Argv: []string{"/bin/sh", "-c", "set -e\r\necho a\n"}}, "/bin/sh -c set -e ..."},
	} {
		if got := summary(tc.c); got != tc.want {
			t.Errorf("summary(%+v) = %q, want %q", tc.c, got, tc.want)
		}
	}
	if got := summary(Cmd{Line: long}); !utf8.ValidString(got) || !strings.HasSuffix(got, " ...") || len(got) > 204 {
		t.Errorf("summary of a long line = %q", got)
	}
}

func TestSkip(t *testing.T) {
	capture(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "here.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		c    Cmd
		skip bool
		bad  bool
	}{
		{c: Cmd{}, skip: false},
		{c: Cmd{Creates: filepath.Join(dir, "here.txt")}, skip: true},
		{c: Cmd{Creates: filepath.Join(dir, "*.txt")}, skip: true},
		{c: Cmd{Creates: filepath.Join(dir, "gone")}, skip: false},
		{c: Cmd{Removes: filepath.Join(dir, "here.txt")}, skip: false},
		{c: Cmd{Removes: filepath.Join(dir, "gone*")}, skip: true},
		{c: Cmd{Dir: dir, Creates: "here.txt"}, skip: true},
		{c: Cmd{Dir: dir, Removes: "here.txt"}, skip: false},
		{c: Cmd{Creates: "here.txt"}, skip: false}, // relative to the test's own folder
		{c: Cmd{Creates: filepath.Join(dir, "gone"), Removes: filepath.Join(dir, "gone")}, skip: true},
		{c: Cmd{Creates: "[bad"}, bad: true},
		{c: Cmd{Creates: filepath.Join(dir, "here.txt", "x")}, skip: false}, // under a file: missing
		// A path that cannot be looked at fails; Glob called it missing, so creates ran the command every time.
		{c: Cmd{Creates: filepath.Join(dir, strings.Repeat("x", 300))}, bad: true},
		{c: Cmd{Removes: filepath.Join(dir, strings.Repeat("x", 300))}, bad: true},
	} {
		skip, err := Skip(tc.c)
		if (err != nil) != tc.bad || skip != tc.skip {
			t.Errorf("Skip(%+v) = %v, %v", tc.c, skip, err)
		}
	}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "here.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		c       Cmd
		check   bool
		res     Result
		changed bool
		err     string
	}{
		{name: "argv", c: Cmd{Argv: []string{"echo", "a  b", "c"}}, res: Result{Stdout: "a  b c"}, changed: true},
		{name: "line", c: Cmd{Line: `echo 'a  b' "$HOME"`}, res: Result{Stdout: "a  b $HOME"}, changed: true},
		{name: "stderr and rc", c: Cmd{Argv: []string{"sh", "-c", "echo out; echo err >&2; exit 3"}},
			res: Result{RC: 3, Stdout: "out", Stderr: "err"}, changed: true, err: "exited with code 3"},
		{name: "dir", c: Cmd{Argv: []string{"pwd"}, Dir: dir}, res: Result{Stdout: dir}, changed: true},
		{name: "env", c: Cmd{Argv: []string{"sh", "-c", `printf %s "$A-$B"`}, Env: []string{"A=1", "B=2", "A=3"}},
			res: Result{Stdout: "3-2"}, changed: true},
		{name: "stdin", c: Cmd{Argv: []string{"cat"}, Stdin: "one\ntwo\n"}, res: Result{Stdout: "one\ntwo"}, changed: true},
		{name: "keep ends", c: Cmd{Argv: []string{"sh", "-c", `printf 'a\n\n'; printf 'e\r\n' >&2`}, KeepEnds: true},
			res: Result{Stdout: "a\n\n", Stderr: "e\r\n"}, changed: true},
		{name: "no stdin", c: Cmd{Argv: []string{"cat"}}, res: Result{}, changed: true},
		{name: "creates skips", c: Cmd{Argv: []string{"false"}, Dir: dir, Creates: "here.txt"}, res: Result{Skipped: true}},
		{name: "removes skips", c: Cmd{Argv: []string{"false"}, Removes: filepath.Join(dir, "gone")}, res: Result{Skipped: true}},
		{name: "gate lets it run", c: Cmd{Argv: []string{"true"}, Creates: filepath.Join(dir, "gone")}, changed: true},
		{name: "check-only does not run", check: true, c: Cmd{Argv: []string{"false"}}, changed: true},
		{name: "check-only gate", check: true, c: Cmd{Argv: []string{"false"}, Removes: filepath.Join(dir, "gone")},
			res: Result{Skipped: true}},
		{name: "not found", c: Cmd{Argv: []string{"no-such-program-here"}}, res: Result{RC: -1}, changed: true, err: "not found"},
		{name: "bad dir", c: Cmd{Argv: []string{"true"}, Dir: filepath.Join(dir, "gone")}, res: Result{RC: -1}, changed: true, err: "no such file"},
		{name: "both", c: Cmd{Argv: []string{"true"}, Line: "true"}, res: Result{RC: -1}, err: "not both"},
		{name: "neither", c: Cmd{}, res: Result{RC: -1}, err: "not both"},
		{name: "blank line", c: Cmd{Line: "  "}, res: Result{RC: -1}, changed: true, err: "no words"},
		{name: "bad line", c: Cmd{Line: "echo 'x"}, res: Result{RC: -1}, changed: true, err: "not closed"},
		{name: "bad gate", c: Cmd{Argv: []string{"true"}, Creates: "[x"}, res: Result{RC: -1}, err: "syntax error"},
		{name: "killed", c: Cmd{Argv: []string{"sh", "-c", "kill -9 $$"}}, res: Result{RC: -1}, changed: true, err: "was stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture(t)
			r := &task.Run{CheckOnly: tc.check}
			res, err := Run(r, tc.c)
			if res != tc.res || r.Changed != tc.changed {
				t.Errorf("Run = %+v changed=%v, want %+v changed=%v", res, r.Changed, tc.res, tc.changed)
			}
			if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Errorf("Run error = %v, want %q", err, tc.err)
			}
		})
	}
}

// Read runs the command and logs its output, but counts no change and logs no "Changing" line.
func TestRead(t *testing.T) {
	log := capture(t)
	res, err := Read(Cmd{Argv: []string{"sh", "-c", "echo state; exit 2"}})
	if res.Stdout != "state" || res.RC != 2 || err == nil || !strings.Contains(err.Error(), "code 2") {
		t.Errorf("Read = %+v, %v", res, err)
	}
	if !strings.Contains(log.String(), "state") || strings.Contains(log.String(), "Changing") {
		t.Errorf("log = %q", log)
	}
	if _, err := Read(Cmd{}); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("Read of nothing = %v", err)
	}
}

func TestRunCheckOnlyDoesNotRun(t *testing.T) {
	log := capture(t)
	mark := filepath.Join(t.TempDir(), "ran")
	r := &task.Run{CheckOnly: true}
	if _, err := Run(r, Cmd{Argv: []string{"touch", mark}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mark); !os.IsNotExist(err) {
		t.Errorf("a check-only run ran the command: %v", err)
	}
	if !strings.Contains(log.String(), "Would run touch "+mark) {
		t.Errorf("log = %q", log)
	}
}

func TestRunLogsOutputAsPlainText(t *testing.T) {
	log := capture(t)
	script := `echo '##mz[task.setvariable variable=x]1'; echo '##[error]e' >&2; printf 'no break'`
	res, err := Run(&task.Run{}, Cmd{Argv: []string{"sh", "-c", script}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "##mz[task.setvariable variable=x]1\nno break" || res.Stderr != "##[error]e" {
		t.Errorf("Result = %+v", res)
	}
	for _, l := range strings.Split(log.String(), "\n") {
		if strings.HasPrefix(l, "##") {
			t.Errorf("output reached the log as a command: %q", l)
		}
	}
	for _, want := range []string{"# #mz[task.setvariable variable=x]1", "# #[error]e", "no break"} {
		if !strings.Contains(log.String(), want+"\n") {
			t.Errorf("log %q lacks the line %q", log, want)
		}
	}
}

func TestRunTimeout(t *testing.T) {
	capture(t)
	dir := t.TempDir()
	mark := filepath.Join(dir, "late")
	start := time.Now()
	// The background sleep holds the pipes open; the group kill must stop it too.
	res, err := Run(&task.Run{}, Cmd{Argv: []string{"sh", "-c", "echo early; (sleep 2; touch late) & sleep 30"}, Dir: dir, Timeout: 300 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "did not end within 300ms") {
		t.Errorf("err = %v", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the timeout took %s", took)
	}
	if res.RC != -1 || res.Stdout != "early" {
		t.Errorf("Result = %+v", res)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(mark); !os.IsNotExist(err) {
		t.Errorf("a child of the stopped command kept running: %v", err)
	}
}

func TestRunKeepsOnlyTheStart(t *testing.T) {
	var log bytes.Buffer
	old := task.Out
	task.Out = &log
	defer func() { task.Out = old }()
	res, err := Run(&task.Run{}, Cmd{Argv: []string{"sh", "-c", "head -c 1100000 /dev/zero | tr '\\0' x"}})
	if err != nil || len(res.Stdout) != keep {
		t.Fatalf("len(Stdout) = %d, %v", len(res.Stdout), err)
	}
	if log.Len() < 1100000 {
		t.Errorf("the log has %d bytes, not all of the output", log.Len())
	}
}

func TestSetOutputs(t *testing.T) {
	log := capture(t)
	SetOutputs(Result{RC: 2, Stdout: "a;b\nc", Stderr: ""})
	want := "##mz[task.setvariable variable=rc;isOutput=true]2\n" +
		"##mz[task.setvariable variable=stdout;isOutput=true]a%3Bb%0Ac\n" +
		"##mz[task.setvariable variable=stderr;isOutput=true]\n"
	if log.String() != want {
		t.Errorf("SetOutputs wrote %q, want %q", log, want)
	}

	log.Reset()
	big := strings.Repeat("a", MaxOutput-1) + "é" + "tail" // é starts at the last byte kept
	SetOutputs(Result{Stdout: big, Stderr: strings.Repeat("b", MaxOutput)})
	lines := strings.Split(strings.TrimSuffix(log.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("SetOutputs wrote %d lines: %q", len(lines), lines)
	}
	if lines[1] != "The stdout output holds only the first 16 KiB; all of it is in the log above" {
		t.Errorf("note = %q", lines[1])
	}
	if v := strings.TrimPrefix(lines[2], "##mz[task.setvariable variable=stdout;isOutput=true]"); v != strings.Repeat("a", MaxOutput-1) {
		t.Errorf("stdout output has %d bytes, ends %q", len(v), v[len(v)-3:])
	}
	if v := strings.TrimPrefix(lines[3], "##mz[task.setvariable variable=stderr;isOutput=true]"); len(v) != MaxOutput {
		t.Errorf("stderr of exactly MaxOutput bytes was cut to %d", len(v))
	}
}

// A gate under a folder the agent may not read is an error, not a path that does not exist.
func TestSkipUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	capture(t)
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "done"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	if skip, err := Skip(Cmd{Creates: filepath.Join(locked, "done")}); err == nil || skip {
		t.Errorf("Skip = %v, %v; want a permission error", skip, err)
	}
}

// A command that ends with code 0 but leaves a program holding its output succeeds, after WaitDelay.
func TestRunBackgroundChild(t *testing.T) {
	log := capture(t)
	r := &task.Run{}
	start := time.Now()
	res, err := Run(r, Cmd{Argv: []string{"sh", "-c", "echo started; sleep 15 &"}})
	if err != nil || res.RC != 0 || res.Stdout != "started" || !r.Changed {
		t.Fatalf("Run = %+v, %v, changed %v", res, err, r.Changed)
	}
	if d := time.Since(start); d > 12*time.Second {
		t.Errorf("Run waited %v for the background program", d)
	}
	if !strings.Contains(log.String(), "task.logissue type=warning]The command ended, but a program it started") {
		t.Errorf("no warning in %q", log)
	}
}

// The outputs are capped by their escaped size: a line break is 3 bytes in the logging command.
func TestSetOutputsEscapedSize(t *testing.T) {
	log := capture(t)
	SetOutputs(Result{Stdout: strings.Repeat("a\n", MaxOutput/2), Stderr: strings.Repeat("%", MaxOutput/3)})
	for _, l := range strings.Split(strings.TrimSuffix(log.String(), "\n"), "\n") {
		if v, ok := strings.CutPrefix(l, "##mz[task.setvariable variable=stdout;isOutput=true]"); ok && (len(v) > MaxOutput || len(v) < MaxOutput-3) {
			t.Errorf("stdout output is %d bytes escaped", len(v))
		}
		if v, ok := strings.CutPrefix(l, "##mz[task.setvariable variable=stderr;isOutput=true]"); ok && len(v) != MaxOutput/3*3 {
			t.Errorf("stderr that fits was cut to %d bytes escaped", len(v))
		}
	}
	if !strings.Contains(log.String(), "The stdout output holds only") || strings.Contains(log.String(), "The stderr output holds only") {
		t.Errorf("notes: %q", log)
	}
}
