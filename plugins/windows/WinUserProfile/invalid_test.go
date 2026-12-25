// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: Resolve, List, Dir, Loaded and Self are the reads allowed; Resolve knows alice,
// bob, agent, logged, devs (a group) and SYSTEM, and the security ids S-alice and S-bob.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"username missing for present", map[string]string{}, "username is required"},
		{"username spaces for present", map[string]string{"username": "   "}, "username is required"},
		{"username newline only", map[string]string{"username": "\n"}, "username is required"},
		{"username or name missing for absent", map[string]string{"state": "absent"}, "username or name is required"},
		{"username with a new line", map[string]string{"username": "alice\nbob"}, "the input username"},
		{"username dash", map[string]string{"username": "-alice"}, "the input username"},
		{"username too long", map[string]string{"username": strings.Repeat("u", 257)}, "the input username"},
		{"username unknown", map[string]string{"username": "mallory"}, "the input username"},
		{"username unknown for absent", map[string]string{"username": "mallory", "state": "absent"}, "the input username"},
		{"username a group", map[string]string{"username": "devs"}, "the input username"},
		{"username a deleted account for present", map[string]string{"username": "S-gone"}, "the input username"},
		{"name a path", map[string]string{"username": "bob", "name": `C:\Users\bob`}, "the input name"},
		{"name relative path", map[string]string{"username": "bob", "name": `..\bob`}, "the input name"},
		{"name slash", map[string]string{"username": "bob", "name": "a/b"}, "the input name"},
		{"name dots", map[string]string{"name": "..", "state": "absent"}, "the input name"},
		{"name device", map[string]string{"username": "bob", "name": "con.txt"}, "the input name"},
		{"name com port", map[string]string{"username": "bob", "name": "COM1"}, "the input name"},
		{"name dash", map[string]string{"username": "bob", "name": "-x"}, "the input name"},
		{"name too long", map[string]string{"username": "bob", "name": strings.Repeat("n", 256)}, "the input name"},
		{"name with a tab", map[string]string{"username": "bob", "name": "a\tb"}, "the input name"},
		{"removeMultiple yes", map[string]string{"name": "old", "state": "absent", "removeMultiple": "yes"}, "the input removeMultiple"},
		{"removeMultiple with present", map[string]string{"username": "bob", "removeMultiple": "true"}, "the input removeMultiple"},
		{"state unknown", map[string]string{"username": "bob", "state": "deleted"}, "the input state"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "username " + p, Inputs: map[string]string{"username": p}, Want: "the input username"},
			checktest.Case{Name: "state " + p, Inputs: map[string]string{"username": "bob", "state": p}, Want: "the input state"})
		if strings.ContainsAny(p, `\/:*?"<>|`) || strings.HasPrefix(p, "-") {
			cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p, "state": "absent"}, Want: "the input name"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(r, func() (profiles, error) { return f, nil })
		return f.calls, err
	})
}

// FuzzInputs: any inputs either fail before a change or succeed; a failed run makes no changing call,
// and the agent's own, a loaded or a service account's profile is never removed.
func FuzzInputs(f *testing.F) {
	f.Add("bob", "", "present", "", false)
	f.Add("alice", "", "absent", "", true)
	f.Add("", "old", "absent", "true", false)
	f.Add("agent", "", "absent", "", false)
	f.Add("-x';Write-Output INJECTED;'", `..\x`, "gone", "yes", false)
	f.Fuzz(func(t *testing.T, username, name, state, removeMultiple string, checkOnly bool) {
		task.Out = io.Discard
		in := map[string]string{"username": username, "name": name, "state": state, "removeMultiple": removeMultiple}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fp := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, func() (profiles, error) { return fp, nil })
		if err != nil && len(fp.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fp.calls)
		}
		if checkOnly && len(fp.calls) > 0 {
			t.Fatalf("checkOnly made the changing calls %v", fp.calls)
		}
		for _, c := range fp.calls {
			if c == "delete S-agent" || c == "delete S-logged" || c == "delete S-1-5-18" {
				t.Fatalf("removed a guarded profile: %v", fp.calls)
			}
		}
	})
}
