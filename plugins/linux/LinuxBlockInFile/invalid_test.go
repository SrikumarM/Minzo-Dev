// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// rootWant is the error for the path /: a folder on Linux, a path without a drive on Windows.
func rootWant() string {
	if runtime.GOOS == "windows" {
		return "absolute path"
	}
	return "is a directory"
}

// Every bad input fails before the file changes; the sandbox must stay as it was.
func TestInvalid(t *testing.T) {
	base := map[string]string{"PATH": "{dir}/f", "BLOCK": "x"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"path missing", w("PATH", ""), "path is required"},
		{"path spaces", w("PATH", "   "), "path is required"},
		{"path only a newline", w("PATH", "\n"), "path is required"},
		{"path relative", w("PATH", "f"), "absolute path"},
		{"path dot slash", w("PATH", "./f"), "absolute path"},
		{"path the working folder, relative", w("PATH", "."), "absolute path"},
		{"path dot dot", w("PATH", ".."), "absolute path"},
		{"path dot dot twice", w("PATH", "../.."), "absolute path"},
		{"path with a dot dot part", w("PATH", "{wd}/../../f"), "without .. parts"},
		{"path the root", w("PATH", "/"), rootWant()},
		{"path the working folder", w("PATH", "{wd}"), "{wd}"},
		{"path a folder", w("PATH", "{dir}/d"), "{dir}"},
		{"path too long", w("PATH", "{dir}/"+strings.Repeat("a", 300)), "aaaa"},
		{"path a missing file", w("PATH", "{dir}/nope"), "does not exist"},
		{"path in a missing folder", w("PATH", "{dir}/sub/f", "CREATE", "true"), "folder of {dir}/sub/f"},
		{"path under a file", w("PATH", "{dir}/f/x", "CREATE", "true"), "{dir}/f/x"},
		{"marker without {mark}", w("MARKER", "# managed"), "{mark}"},
		{"marker with a newline", w("MARKER", "# {mark}\nx"), "input marker"},
		{"marker with a CR", w("MARKER", "# {mark}\rx"), "input marker"},
		{"block holds the end marker", w("BLOCK", "a\n# END MANAGED BLOCK\nb"), "input block"},
		{"block holds the begin marker", w("BLOCK", "  # BEGIN MANAGED BLOCK  "), "input block"},
		{"block holds an own end marker", w("BLOCK", "// END app", "MARKER", "// {mark} app"), "input block"},
		{"file has a block without an end", w("PATH", "{dir}/open"), `no "# END`},
		{"insertAfter invalid", w("INSERTAFTER", "("), "not valid"},
		{"insertBefore invalid", w("INSERTBEFORE", "[a-"), "not valid"},
		{"insertAfter and insertBefore", w("INSERTAFTER", "a", "INSERTBEFORE", "b"), "not both"},
		{"state unknown", w("STATE", "gone"), "input state"},
		{"create yes", w("CREATE", "yes"), "input create"},
		{"backup maybe", w("BACKUP", "maybe"), "input backup"},
		{"appendNewline yes", w("APPENDNEWLINE", "yes"), "input appendNewline"},
		{"prependNewline 1", w("PREPENDNEWLINE", "1"), "input prependNewline"},
		{"diff on", w("DIFF", "on"), "input diff"},
		{"unsafeWrites maybe", w("UNSAFEWRITES", "maybe"), "input unsafeWrites"},
		{"markerBegin with a newline", w("MARKERBEGIN", "A\nB"), "input markerBegin"},
		{"markerEnd with a tab", w("MARKEREND", "A\tB"), "input markerEnd"},
		{"markerEnd with a NUL", w("MARKEREND", "A\x00B"), "input markerEnd"},
		{"markerBegin same as markerEnd", w("MARKERBEGIN", "X", "MARKEREND", "X"), "same marker line"},
		{"markerBegin same as the default end", w("MARKERBEGIN", "END"), "same marker line"},
		{"block holds an own begin word", w("BLOCK", "# START MANAGED BLOCK", "MARKERBEGIN", "START"), "input block"},
		{"mode not octal", w("MODE", "999"), "input mode"},
		{"mode too big", w("MODE", "17777"), "input mode"},
		{"mode bad letter", w("MODE", "u+q"), "input mode"},
		{"mode injection", w("MODE", "0644;echo INJECTED"), "input mode"},
		{"mode preserve", w("MODE", "preserve"), "input mode"},
		{"owner missing user", w("OWNER", "mz-no-such-user"), "owner"},
		{"owner negative", w("OWNER", "-1"), "owner"},
		{"owner injection", w("OWNER", "x;echo INJECTED"), "owner"},
		{"group missing group", w("GROUP", "mz-no-such-group"), "group"},
		{"attributes unknown letter", w("ATTRIBUTES", "+Z"), "input attributes"},
		{"attributes only a sign", w("ATTRIBUTES", "-"), "input attributes"},
		{"seuser with a colon", w("SEUSER", "a:b"), "input seuser"},
		{"setype with a space", w("SETYPE", "a b"), "input setype"},
		{"selevel _default", w("SELEVEL", "_default"), "input selevel"},
		{"serole with a newline", w("SEROLE", "a\nb"), "input serole"},
		{"validate without %s", w("VALIDATE", "visudo -c"), "input validate"},
		{"validate an option first", w("VALIDATE", "-x %s"), "input validate"},
		{"validate a missing program", w("VALIDATE", "mz-no-such-program %s"), "validate"},
		{"validate with a newline", w("VALIDATE", "grep %s\nrm %s"), "validate"},
		{"validate injection", w("VALIDATE", "$(echo INJECTED) %s"), "validate"},
	}
	cases = append(cases, negtest.Inject("PATH", base, "absolute path")...)
	negtest.Run(t, cases, prepare)
}

// prepare fills the sandbox with a plain file, a file with an open block and a folder.
func prepare(t *testing.T, dir string) (string, negtest.Try) {
	for name, body := range map[string]string{"f": "a\n", "open": "# BEGIN MANAGED BLOCK\nx\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, func(checkOnly bool) (bool, []string, error) {
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		return r.Changed, nil, err
	}
}

// FuzzInputs: any inputs either fail with the sandbox untouched, or succeed and a second run changes nothing.
func FuzzInputs(f *testing.F) {
	f.Add("f", "x", "", "", "", "", "", "", "", "", "")
	f.Add("f", "x\n  y", "// {mark} app", "START", "STOP", "present", `^a`, "", "true", "0600", "")
	f.Add("f", "", "", "", "", "absent", "", "", "", "", "")
	f.Add("new", "x", "", "", "", "", "", "BOF", "true", "u+rw,g-w", "true")
	f.Add("open", "x", "", "", "", "", "", "", "", "", "")
	f.Add("sub/f", "x", "", "", "", "", "", "", "true", "0600", "")
	f.Add("../f", "# END MANAGED BLOCK", "# managed", "X", "X", "gone", "(", "[a-", "yes", "999", "maybe")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "`x`{mark}", "A\nB", "-", "present", "a|b", "", "1", "u+q", "")
	f.Fuzz(func(t *testing.T, path, block, marker, begin, end, state, after, before, flag, mode, newline string) {
		task.Out = io.Discard
		dir := t.TempDir()
		in := map[string]string{"PATH": dir + "/" + path, "BLOCK": block, "MARKER": marker, "MARKERBEGIN": begin,
			"MARKEREND": end, "STATE": state, "INSERTAFTER": after, "INSERTBEFORE": before, "CREATE": flag, "MODE": mode,
			"APPENDNEWLINE": newline, "PREPENDNEWLINE": newline}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		_, try := prepare(t, dir)
		snap := negtest.Snapshot(t, dir)
		changed, _, err := try(false)
		if err != nil {
			if changed || negtest.Snapshot(t, dir) != snap {
				t.Fatalf("failed with %v but changed something", err)
			}
			return
		}
		if changed, _, err := try(false); err != nil || changed {
			t.Fatalf("second run: err %v changed %v", err, changed)
		}
	})
}
