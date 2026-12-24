// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake holds the folders by lower-case path (true: a folder, false: a file) and answers every robocopy run
// with code and out. calls records the robocopy runs; a run without /L is a change.
type fake struct {
	paths    map[string]bool
	statDirs bool // every path is a folder
	statErr  error
	code     int
	out      string
	err      error
	calls    [][]string
}

func (f *fake) Stat(p string) (bool, bool, error) {
	if f.statErr != nil {
		return false, false, f.statErr
	}
	if f.statDirs {
		return true, true, nil
	}
	isDir, ok := f.paths[strings.ToLower(p)]
	return ok, isDir, nil
}

func (f *fake) Robocopy(args []string) (int, string, error) {
	f.calls = append(f.calls, slices.Clone(args))
	return f.code, f.out, f.err
}

// changes lists the robocopy runs that could change something, those without /L.
func (f *fake) changes() []string {
	var out []string
	for _, c := range f.calls {
		if !slices.Contains(c, "/L") {
			out = append(out, strings.Join(c, " "))
		}
	}
	return out
}

func newFake(code int, out string) *fake {
	return &fake{paths: map[string]bool{`c:\src`: true, `d:\dst`: true, `c:\file.txt`: false}, code: code, out: out}
}

// sum writes a job summary as robocopy does, with the dirs and files rows given; labels is the row labels.
func sum(labels [3]string, dirs, files [6]int) string {
	row := func(l string, n [6]int) string {
		return fmt.Sprintf("%10s :%10d%10d%10d%10d%10d%10d\r\n", l, n[0], n[1], n[2], n[3], n[4], n[5])
	}
	return "\r\n\t    New File  \t\t       2\tC:\\src\\a.txt\r\n\r\n" + strings.Repeat("-", 78) + "\r\n\r\n" +
		"               Total    Copied   Skipped  Mismatch    FAILED    Extras\r\n" +
		row(labels[0], dirs) + row(labels[1], files) + row(labels[2], [6]int{files[0] * 10, files[1] * 10, files[2] * 10, 0, 0, files[5] * 10}) +
		"   Times :   0:00:00   0:00:00                       0:00:00   0:00:00\r\n   Ended : 25 December 2026 00:12:21\r\n"
}

var english = [3]string{"Dirs", "Files", "Bytes"}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	task.Out = &strings.Builder{}
	base := map[string]string{"source": `C:\src`, "destination": `D:\dst`}
	for k, v := range in {
		base[k] = v
	}
	for k, v := range base {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func logged() string { return task.Out.(*strings.Builder).String() }

func TestArgs(t *testing.T) {
	tests := []struct {
		name      string
		in        map[string]string
		checkOnly bool
		want      string
	}{
		{"defaults", nil, false, `C:\src D:\dst *.* /E /R:1 /W:1 /NP /NDL /NJH /BYTES /UNICODE`},
		{"mirror check only", map[string]string{"mode": "MIRROR"}, true, `C:\src D:\dst *.* /MIR /R:1 /W:1 /L /NP /NDL /NJH /BYTES /UNICODE`},
		{"no recurse", map[string]string{"recurse": "false"}, false, `C:\src D:\dst *.* /R:1 /W:1 /NP /NDL /NJH /BYTES /UNICODE`},
		{"everything", map[string]string{"files": "*.dll\napp.config, *.json", "excludeFiles": "*.pdb\n*.tmp", "excludeDirs": "obj\n.git\nC:/src/cache/",
			"retries": "0", "wait": "600", "multithread": "128", "source": `c:/src/`, "destination": `d:\dst\\`},
			false, `C:\src D:\dst *.dll app.config *.json /E /R:0 /W:600 /MT:128 /NP /NDL /NJH /BYTES /UNICODE /XF *.pdb *.tmp /XD obj .git C:\src\cache`},
		{"share paths", map[string]string{"source": `\\fs1\builds\web`, "destination": `\\fs2\sites\web`}, false,
			`\\fs1\builds\web \\fs2\sites\web *.* /E /R:1 /W:1 /NP /NDL /NJH /BYTES /UNICODE`},
		{"share root source", map[string]string{"source": `\\fs1\builds`}, false, `\\fs1\builds\ D:\dst *.* /E /R:1 /W:1 /NP /NDL /NJH /BYTES /UNICODE`},
		{"drive root source", map[string]string{"source": `E:\`}, false, `E:\ D:\dst *.* /E /R:1 /W:1 /NP /NDL /NJH /BYTES /UNICODE`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			f := newFake(0, sum(english, [6]int{1, 0, 1}, [6]int{1, 0, 1}))
			f.paths[`\\fs1\builds\web`], f.paths[`\\fs1\builds\`], f.paths[`e:\`] = true, true, true
			if err := run(&task.Run{CheckOnly: tt.checkOnly}, f); err != nil {
				t.Fatal(err)
			}
			if len(f.calls) != 1 || strings.Join(f.calls[0], " ") != tt.want {
				t.Errorf("args %q\nwant %s", f.calls, tt.want)
			}
		})
	}
}

func TestOutcomes(t *testing.T) {
	german := [3]string{"Verzeich.", "Dateien", "Bytes"}
	tests := []struct {
		name    string
		mode    string
		code    int
		out     string
		changed bool
		logs    []string
	}{
		{"nothing to do", "copy", 0, sum(english, [6]int{3, 0, 3}, [6]int{2, 0, 2}), false, nil},
		{"files copied", "copy", 1, sum(english, [6]int{3, 0, 3}, [6]int{2, 1, 1}), true, []string{"Copied 1 files (10 bytes) and created 0 folders"}},
		{"empty folder created, exit 0", "copy", 0, sum(english, [6]int{4, 1, 3}, [6]int{2, 0, 2}), true, []string{"created 1 folders"}},
		{"extras kept in copy mode", "copy", 2, sum(english, [6]int{3, 0, 3, 0, 0, 1}, [6]int{2, 0, 2, 0, 0, 1}), false, []string{"mode copy keeps them"}},
		{"extras deleted by mirror", "mirror", 2, sum(english, [6]int{3, 0, 3, 0, 0, 1}, [6]int{2, 0, 2, 0, 0, 1}), true, []string{"Deleted 1 files and 1 folders"}},
		{"copied and deleted by mirror", "mirror", 3, sum(english, [6]int{3, 0, 3, 0, 0, 0}, [6]int{2, 1, 1, 0, 0, 2}), true, []string{"Copied 1 files", "Deleted 2 files"}},
		{"mismatch only", "copy", 4, sum(english, [6]int{3, 0, 3, 1}, [6]int{2, 0, 2, 1}), false, []string{"task.logissue type=warning", "file on one side and a folder"}},
		{"german summary", "copy", 0, sum(german, [6]int{2, 1, 1}, [6]int{0, 0, 0}), true, []string{"created 1 folders"}},
		{"summary unreadable, exit 0", "copy", 0, "something else", false, []string{"summary could not be read"}},
		{"summary unreadable, exit 1", "copy", 1, "something else", true, []string{"summary could not be read"}},
		{"output lines logged", "copy", 1, sum(english, [6]int{1}, [6]int{1, 1}), true, []string{`New File`, `C:\src\a.txt`}},
	}
	for _, tt := range tests {
		for _, checkOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s checkOnly %v", tt.name, checkOnly), func(t *testing.T) {
				setInputs(t, map[string]string{"mode": tt.mode})
				f := newFake(tt.code, tt.out)
				r := &task.Run{CheckOnly: checkOnly}
				if err := run(r, f); err != nil {
					t.Fatal(err)
				}
				if r.Changed != tt.changed {
					t.Errorf("changed %v, want %v", r.Changed, tt.changed)
				}
				if checkOnly != slices.Contains(f.calls[0], "/L") {
					t.Errorf("checkOnly %v but args %q", checkOnly, f.calls[0])
				}
				log := logged()
				for _, l := range tt.logs {
					if checkOnly {
						l = strings.NewReplacer("Copied", "Would copy", "created", "create", "Deleted", "Would delete").Replace(l)
					}
					if !strings.Contains(log, l) {
						t.Errorf("log lacks %q:\n%s", l, log)
					}
				}
			})
		}
	}
}

func TestFailures(t *testing.T) {
	tests := []struct {
		name string
		in   map[string]string
		f    func() *fake
		want string
	}{
		{"exit 8", nil, func() *fake {
			return newFake(9, "\t    New File  \t\t 2\tC:\\src\\a.txt\r\n2026/12/25 00:00:00 ERROR 5 (0x00000005) Copying File C:\\src\\a.txt\r\nAccess is denied.\r\n")
		}, "exit code 9: some files or folders could not be copied: 2026/12/25 00:00:00 ERROR 5 (0x00000005)"},
		{"exit 16", nil, func() *fake { return newFake(16, "ERROR 2 (0x00000002) Accessing Source Directory") }, "exit code 16: it could not run the copy at all"},
		{"missing tool", nil, func() *fake {
			f := newFake(0, "")
			f.err = errors.New("robocopy.exe was not found at C:\\Windows\\System32\\robocopy.exe")
			return f
		}, "robocopy.exe was not found"},
		{"source missing", map[string]string{"source": `C:\nope`}, func() *fake { return newFake(0, "") }, `the input source is "C:\\nope", but no folder is there`},
		{"source is a file", map[string]string{"source": `C:\file.txt`}, func() *fake { return newFake(0, "") }, "the input source is \"C:\\\\file.txt\", which is a file"},
		{"destination is a file", map[string]string{"destination": `C:\file.txt`}, func() *fake { return newFake(0, "") }, "the input destination is \"C:\\\\file.txt\", which is a file"},
		{"stat fails", nil, func() *fake { f := newFake(0, ""); f.statErr = errors.New("network path not found"); return f }, "the input source is \"C:\\\\src\", which cannot be read: network path not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			f := tt.f()
			r := &task.Run{}
			err := run(r, f)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want one holding %q", err, tt.want)
			}
			if r.Changed {
				t.Error("changed after an error")
			}
		})
	}
}

// TestMissingDestination: a destination that is not there yet is created by robocopy, so the run goes on.
func TestMissingDestination(t *testing.T) {
	setInputs(t, map[string]string{"destination": `D:\new\web`})
	f := newFake(1, sum(english, [6]int{2, 2}, [6]int{1, 1}))
	r := &task.Run{}
	if err := run(r, f); err != nil || !r.Changed || len(f.changes()) != 1 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

// TestPayloadsStayData: characters a shell would act on are valid in Windows names; they reach robocopy as
// one argument each, never split or read as a switch.
func TestPayloadsStayData(t *testing.T) {
	for _, p := range []string{"x;echo INJECTED", "$(echo INJECTED)", "x`y", "x'y", "x&echo INJECTED", "%COMSPEC%", "a b"} {
		setInputs(t, map[string]string{"source": `C:\src\` + p, "files": p, "excludeFiles": p + ".tmp", "excludeDirs": p})
		f := newFake(0, sum(english, [6]int{1, 0, 1}, [6]int{}))
		f.paths[strings.ToLower(`C:\src\`+p)] = true
		if err := run(&task.Run{}, f); err != nil {
			t.Errorf("%q: %v", p, err)
			continue
		}
		a := f.calls[0]
		if a[0] != `C:\src\`+p || a[2] != p || !slices.Contains(a, p+".tmp") || a[len(a)-1] != p {
			t.Errorf("%q: args %q", p, a)
		}
	}
}

func TestWinPath(t *testing.T) {
	good := map[string]string{`C:\a`: `C:\a`, `c:/a/b/`: `C:\a\b`, `C:\`: `C:\`, `C:\a\\b`: `C:\a\b`, `\\srv\share`: `\\srv\share\`,
		`\\srv\share\x\`: `\\srv\share\x`, `//srv/share/x`: `\\srv\share\x`, `C:\a b\c.d`: `C:\a b\c.d`}
	for in, want := range good {
		if got, err := winPath("p", in); err != nil || got != want {
			t.Errorf("winPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "a", `.\a`, `..\a`, `C:a`, `\a`, `/a`, `C:\a\..\b`, `C:\.\b`, `\\?\C:\a`, `\\.\PhysicalDrive0`, `//./COM1`,
		`\\srv`, `\\srv\`, `\\\share`, `C:\con`, `C:\aux.txt\b`, `C:\LPT1`, `C:\a|b`, `C:\a"b`, `C:\a<b`, `C:\a?`, `C:\a*`, `C:\a:b`,
		`C:\a.`, `C:\a \b`, `C:\a` + "\n" + `b`, "C:\\a\x00b", `C:\` + strings.Repeat("x", 256), `1:\a`} {
		if got, err := winPath("p", in); err == nil || !strings.Contains(err.Error(), "the input p") {
			t.Errorf("winPath(%q) = %q, %v; want an error naming the input", in, got, err)
		}
	}
}

func TestSystemRoot(t *testing.T) {
	for in, want := range map[string]string{`C:\WINDOWS`: `C:\WINDOWS`, `D:\Win\`: `D:\Win`, "": `C:\Windows`, "Windows": `C:\Windows`, `C:\`: `C:\Windows`} {
		t.Setenv("SystemRoot", in)
		if got := systemRoot(); got != want {
			t.Errorf("SystemRoot %q: %q, want %q", in, got, want)
		}
	}
}

// TestDecode: robocopy /UNICODE writes a byte order mark and then, through a pipe, often single-byte text.
func TestDecode(t *testing.T) {
	ascii := "  Files :         3         1\r\n"
	u16 := []byte{0xff, 0xfe}
	for _, r := range "Dirs : caf\u00e9\r\n" {
		u16 = append(u16, byte(r), byte(r>>8))
	}
	for name, tc := range map[string]struct {
		in   []byte
		want string
	}{
		"no mark":            {[]byte(ascii), ascii},
		"mark then one byte": {append([]byte{0xff, 0xfe}, ascii...), ascii},
		"mark then utf-16":   {u16, "Dirs : caf\u00e9\r\n"},
	} {
		if got := decode(tc.in); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
