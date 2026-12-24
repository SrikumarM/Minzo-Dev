// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

var invalidBase = map[string]string{"NAMES": "jq, lxd", "STATE": "latest", "CHANNEL": "5.0/stable", "CLASSIC": "true"}

func invalidCases() []negtest.Case {
	w := func(kv ...string) map[string]string { return negtest.With(invalidBase, kv...) }
	cases := []negtest.Case{
		{"names missing", w("NAMES", ""), "names is required"},
		{"names spaces", w("NAMES", "   "), "names is required"},
		{"names only a newline", w("NAMES", "\n"), "names is required"},
		{"names only commas", w("NAMES", " , ,\n"), "names is required"},
		{"name with a space", w("NAMES", "my snap"), "input names"},
		{"one bad name among good", w("NAMES", "jq, lxd;echo INJECTED"), "input names"},
		{"upper case", w("NAMES", "LXD"), "input names"},
		{"underscore instance key", w("NAMES", "lxd_test"), "input names"},
		{"ends with a dash", w("NAMES", "lxd-"), "input names"},
		{"double dash inside", w("NAMES", "my--snap"), "input names"},
		{"too long", w("NAMES", strings.Repeat("a", 41)), "input names"},
		{"glob", w("NAMES", "*"), "input names"},
		{"path", w("NAMES", "/tmp/evil.snap"), "input names"},
		{"relative file", w("NAMES", "./evil.snap"), "input names"},
		{"dot dot", w("NAMES", "../evil"), "input names"},
		{"root", w("NAMES", "/"), "input names"},
		{"store revision", w("NAMES", "lxd=123"), "input names"},
		{"state unknown", w("STATE", "installed"), "input state"},
		{"state injection", w("STATE", "present;echo INJECTED"), "input state"},
		{"channel unknown risk", w("CHANNEL", "latest/nightly"), "input channel"},
		{"channel empty part", w("CHANNEL", "latest//stable"), "input channel"},
		{"channel trailing slash", w("CHANNEL", "latest/"), "input channel"},
		{"channel only slash", w("CHANNEL", "/"), "input channel"},
		{"channel four parts", w("CHANNEL", "a/stable/b/c"), "input channel"},
		{"channel track and track", w("CHANNEL", "1.2/3.4"), "input channel"},
		{"channel with a space", w("CHANNEL", "latest stable"), "input channel"},
		{"channel option", w("CHANNEL", "--edge"), "input channel"},
		{"channel dot dot", w("CHANNEL", "../stable"), "input channel"},
		{"channel absent", w("STATE", "absent"), "input channel"},
		{"classic yes", w("CLASSIC", "yes"), "input classic"},
		{"classic 1", w("CLASSIC", "1"), "input classic"},
		{"devmode maybe", w("DEVMODE", "maybe"), "input devmode"},
		{"devmode -1", w("DEVMODE", "-1"), "input devmode"},
		{"classic and devmode", w("DEVMODE", "true"), "classic and devmode"},
	}
	cases = append(cases, negtest.Inject("NAMES", invalidBase, "input names")...)
	cases = append(cases, negtest.Inject("CHANNEL", invalidBase, "input channel")...)
	return append(cases, negtest.Inject("STATE", invalidBase, "input state")...)
}

// Every bad input fails before snap runs anything; the fake records every call but the two reads.
func TestInvalid(t *testing.T) {
	negtest.Run(t, invalidCases(), func(t *testing.T, dir string) (string, negtest.Try) {
		f := &fake{list: listSample, updates: refreshSample}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.run)
			return r.Changed, f.calls, err
		}
	})
}

// FuzzInputs runs the task on any inputs: it never panics, and an error leaves no changing call.
func FuzzInputs(f *testing.F) {
	f.Add("jq, lxd", "latest", "5.0/stable", "true", "false")
	for _, c := range invalidCases() {
		f.Add(c.In["NAMES"], c.In["STATE"], c.In["CHANNEL"], c.In["CLASSIC"], c.In["DEVMODE"])
	}
	task.Out = io.Discard
	f.Fuzz(func(t *testing.T, names, state, channel, classic, devmode string) {
		for k, v := range map[string]string{"NAMES": names, "STATE": state, "CHANNEL": channel, "CLASSIC": classic, "DEVMODE": devmode} {
			if strings.ContainsRune(v, 0) || os.Setenv("INPUT_"+k, v) != nil {
				t.Skip("the environment cannot hold this value")
			}
		}
		fk := &fake{list: listSample, updates: refreshSample}
		if err := run(&task.Run{}, fk.run); err != nil && len(fk.calls) != 0 {
			t.Errorf("error %v after calls %q", err, fk.calls)
		}
		for _, c := range fk.calls {
			if strings.Contains(c, "-- -") {
				t.Errorf("a name starting with - reached snap: %q", c)
			}
		}
	})
}
