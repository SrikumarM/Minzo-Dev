// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before dpkg is changed; the fake records every --set-selections call.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "bash", "SELECTION": "hold"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name one letter", w("NAME", "b"), "input name"},
		{"name upper case", w("NAME", "Bash"), "input name"},
		{"name glob star", w("NAME", "ba*"), "input name"},
		{"name glob question mark", w("NAME", "bas?"), "input name"},
		{"name glob class", w("NAME", "[b]ash"), "input name"},
		{"name with a space", w("NAME", "bash hold"), "input name"},
		{"name with a tab", w("NAME", "bash\thold"), "input name"},
		{"name with a slash", w("NAME", "../../etc/passwd"), "input name"},
		{"name root", w("NAME", "/"), "input name"},
		{"name empty arch", w("NAME", "bash:"), "input name"},
		{"name two archs", w("NAME", "bash:amd64:i386"), "input name"},
		{"name too long", w("NAME", strings.Repeat("a", 129)), "input name"},
		{"selection missing", w("SELECTION", ""), "selection is required"},
		{"selection spaces", w("SELECTION", "  "), "selection is required"},
		{"selection newline", w("SELECTION", "\n"), "selection is required"},
		{"selection unknown", w("SELECTION", "remove"), "input selection"},
		{"selection with a second line", w("SELECTION", "hold\nmz install"), "input selection"},
		{"diff yes", w("DIFF", "yes"), "input diff"},
		{"two architectures", w("NAME", "multi"), "more than one architecture"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	cases = append(cases, negtest.Inject("SELECTION", base, "input selection")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		s, f := machine()
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, s)
			return r.Changed, f.calls, err
		}
	})
}

// checkOnly itself is validated by task.Main; a bad value must fail there too.
func TestInvalidCheckOnly(t *testing.T) {
	t.Setenv("INPUT_CHECKONLY", "yes")
	if _, _, err := task.Bool("checkOnly"); err == nil || !strings.Contains(err.Error(), "checkOnly") {
		t.Errorf("err %v", err)
	}
}

// FuzzInputs: any inputs either succeed or fail, never panic, never change anything after an error that
// came before the change or in checkOnly, and send dpkg one line.
func FuzzInputs(f *testing.F) {
	f.Add("bash", "hold", "false", "false")
	f.Add("libc6:amd64", "install", "true", "true")
	f.Add("nosuchpkg", "purge", "", "")
	f.Add("-x", "--x", "yes", "maybe")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`id`", "TRUE")
	f.Add("bash\nmz", "hold\ninstall", "", "")
	f.Add("multi", "HOLD", "", "")
	f.Fuzz(func(t *testing.T, name, selection, diff, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"NAME": name, "SELECTION": selection, "DIFF": diff, "CHECKONLY": checkOnly}
		for k, v := range in {
			if err := os.Setenv("INPUT_"+k, v); err != nil {
				return // the environment cannot hold a NUL byte, so the agent never passes one
			}
		}
		defer func() {
			for k := range in {
				os.Unsetenv("INPUT_" + k)
			}
		}()
		s, fk := machine()
		co, _, err := task.Bool("checkOnly")
		if err != nil {
			return // task.Main fails before run
		}
		r := &task.Run{CheckOnly: co}
		err = run(r, s)
		if err != nil && !r.Changed && len(fk.calls) != 0 && !errors.Is(err, errIgnored) {
			t.Fatalf("calls %q after error %v", fk.calls, err)
		}
		if co && len(fk.calls) != 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		for _, in := range fk.stdins {
			if strings.Count(in, "\n") != 1 || len(strings.Fields(in)) != 2 {
				t.Fatalf("stdin %q is not one name and selection line", in)
			}
		}
	})
}
