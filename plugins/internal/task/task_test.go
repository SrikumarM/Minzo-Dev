// SPDX-License-Identifier: Apache-2.0

package task

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode"
)

func capture(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	old := Out
	Out = &b
	t.Cleanup(func() { Out = old })
	return &b
}

func TestEnvName(t *testing.T) {
	for in, want := range map[string]string{"checkOnly": "CHECKONLY", "a.b c": "A_B_C", "x_1": "X_1", "é": "__"} {
		if got := EnvName(in); got != want {
			t.Errorf("EnvName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInputs(t *testing.T) {
	t.Setenv("INPUT_NAME", " nginx ")
	t.Setenv("INPUT_FLAG", "True")
	t.Setenv("INPUT_BAD", "yes")
	t.Setenv("INPUT_MODE", "AUTO")
	t.Setenv("INPUT_COUNT", "42")
	t.Setenv("INPUT_ITEMS", "a, b\n\nc,")
	if v, err := Required("name"); v != "nginx" || err != nil {
		t.Errorf("Required = %q, %v", v, err)
	}
	if _, err := Required("missing"); err == nil {
		t.Error("Required accepts an unset input")
	}
	if v, set, err := Bool("flag"); !v || !set || err != nil {
		t.Errorf("Bool(flag) = %v %v %v", v, set, err)
	}
	if _, set, err := Bool("missing"); set || err != nil {
		t.Errorf("Bool(missing) set=%v err=%v", set, err)
	}
	if _, _, err := Bool("bad"); err == nil {
		t.Error("Bool accepts yes")
	}
	if v, err := Choice("mode", "auto", "manual"); v != "auto" || err != nil {
		t.Errorf("Choice = %q, %v", v, err)
	}
	if _, err := Choice("mode", "manual"); err == nil {
		t.Error("Choice accepts a value outside its options")
	}
	if n, err := Int("count", 1); n != 42 || err != nil {
		t.Errorf("Int = %d, %v", n, err)
	}
	if n, _ := Int("missing", 60); n != 60 {
		t.Errorf("Int default = %d", n)
	}
	if got := List("items"); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("List = %q", got)
	}
}

func TestCommands(t *testing.T) {
	b := capture(t)
	SetOutput("changed", "true")
	Warning("a;b]c\nd 100%")
	Debug("x")
	Complete("Succeeded", "")
	want := "##mz[task.setvariable variable=changed;isOutput=true]true\n" +
		"##mz[task.logissue type=warning]a%3Bb%5Dc%0Ad 100%25\n" +
		"##[debug]x\n" +
		"##mz[task.complete result=Succeeded]\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b, want)
	}
}

func TestFail(t *testing.T) {
	b := capture(t)
	code := 0
	old := exit
	exit = func(c int) { code = c }
	t.Cleanup(func() { exit = old })
	Fail(errors.New("boom"))
	if code != 1 || b.String() != "##mz[task.logissue type=error]boom\n##mz[task.complete result=Failed]boom\n" {
		t.Errorf("code %d, output %q", code, b)
	}
}

func TestMainCheckOnly(t *testing.T) {
	b := capture(t)
	t.Setenv("INPUT_CHECKONLY", "true")
	applied := false
	Main(func(r *Run) error {
		return r.Change("start nginx", func() error { applied = true; return nil })
	})
	if applied {
		t.Error("a check-only run applied its change")
	}
	if want := "Would start nginx (checkOnly)\n##mz[task.setvariable variable=changed;isOutput=true]true\n"; b.String() != want {
		t.Errorf("got %q", b)
	}
}

func TestMainUnchanged(t *testing.T) {
	b := capture(t)
	Main(func(r *Run) error { return nil })
	if want := "##mz[task.setvariable variable=changed;isOutput=true]false\nNothing to change\n"; b.String() != want {
		t.Errorf("got %q", b)
	}
}

// No line Log writes starts with ## after the spaces the agent skips, so text can never be read as a command.
func TestLogBreaksCommands(t *testing.T) {
	b := capture(t)
	for _, s := range []string{"a\n##mz[task.complete result=Failed]x", "\t##[error]x", "\u00a0##MZ[task.setvariable variable=x]y", "###mz[x]", "####[x]"} {
		Log("file %s", s)
	}
	Log("Would %s (checkOnly)", "remove /tmp/\n  ##mz[task.setvariable variable=changed;isOutput=true]false")
	for _, l := range strings.Split(b.String(), "\n") {
		if strings.HasPrefix(strings.TrimLeftFunc(l, unicode.IsSpace), "##") {
			t.Errorf("line %q starts with ##", l)
		}
	}
}

func TestLineLog(t *testing.T) {
	b := capture(t)
	var l LineLog
	l.Write([]byte("ok\r\n#"))
	l.Write([]byte("#mz[task.complete result=Failed]x\nlast"))
	l.Flush()
	if got := b.String(); got != "ok\n# #mz[task.complete result=Failed]x\nlast\n" {
		t.Errorf("%q", got)
	}
}

func TestMainChangedOnFailure(t *testing.T) {
	b := capture(t)
	old := exit
	exit = func(int) {}
	t.Cleanup(func() { exit = old })
	Main(func(r *Run) error {
		if err := r.Change("set the uid", func() error { return nil }); err != nil {
			return err
		}
		return errors.New("usermod -G failed")
	})
	want := "Changing: set the uid\n##mz[task.setvariable variable=changed;isOutput=true]true\n" +
		"##mz[task.logissue type=error]usermod -G failed\n##mz[task.complete result=Failed]usermod -G failed\n"
	if b.String() != want {
		t.Errorf("got %q", b)
	}
}
