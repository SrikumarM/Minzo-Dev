// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

func TestInvalidInputs(t *testing.T) {
	p := func(k, v string) map[string]string { return map[string]string{"name": "MzPool", k: v} }
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name with a new line", map[string]string{"name": "Mz\nPool"}, "the input name"},
		{"name with a tab", map[string]string{"name": "Mz\tPool"}, "the input name"},
		{"name starting with -", map[string]string{"name": "-MzPool"}, "the input name"},
		{"name with a slash", map[string]string{"name": "Mz/Pool"}, "the input name"},
		{"name path", map[string]string{"name": `..\MzPool`}, "the input name"},
		{"name wildcard", map[string]string{"name": "Mz*"}, "the input name"},
		{"name brackets", map[string]string{"name": "Mz[1]"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("a", 256)}, "the input name"},
		{"state unknown", p("state", "running"), "the input state"},
		{"state yes", p("state", "yes"), "the input state"},
		{"attributes not a mapping", p("attributes", "- a\n- b"), "the input attributes"},
		{"attributes text", p("attributes", "just text"), "the input attributes"},
		{"attributes bad yaml", p("attributes", "a: [1,"), "the input attributes"},
		{"attributes bad key", p("attributes", "process-Model.identityType: x"), "the input attributes"},
		{"attributes key with a space", p("attributes", "'process Model': x"), "the input attributes"},
		{"attributes empty part", p("attributes", "processModel..identityType: x"), "the input attributes"},
		{"attributes key starts with a digit", p("attributes", "1cpu: x"), "the input attributes"},
		{"attributes injection key", p("attributes", "\"a';Write-Output INJECTED;'\": x"), "the input attributes"},
		{"attributes name", p("attributes", "name: other"), "the input attributes cannot set name"},
		{"attributes null", p("attributes", "autoStart:"), "the input attributes"},
		{"attributes nested list", p("attributes", "x: [[1]]"), "the input attributes"},
		{"attributes mapping in a list", p("attributes", "x: [{a: 1}]"), "the input attributes"},
		{"attributes empty mapping", p("attributes", "cpu: {}"), "the input attributes"},
		{"attributes new line in a value", p("attributes", "x: \"a\\nb\""), "the input attributes"},
		{"attributes NaN", p("attributes", "x: .nan"), "the input attributes"},
		{"attributes twice", p("attributes", "cpu.limit: 1\ncpu:\n  limit: 2"), "the input attributes gives cpu.limit twice"},
		{"attributes too deep", p("attributes", "a.b.c.d.e.f: 1"), "the input attributes"},
		{"attributes too long", p("attributes", "x: "+strings.Repeat("a", 5000)), "the input attributes"},
		{"attributes with absent", map[string]string{"name": "MzPool", "state": "absent", "attributes": "autoStart: false"}, "the input attributes"},
		{"bad key reported by IIS", p("attributes", "bogus: 1"), "the input attributes, key bogus"},
	}
	for _, s := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "state " + s, Inputs: p("state", s), Want: "the input state"})
		if strings.ContainsAny(s, badNameChars) || strings.HasPrefix(s, "-") {
			cases = append(cases, checktest.Case{Name: "name " + s, Inputs: map[string]string{"name": s}, Want: "the input name"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := existing()
		if strings.Contains(task.Input("attributes"), "bogus") {
			f.readErr = errorString("the input attributes, key bogus: IIS has no such setting")
		}
		err := run(r, f)
		return f.calls, err
	})
}

// TestSecretNotInErrors: a bad secret value or bad YAML near it is not quoted in the error.
func TestSecretNotInErrors(t *testing.T) {
	task.Out = io.Discard
	for _, v := range []string{"processModel.password: \"Sec\\tret\"", "processModel:\n  password: 'Secret\n  x: [1,"} {
		setInputs(t, map[string]string{"name": "MzPool", "attributes": v})
		err := run(&task.Run{}, existing())
		if err == nil || strings.Contains(err.Error(), "Sec") {
			t.Errorf("%q: %v", v, err)
		}
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

func FuzzInputs(f *testing.F) {
	f.Add("MzPool", "present", "managedPipelineMode: Classic\nprocessModel.identityType: NetworkService")
	f.Add("MzPool", "started", "recycling.periodicRestart.schedule: ['03:00:00']")
	f.Add("MzPool", "absent", "")
	f.Add("x;echo INJECTED", "restarted", "$(echo INJECTED): 1")
	f.Add("-MzPool", "gone", "a..b: [[1]]")
	f.Add("Mz Pool", "stopped", "processModel: {password: 'x`y'}")
	f.Fuzz(func(t *testing.T, name, state, attrs string) {
		task.Out = io.Discard
		for _, v := range []string{name, state, attrs} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, map[string]string{"name": name, "state": state, "attributes": attrs})
		fk := existing()
		if len(name)%2 == 1 {
			fk = &fake{}
		}
		if err := run(&task.Run{}, fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
