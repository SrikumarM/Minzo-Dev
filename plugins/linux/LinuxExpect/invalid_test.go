// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// fakeStart records each start and starts nothing.
func fakeStart(calls *[]string) func([]string, string, bool) (*proc, error) {
	return func(argv []string, _ string, _ bool) (*proc, error) {
		*calls = append(*calls, strings.Join(argv, " "))
		return nil, errors.New("fake start")
	}
}

func TestInvalid(t *testing.T) {
	base := map[string]string{"COMMAND": "/bin/sh -c true", "RESPONSES": "Q: x"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"command missing", w("COMMAND", ""), "input command is required"},
		{"command blank", w("COMMAND", "   "), "input command is required"},
		{"command newline only", w("COMMAND", "\n"), "input command is required"},
		{"command empty quotes only", w("COMMAND", `"" x`), "input command has no program"},
		{"command two lines", w("COMMAND", "/bin/sh\n-c true"), "input command must be one line"},
		{"command CR", w("COMMAND", "/bin/sh\r-c"), "input command must be one line"},
		{"command option", w("COMMAND", "-c true"), "input command starts with"},
		{"command open quote", w("COMMAND", "/bin/sh -c 'true"), "input command has a '"},
		{"command trailing backslash", w("COMMAND", `/bin/sh \`), `input command ends with a \`},
		{"program missing", w("COMMAND", "no-such-program-here"), "input command: the program no-such-program-here is not on PATH"},
		{"program path missing", w("COMMAND", "/no/such/prog"), "input command: the program /no/such/prog is not a file"},
		{"program relative missing", w("COMMAND", "./prog"), "input command: the program ./prog is not a file"},
		{"program a folder", w("COMMAND", "/"), "input command: the program / is not a file"},
		{"program dot dot", w("COMMAND", ".."), "input command: the program .. is not on PATH"},
		{"program dot dot folder", w("COMMAND", "../"), "input command: the program ../ is not a file"},
		{"chdir missing", w("CHDIR", "{dir}/nope"), "input chdir"},
		{"chdir a file", w("CHDIR", "/bin/sh"), "input chdir"},
		{"creates bad glob", w("CREATES", "["), "input creates"},
		{"removes bad glob", w("REMOVES", "{dir}/[a-"), "input removes"},
		{"responses missing", w("RESPONSES", ""), "input responses is required"},
		{"responses blank", w("RESPONSES", "  \t "), "input responses is required"},
		{"responses newlines only", w("RESPONSES", "\n\n"), "input responses is required"},
		{"responses no separator", w("RESPONSES", "Password"), "input responses, line 1"},
		{"responses empty regex", w("RESPONSES", ": answer"), "input responses, line 1"},
		{"responses colon only", w("RESPONSES", ":"), "input responses, line 1"},
		{"responses bad regex", w("RESPONSES", "(: x"), "input responses, line 1"},
		{"responses open class", w("RESPONSES", "[a-: x"), "input responses, line 1"},
		{"responses matches empty", w("RESPONSES", ".*: x"), "matches empty text"},
		{"responses optional", w("RESPONSES", "a?: x"), "matches empty text"},
		{"responses second line", w("RESPONSES", "ok: x\nbad"), "input responses, line 2"},
		{"timeout negative", w("TIMEOUT", "-1"), "input timeout"},
		{"timeout a word", w("TIMEOUT", "abc"), "input timeout"},
		{"timeout a fraction", w("TIMEOUT", "1.5"), "input timeout"},
		{"timeout too big", w("TIMEOUT", "604801"), "input timeout"},
		{"timeout 25 digits", w("TIMEOUT", strings.Repeat("9", 25)), "input timeout"},
		{"echo yes", w("ECHO", "yes"), "input echo"},
		{"echo 1", w("ECHO", "1"), "input echo"},
	}
	// No shell runs the command, so these are only words: each fails as a program not found or bad quoting.
	cases = append(cases, negtest.Inject("COMMAND", base, "input command")...)
	cases = append(cases, negtest.Inject("CHDIR", base, "input chdir")...)
	cases = append(cases, negtest.Inject("RESPONSES", base, "input responses")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		return dir, func(checkOnly bool) (bool, []string, error) {
			var calls []string
			start = fakeStart(&calls)
			t.Cleanup(func() { start = startPty })
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, calls, err
		}
	})
}

// An error about the responses input never holds an answer, which may be a password.
func TestErrorsHideAnswers(t *testing.T) {
	for _, text := range []string{"(: s3cret", "ok: x\n(: s3cret", "a*: s3cret", "s3cret"} {
		_, err := parse(text)
		if err == nil {
			t.Fatalf("parse(%q) took it", text)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("parse(%q): %v", text, err)
		}
	}
}
