// SPDX-License-Identifier: Apache-2.0

// Package checktest runs the negative input cases of the Windows tasks; only tests import it.
package checktest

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

// Case is one bad set of inputs, by input name as task.yaml writes it, and a part of the error naming the bad input.
// It is an alias of a plain struct, so the tables can list cases without field names.
type Case = struct {
	Name   string
	Inputs map[string]string
	Want   string
}

// Run runs every case with checkOnly false, then true. run gets a fresh fake each time and returns the
// changing calls that fake recorded; each run must fail with an error holding Want, change nothing and
// not count as changed.
func Run(t *testing.T, cases []Case, run func(r *task.Run) (changes []string, err error)) {
	t.Helper()
	task.Out = io.Discard
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			for k, v := range c.Inputs {
				t.Setenv("INPUT_"+task.EnvName(k), v)
			}
			for _, checkOnly := range []bool{false, true} {
				r := &task.Run{CheckOnly: checkOnly}
				changes, err := run(r)
				if err == nil || !strings.Contains(err.Error(), c.Want) {
					t.Errorf("checkOnly %v: err %v, want one holding %q", checkOnly, err, c.Want)
				}
				if r.Changed || len(changes) > 0 {
					t.Errorf("checkOnly %v: changed %v, calls %q; want no change", checkOnly, r.Changed, changes)
				}
			}
		})
	}
}

// Injections are harmless marker payloads for values that reach PowerShell or a command line.
var Injections = []string{"x';Write-Output INJECTED;'", "$(Write-Output INJECTED)", "x`", `x"`, "x|Write-Output INJECTED",
	"x&echo INJECTED", "%COMSPEC%", "-x", "/x"}

// Snapshot lists every path under dir with its size, mode and time, to show that a run changed no file.
func Snapshot(dir string) string {
	var b strings.Builder
	filepath.WalkDir(dir, func(p string, _ fs.DirEntry, _ error) error {
		if fi, err := os.Lstat(p); err == nil {
			fmt.Fprintf(&b, "%s %d %s %d\n", p, fi.Size(), fi.Mode(), fi.ModTime().UnixNano())
		}
		return nil
	})
	return b.String()
}
