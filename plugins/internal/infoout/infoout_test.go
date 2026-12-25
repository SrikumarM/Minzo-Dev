// SPDX-License-Identifier: Apache-2.0

package infoout

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

// capture runs fn with task.Out captured and MZ_TEMP set to a new folder, and returns the outputs
// set, the plain log lines and the folder.
func capture(t *testing.T, fn func()) (map[string]string, string, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MZ_TEMP", dir)
	var out bytes.Buffer
	old := task.Out
	task.Out = &out
	defer func() { task.Out = old }()
	fn()
	outs, logs := map[string]string{}, ""
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[unescape.Replace(k)] = unescape.Replace(v)
		} else if line != "" {
			logs += line + "\n"
		}
	}
	return outs, logs, dir
}

func TestWrite(t *testing.T) {
	result := map[string]any{"path": "/etc/a;b]c", "size": 3, "list": []string{"x", "y"}}
	var err error
	outs, _, dir := capture(t, func() { err = Write("LinuxFind", result, map[string]string{"count": "2", "exists": "true"}) })
	if err != nil {
		t.Fatal(err)
	}
	f := outs["resultFile"]
	if filepath.Dir(f) != dir || !strings.HasPrefix(filepath.Base(f), "LinuxFind-") || !strings.HasSuffix(f, ".json") {
		t.Fatalf("resultFile %q is not LinuxFind-*.json in %s", f, dir)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(result)
	if string(b) != string(want) || outs["json"] != string(want) {
		t.Fatalf("file %s and json %s, want %s", b, outs["json"], want)
	}
	if outs["count"] != "2" || outs["exists"] != "true" || len(outs) != 4 {
		t.Fatalf("outputs %v", outs)
	}
}

func TestTwoStepsSameName(t *testing.T) {
	_, _, dir := capture(t, func() {
		Write("x", 1, nil)
		Write("x", 2, nil)
	})
	if files, _ := os.ReadDir(dir); len(files) != 2 {
		t.Fatalf("two writes left %d files, want 2", len(files))
	}
}

func TestSizeSwitch(t *testing.T) {
	// A JSON string of n bytes in all: n-2 letters between the quotes.
	str := func(n int, c string) string { return strings.Repeat(c, n-2) }
	for _, tc := range []struct {
		name   string
		result any
		json   bool
	}{
		{"at the limit", str(JSONMax, "a"), true},
		{"one over", str(JSONMax+1, "a"), false},
		// ] escapes to 3 bytes: a third of the limit raw is already full once escaped.
		{"brackets under", str(JSONMax/3, "]"), true},
		{"brackets over", str(JSONMax/3+2, "]"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			outs, logs, _ := capture(t, func() { err = Write("big", tc.result, nil) })
			if err != nil {
				t.Fatal(err)
			}
			_, got := outs["json"]
			if got != tc.json {
				t.Fatalf("json set %v, want %v (escaped %d bytes)", got, tc.json, len(task.Escape(`"`+tc.result.(string)+`"`)))
			}
			if !tc.json && !strings.Contains(logs, "only in resultFile") {
				t.Fatalf("no log line about resultFile: %q", logs)
			}
			b, _ := os.ReadFile(outs["resultFile"])
			var back string
			if json.Unmarshal(b, &back) != nil || back != tc.result {
				t.Fatalf("the file does not hold the full result")
			}
		})
	}
}

func TestBadInput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result any
		temp   string
		want   string
	}{
		{"NaN", math.NaN(), "", "encode the result"},
		{"channel", make(chan int), "", "encode the result"},
		{"no MZ_TEMP", 1, "unset", "MZ_TEMP is not set"},
		{"MZ_TEMP missing", 1, "missing", "write the result file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			outs, _, dir := capture(t, func() {
				switch tc.temp {
				case "unset":
					t.Setenv("MZ_TEMP", "")
				case "missing":
					t.Setenv("MZ_TEMP", filepath.Join(os.Getenv("MZ_TEMP"), "gone"))
				}
				err = Write("x", tc.result, map[string]string{"exists": "true"})
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
			if len(outs) != 0 {
				t.Fatalf("outputs set on error: %v", outs)
			}
			if files, _ := os.ReadDir(dir); len(files) != 0 {
				t.Fatalf("files left: %v", files)
			}
		})
	}
}

var safe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,64}$`)

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "result",
		"..":                     "result",
		"../../etc/passwd":       "etc_passwd",
		`a\b:c*d?`:               "a_b_c_d",
		"my step":                "my_step",
		"Wörk":                   "W__rk",
		"CON":                    "_CON",
		"nul.json":               "_nul.json",
		"com1":                   "_com1",
		"LPT9.x":                 "_LPT9.x",
		"COMX":                   "COMX",
		"console":                "console",
		".hidden.":               "hidden",
		strings.Repeat("a", 300): strings.Repeat("a", 64),
	} {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOddNamesStayInTemp(t *testing.T) {
	for _, name := range []string{"", "..", "/abs/path", `C:\x`, "a/../../b", "CON", strings.Repeat("é", 200)} {
		outs, _, dir := capture(t, func() {
			if err := Write(name, true, nil); err != nil {
				t.Fatalf("%q: %v", name, err)
			}
		})
		if f := outs["resultFile"]; filepath.Dir(f) != dir {
			t.Fatalf("%q: resultFile %s is not in %s", name, f, dir)
		}
	}
}

func FuzzSafeName(f *testing.F) {
	for _, s := range []string{"", ".", "..", "a/b", "CON", "x\x00y", "日本"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got := SafeName(s); !safe.MatchString(got) {
			t.Fatalf("SafeName(%q) = %q", s, got)
		}
	})
}

func TestMainChangesNothing(t *testing.T) {
	for _, checkOnly := range []string{"false", "true"} {
		t.Setenv("INPUT_CHECKONLY", checkOnly)
		outs, logs, _ := capture(t, func() {
			Main(func() error { return Write("facts", map[string]int{"cpus": 4}, map[string]string{"count": "1"}) })
		})
		if outs["changed"] != "false" || outs["json"] != `{"cpus":4}` || outs["count"] != "1" {
			t.Fatalf("checkOnly %s: outputs %v", checkOnly, outs)
		}
		if !strings.Contains(logs, "Nothing to change") {
			t.Fatalf("checkOnly %s: logs %q", checkOnly, logs)
		}
	}
}
