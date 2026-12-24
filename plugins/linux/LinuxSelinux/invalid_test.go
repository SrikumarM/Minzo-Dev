// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// prepare makes a machine in dir that every valid base input would change: enforcing, a in the wrong state.
func prepare(t *testing.T, dir string) *fake {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"targeted", "mls", "d"} {
		if err := os.Mkdir(filepath.Join(dir, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &fake{mode: "Enforcing", bools: map[string]bool{"a": false, "b": true}}
}

// Every bad input fails before anything changes: no setenforce or setsebool, the sandbox as it was.
func TestInvalid(t *testing.T) {
	base := map[string]string{"STATE": "permissive", "POLICY": "mls", "BOOLEANS": "a=on\nb=off", "PERSISTENT": "true", "CONFIGFILE": "{dir}/config"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"nothing set", map[string]string{"CONFIGFILE": "{dir}/config"}, "nothing to do"},
		{"all whitespace", map[string]string{"STATE": "  ", "POLICY": "\t", "BOOLEANS": "\n\n", "CONFIGFILE": "{dir}/config"}, "nothing to do"},
		{"state unknown", w("STATE", "on"), "input state"},
		{"state 1", w("STATE", "1"), "input state"},
		{"state injection", w("STATE", "enforcing;echo INJECTED"), "input state"},
		{"state two lines", w("STATE", "enforcing\npermissive"), "input state"},
		{"policy with a space", w("POLICY", "my policy"), "input policy"},
		{"policy dot dot", w("POLICY", ".."), "input policy"},
		{"policy a path", w("POLICY", "../../etc"), "input policy"},
		{"policy absolute", w("POLICY", "/etc"), "input policy"},
		{"policy too long", w("POLICY", strings.Repeat("a", 65)), "input policy"},
		{"policy not installed", w("POLICY", "strict"), "not installed"},
		{"policy only a file", w("POLICY", "config"), "not installed"},
		{"booleans no value", w("BOOLEANS", "a"), "input booleans"},
		{"booleans empty value", w("BOOLEANS", "a="), "input booleans"},
		{"booleans empty name", w("BOOLEANS", "=on"), "input booleans"},
		{"booleans yes", w("BOOLEANS", "a=yes"), "input booleans"},
		{"booleans true", w("BOOLEANS", "a=true"), "input booleans"},
		{"booleans 1", w("BOOLEANS", "a=1"), "input booleans"},
		{"booleans two equals", w("BOOLEANS", "a=on=off"), "input booleans"},
		{"booleans space separated", w("BOOLEANS", "a on"), "input booleans"},
		{"booleans name with a dash", w("BOOLEANS", "-P=on"), "input booleans"},
		{"booleans name with a dot", w("BOOLEANS", "a.b=on"), "input booleans"},
		{"booleans name too long", w("BOOLEANS", strings.Repeat("a", 129)+"=on"), "input booleans"},
		{"booleans listed twice", w("BOOLEANS", "a=on\na=off"), "twice"},
		{"booleans listed twice, same value", w("BOOLEANS", "a=on,a=on"), "twice"},
		{"booleans one good one bad", w("BOOLEANS", "a=on\nb=maybe"), "input booleans"},
		{"boolean unknown", w("BOOLEANS", "a=on\nnope=on"), "nope"},
		{"persistent yes", w("PERSISTENT", "yes"), "input persistent"},
		{"persistent 1", w("PERSISTENT", "1"), "input persistent"},
		{"persistent on", w("PERSISTENT", "on"), "input persistent"},
		{"configFile relative", w("CONFIGFILE", "config"), "input configFile"},
		{"configFile dot slash", w("CONFIGFILE", "./config"), "input configFile"},
		{"configFile dot", w("CONFIGFILE", "."), "input configFile"},
		{"configFile dot dot", w("CONFIGFILE", ".."), "input configFile"},
		{"configFile with a dot dot part", w("CONFIGFILE", "{dir}/d/../config"), "input configFile"},
		{"configFile with a tab", w("CONFIGFILE", "{dir}/con\tfig"), "input configFile"},
		{"configFile a folder", w("CONFIGFILE", "{dir}/d"), "{dir}"},
		{"configFile missing", w("CONFIGFILE", "{dir}/nope"), "input configFile"},
		{"configFile too long", w("CONFIGFILE", "{dir}/"+strings.Repeat("a", 300)), "aaaa"},
	}
	cases = append(cases, negtest.Inject("POLICY", base, "input policy")...)
	cases = append(cases, negtest.Inject("STATE", base, "input state")...)
	cases = append(cases, negtest.Inject("PERSISTENT", base, "input persistent")...)
	cases = append(cases, negtest.Inject("CONFIGFILE", base, "input configFile")...)
	cases = append(cases, negtest.Inject("BOOLEANS", base, "input booleans")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		f := prepare(t, dir)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.run, true)
			return r.Changed, f.calls, err
		}
	})
}

// The valid base input does change the prepared machine, so TestInvalid proves each case is stopped by validation.
func TestInvalidBaseIsValid(t *testing.T) {
	task.Out = io.Discard
	dir := t.TempDir()
	f := prepare(t, dir)
	for k, v := range map[string]string{"STATE": "permissive", "POLICY": "mls", "BOOLEANS": "a=on\nb=off", "PERSISTENT": "true", "CONFIGFILE": dir + "/config"} {
		t.Setenv("INPUT_"+k, v)
	}
	r := &task.Run{}
	if err := run(r, f.run, true); err != nil || !r.Changed || len(f.calls) != 2 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}

// FuzzInputs: any inputs either fail with no change at all, or succeed; the config file stays inside the sandbox.
func FuzzInputs(f *testing.F) {
	f.Add("permissive", "mls", "a=on\nb=off", "true", "config")
	f.Add("enforcing", "", "", "", "config")
	f.Add("disabled", "targeted", "a=off", "false", "config")
	f.Add("on", "..", "a", "yes", "../config")
	f.Add("enforcing;echo INJECTED", "$(echo INJECTED)", "-P=on", "1", "d")
	f.Add("", "`x`", "a=on\na=off", "", "nope")
	f.Add("permissive", "x|y", "a=on,nope=on", "true", "con\x00fig")
	f.Add("", "", "", "", "")
	f.Fuzz(func(t *testing.T, state, policy, booleans, persistent, file string) {
		task.Out = io.Discard
		dir := t.TempDir()
		fk := prepare(t, dir)
		for k, v := range map[string]string{"STATE": state, "POLICY": policy, "BOOLEANS": booleans, "PERSISTENT": persistent,
			"CONFIGFILE": dir + "/" + file} {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot hold a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		before := negtest.Snapshot(t, dir)
		for _, checkOnly := range []bool{true, false} {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, fk.run, true)
			if err != nil || checkOnly {
				if len(fk.calls) != 0 || negtest.Snapshot(t, dir) != before {
					t.Fatalf("checkOnly %v err %v, yet calls %q or a changed folder", checkOnly, err, fk.calls)
				}
				if err != nil {
					return
				}
			}
		}
	})
}
