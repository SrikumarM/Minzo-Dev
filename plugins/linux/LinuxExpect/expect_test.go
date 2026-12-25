// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

// These run real commands on a real pseudo-terminal, with /bin/sh scripts that prompt with read.

func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

type result struct {
	log     string
	changed bool
	err     error
}

func (r result) output(name string) string {
	prefix := "##mz[task.setvariable variable=" + name + ";isOutput=true]"
	for _, l := range strings.Split(r.log, "\n") {
		if v, ok := strings.CutPrefix(l, prefix); ok {
			return strings.NewReplacer("%0A", "\n", "%0D", "\r", "%3B", ";", "%5D", "]", "%25", "%").Replace(v)
		}
	}
	return "<unset>"
}

// try sets the inputs given as name, value pairs and runs the task once.
func try(t *testing.T, checkOnly bool, kv ...string) result {
	t.Helper()
	for i := 0; i+1 < len(kv); i += 2 {
		t.Setenv("INPUT_"+task.EnvName(kv[i]), kv[i+1])
	}
	var b bytes.Buffer
	task.Out = &b
	t.Cleanup(func() { task.Out = os.Stdout })
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r)
	return result{b.String(), r.Changed, err}
}

func TestAnswersPromptWithoutEcho(t *testing.T) {
	s := script(t, `printf 'Password: '; read pw; [ "$pw" = s3cret ] && echo good`)
	r := try(t, false, "command", s, "responses", "(?i)password: s3cret")
	if r.err != nil || !r.changed {
		t.Fatalf("err %v changed %v\n%s", r.err, r.changed, r.log)
	}
	if got := r.output("stdout"); !strings.Contains(got, "good") {
		t.Errorf("stdout %q", got)
	}
	if r.output("rc") != "0" || r.output("stderr") != "" {
		t.Errorf("rc %q stderr %q", r.output("rc"), r.output("stderr"))
	}
	if strings.Contains(r.log, "s3cret") {
		t.Errorf("the answer reached the log:\n%s", r.log)
	}
	if !strings.Contains(r.log, "Answering the prompt that matches (?i)password") {
		t.Errorf("no note of the answer:\n%s", r.log)
	}
}

func TestEchoShowsAnswer(t *testing.T) {
	s := script(t, `printf 'Name: '; read n; echo "hello $n"`)
	r := try(t, false, "command", s, "responses", "Name: bob", "echo", "true")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got := r.output("stdout"); !strings.Contains(got, "Name: bob\nhello bob") {
		t.Errorf("stdout %q, want the echoed answer", got)
	}
}

func TestAnswersInTurn(t *testing.T) {
	s := script(t, `printf 'Q: '; read a; printf 'Q: '; read b; echo "got $a-$b"`)
	r := try(t, false, "command", s, "responses", "Q: one\nQ: two")
	if r.err != nil || !strings.Contains(r.output("stdout"), "got one-two") {
		t.Fatalf("err %v stdout %q", r.err, r.output("stdout"))
	}
}

func TestOneAnswerRepeats(t *testing.T) {
	s := script(t, `printf 'Q: '; read a; printf 'Q: '; read b; echo "got $a-$b"`)
	r := try(t, false, "command", s, "responses", "Q: yes")
	if r.err != nil || !strings.Contains(r.output("stdout"), "got yes-yes") {
		t.Fatalf("err %v stdout %q", r.err, r.output("stdout"))
	}
}

func TestNoAnswerLeft(t *testing.T) {
	s := script(t, `printf 'Q: '; read a; printf 'Q: '; read b; printf 'Q: '; read c; echo done`)
	r := try(t, false, "command", s, "responses", "Q: one\nQ: two")
	if r.err == nil || !strings.Contains(r.err.Error(), "once more than") {
		t.Fatalf("err %v", r.err)
	}
	if r.output("rc") != "-1" || strings.Contains(r.output("stdout"), "done") {
		t.Errorf("rc %q stdout %q", r.output("rc"), r.output("stdout"))
	}
}

func TestSeveralRegexes(t *testing.T) {
	s := script(t, `printf 'User: '; read u; printf 'Continue? [y/n] '; read c; echo "got $u $c"`)
	r := try(t, false, "command", s, "responses", "Continue\\?: y\nUser: ann")
	if r.err != nil || !strings.Contains(r.output("stdout"), "got ann y") {
		t.Fatalf("err %v stdout %q", r.err, r.output("stdout"))
	}
}

func TestEmptyAnswer(t *testing.T) {
	s := script(t, `printf 'Press Enter '; read x; echo "got[$x]"`)
	r := try(t, false, "command", s, "responses", "Press Enter:")
	if r.err != nil || !strings.Contains(r.output("stdout"), "got[]") {
		t.Fatalf("err %v stdout %q", r.err, r.output("stdout"))
	}
}

func TestTimeout(t *testing.T) {
	s := script(t, `printf 'Other: '; read x; echo done`)
	begin := time.Now()
	r := try(t, false, "command", s, "responses", "Q: a", "timeout", "1")
	if r.err == nil || !strings.Contains(r.err.Error(), "did not end within 1s") {
		t.Fatalf("err %v", r.err)
	}
	if d := time.Since(begin); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
	if r.output("rc") != "-1" {
		t.Errorf("rc %q", r.output("rc"))
	}
}

func TestTimeoutCountsFromEachAnswer(t *testing.T) {
	s := script(t, `sleep 0.6; printf 'Q: '; read a; sleep 0.6; printf 'Q: '; read b; sleep 0.6; echo ok`)
	r := try(t, false, "command", s, "responses", "Q: x", "timeout", "1")
	if r.err != nil || !strings.Contains(r.output("stdout"), "ok") {
		t.Fatalf("err %v stdout %q", r.err, r.output("stdout"))
	}
}

func TestNoTimeout(t *testing.T) {
	s := script(t, `sleep 1.2; echo ok`)
	r := try(t, false, "command", s, "responses", "Q: x", "timeout", "0")
	if r.err != nil {
		t.Fatal(r.err)
	}
}

func TestExitCode(t *testing.T) {
	s := script(t, `echo bad; exit 3`)
	r := try(t, false, "command", s, "responses", "Q: x")
	if r.err == nil || !strings.Contains(r.err.Error(), "exited with code 3") {
		t.Fatalf("err %v", r.err)
	}
	if r.output("rc") != "3" || r.output("stdout") != "bad" || !r.changed {
		t.Errorf("rc %q stdout %q changed %v", r.output("rc"), r.output("stdout"), r.changed)
	}
}

func TestChdirAndRelativeProgram(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p.sh"), []byte("#!/bin/sh\npwd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := try(t, false, "command", "./p.sh", "chdir", dir, "responses", "Q: x")
	if r.err != nil || r.output("stdout") != dir {
		t.Fatalf("err %v stdout %q", r.err, r.output("stdout"))
	}
}

func TestQuotedWordsNoShell(t *testing.T) {
	r := try(t, false, "command", `sh -c 'printf "[%s]\n" "$@"' x "a b" '$(echo INJECTED)' c\;d`, "responses", "Q: x")
	if r.err != nil || r.output("stdout") != "[a b]\n[$(echo INJECTED)]\n[c;d]" {
		t.Fatalf("err %v stdout %q", r.err, r.output("stdout"))
	}
}

func TestLeftRunningProgramDoesNotHang(t *testing.T) {
	grace = 200 * time.Millisecond
	t.Cleanup(func() { grace = 2 * time.Second })
	begin := time.Now()
	r := try(t, false, "command", "sh -c 'sleep 30 & echo started'", "responses", "Q: x", "timeout", "0")
	if r.err != nil || r.output("stdout") != "started" {
		t.Fatalf("err %v stdout %q", r.err, r.output("stdout"))
	}
	if d := time.Since(begin); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
}

func TestGates(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(dir, "done")
	s := script(t, `touch `+mark)
	// First run makes the mark; the second skips on it.
	r := try(t, false, "command", s, "creates", mark, "responses", "Q: x")
	if r.err != nil || !r.changed {
		t.Fatalf("first: err %v changed %v", r.err, r.changed)
	}
	r = try(t, false, "command", s, "creates", mark, "responses", "Q: x")
	if r.err != nil || r.changed || !strings.Contains(r.log, "Skipped: "+mark+" exists") || r.output("rc") != "0" {
		t.Fatalf("second: err %v changed %v\n%s", r.err, r.changed, r.log)
	}
	r = try(t, false, "command", s, "creates", "", "removes", filepath.Join(dir, "nope*"), "responses", "Q: x")
	if r.err != nil || r.changed || !strings.Contains(r.log, "does not exist") {
		t.Fatalf("removes: err %v changed %v\n%s", r.err, r.changed, r.log)
	}
}

func TestCheckOnly(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "done")
	s := script(t, `touch `+mark)
	r := try(t, true, "command", s, "responses", "Q: x")
	if r.err != nil || !r.changed || !strings.Contains(r.log, "Would run "+s) || r.output("rc") != "0" {
		t.Fatalf("err %v changed %v\n%s", r.err, r.changed, r.log)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("check-only ran the command")
	}
}

func TestMissingProgram(t *testing.T) {
	r := try(t, false, "command", "no-such-program-here x", "responses", "Q: x")
	if r.err == nil || !strings.Contains(r.err.Error(), "no-such-program-here is not on PATH") || r.changed {
		t.Fatalf("err %v changed %v", r.err, r.changed)
	}
}

func TestParse(t *testing.T) {
	rs, err := parse("Password:: s3: cret\nContinue\\?:\nQ: a\nQ: b\r\n\n")
	if err != nil {
		t.Fatal(err)
	}
	var got [][]string
	for _, r := range rs {
		got = append(got, append([]string{r.re.String()}, r.answers...))
	}
	want := [][]string{{"Password:", "s3: cret"}, {`Continue\?`, ""}, {"Q", "a", "b"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if _, err := parse("ok: x\n(: s3cret"); err == nil || strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("err %v: want line 2 and no answer", err)
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string][]string{
		`a b  c`:             {"a", "b", "c"},
		`'a b' "c d"`:        {"a b", "c d"},
		`a\ b "x\"y\$z\n"`:   {"a b", `x"y$z\n`},
		`'it''s' ""`:         {"its", ""},
		"\ta\t":              {"a"},
		`x;echo $(INJECTED)`: {"x;echo", "$(INJECTED)"},
	} {
		got, err := words(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("words(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`'a`, `"a`, `a\`} {
		if _, err := words(in); err == nil {
			t.Errorf("words(%q) took it", in)
		}
	}
}
