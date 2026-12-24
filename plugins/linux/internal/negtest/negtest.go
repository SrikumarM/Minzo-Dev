// SPDX-License-Identifier: Apache-2.0

// Package negtest is what the invalid-input tests of the Linux tasks share: harmless injection
// payloads, and a runner that proves a bad input fails before anything changes.
package negtest

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// Case is one set of bad inputs and a text the error must hold, which names the bad input or its value.
// In values and Want, {dir} is the test's sandbox folder and {wd} the working folder inside it.
type Case = struct { // an alias, so cases can be written without field names
	Name string
	In   map[string]string
	Want string
}

// Injections are harmless marker payloads: shell syntax, quotes, a line break, a NUL byte and options.
var Injections = [][2]string{
	{"semicolon", "x;echo INJECTED"}, {"dollar", "$(echo INJECTED)"}, {"backtick", "`echo INJECTED`"},
	{"pipe", "x|echo INJECTED"}, {"and", "x&&echo INJECTED"}, {"single quote", "x'y"}, {"double quote", `x"y`},
	{"newline", "x\necho INJECTED"}, {"nul", "x\x00y"}, {"dash", "-x"}, {"double dash", "--x"},
}

// With is base with the pairs k, v laid over it.
func With(base map[string]string, kv ...string) map[string]string {
	m := map[string]string{}
	for k, v := range base {
		m[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

// Inject is one case per payload of Injections in input, over base.
func Inject(input string, base map[string]string, want string) []Case {
	var cs []Case
	for _, p := range Injections {
		cs = append(cs, Case{input + " " + p[0], With(base, input, p[1]), want})
	}
	return cs
}

// Try runs the task once and returns whether it changed (or would change) anything, the calls it made
// that change the machine, and its error.
type Try func(checkOnly bool) (changed bool, calls []string, err error)

// Run runs each case with checkOnly false and true, in a sandbox that is also the working folder.
// prepare builds the fake machine after the inputs are set and returns the folder to watch and the run.
// Each case must fail with Want in the error, change nothing, record no call and leave the folder as it was.
func Run(t *testing.T, cases []Case, prepare func(t *testing.T, dir string) (watch string, try Try)) {
	t.Helper()
	task.Out = io.Discard
	for _, c := range cases {
		for _, checkOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/checkOnly=%v", c.Name, checkOnly), func(t *testing.T) {
				dir := t.TempDir()
				wd := filepath.Join(dir, "a", "b")
				if err := os.MkdirAll(wd, 0o755); err != nil {
					t.Fatal(err)
				}
				t.Chdir(wd) // a relative path that slips through stays inside the sandbox
				sub := strings.NewReplacer("{dir}", dir, "{wd}", wd)
				for k, v := range c.In {
					v = sub.Replace(v)
					if strings.ContainsRune(v, 0) {
						// The agent passes inputs as environment variables, which cannot hold a NUL byte.
						if err := os.Setenv("INPUT_"+k, v); err == nil {
							t.Fatalf("the environment took a NUL byte in %s", k)
						}
						return
					}
					t.Setenv("INPUT_"+k, v)
				}
				watch, try := prepare(t, dir)
				before := Snapshot(t, watch)
				changed, calls, err := try(checkOnly)
				if want := sub.Replace(c.Want); err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("error %v, want one that holds %q", err, want)
				}
				if changed || len(calls) != 0 {
					t.Errorf("changed %v, calls %q; want no change and no call", changed, calls)
				}
				if after := Snapshot(t, watch); after != before {
					t.Errorf("the folder changed:\n%s\nwas:\n%s", after, before)
				}
			})
		}
	}
}

// Snapshot lists every entry under dir with its mode, time and content.
func Snapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		var data []byte
		if fi.Mode().IsRegular() {
			if data, err = os.ReadFile(p); err != nil {
				return err
			}
		}
		fmt.Fprintf(&b, "%s %v %d %q\n", p, fi.Mode(), fi.ModTime().UnixNano(), data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}
