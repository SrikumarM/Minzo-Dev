// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case must fail before dsc runs at all, so the fake's test would not even be read.
func TestInvalidInputs(t *testing.T) {
	t.Setenv("MZ_TEMP", t.TempDir())
	dir := t.TempDir()
	sep := string(os.PathSeparator)
	with := func(extra map[string]string) map[string]string {
		in := map[string]string{"config": doc}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	cases := []checktest.Case{
		{"nothing", map[string]string{}, "config or the input configFile is required"},
		{"config spaces", map[string]string{"config": "   "}, "config or the input configFile is required"},
		{"config newline only", map[string]string{"config": "\n"}, "config or the input configFile is required"},
		{"both config inputs", with(map[string]string{"configFile": filepath.Join(dir, "c.yaml")}), "config and configFile"},
		{"config not yaml", map[string]string{"config": "resources: [a"}, "the input config is not valid"},
		{"config a list", map[string]string{"config": "- a\n- b"}, "the input config must be a mapping"},
		{"config a word", map[string]string{"config": "x;echo INJECTED"}, "the input config must be a mapping"},
		{"config no resources", map[string]string{"config": "$schema: x"}, "the input config has no resources"},
		{"config empty resources", map[string]string{"config": "resources: []"}, "the input config has no resources"},
		{"config resources not a list", map[string]string{"config": "resources: abc"}, "the input config has no resources"},
		{"config nan", map[string]string{"config": "resources:\n- name: a\n  type: X/Y\n  properties:\n    v: .nan"}, "the input config holds a value JSON cannot hold"},
		{"config anchors", map[string]string{"config": "resources:\n- &a {name: a}\n- *a"}, "the input config is not valid"},
		{"config too long", map[string]string{"config": "resources: [" + strings.Repeat("a,", 1<<19) + "a]"}, "the input config is longer"},
		{"configFile relative", map[string]string{"configFile": "web.yaml"}, "the input configFile"},
		{"configFile dot dot", map[string]string{"configFile": dir + sep + ".." + sep + "c.yaml"}, "the input configFile"},
		{"configFile newline", map[string]string{"configFile": filepath.Join(dir, "a\nb.yaml")}, "the input configFile"},
		{"configFile device", map[string]string{"configFile": filepath.Join(dir, "CON")}, "the input configFile"},
		{"both parameter inputs", with(map[string]string{"parameters": "a: 1", "parametersFile": filepath.Join(dir, "p.json")}), "parameters and parametersFile"},
		{"parameters a list", with(map[string]string{"parameters": "[1, 2]"}), "the input parameters must be a mapping"},
		{"parameters not yaml", with(map[string]string{"parameters": "{a: 1"}), "the input parameters is not valid"},
		{"parameters inf", with(map[string]string{"parameters": "a: .inf"}), "the input parameters holds a value JSON cannot hold"},
		{"parametersFile relative", with(map[string]string{"parametersFile": "p.json"}), "the input parametersFile"},
		{"chdir relative", with(map[string]string{"chdir": "work"}), "the input chdir"},
		{"chdir dot dot", with(map[string]string{"chdir": dir + sep + ".."}), "the input chdir"},
		{"executable relative", with(map[string]string{"executable": "dsc.exe"}), "the input executable"},
		{"executable dash", with(map[string]string{"executable": "-dsc"}), "the input executable"},
		{"systemRoot relative", with(map[string]string{"systemRoot": "img"}), "the input systemRoot"},
		{"resourcePath relative", with(map[string]string{"resourcePath": "res"}), "the input resourcePath"},
		{"resourcePath semicolon", with(map[string]string{"resourcePath": filepath.Join(dir, "a;b")}), "the input resourcePath"},
		{"resourcePath one bad of two", with(map[string]string{"resourcePath": dir + "\nrel"}), "the input resourcePath"},
		{"ignoreSettingsFile yes", with(map[string]string{"ignoreSettingsFile": "yes"}), "the input ignoreSettingsFile"},
		{"traceLevel unknown", with(map[string]string{"traceLevel": "verbose"}), "the input traceLevel"},
		{"diff 1", with(map[string]string{"diff": "1"}), "the input diff"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "traceLevel " + p, Inputs: with(map[string]string{"traceLevel": p}), Want: "the input traceLevel"})
		// /x is an absolute path on Linux, where these tests also run.
		if !filepath.IsAbs(p) {
			for _, in := range []string{"configFile", "chdir", "executable", "systemRoot", "parametersFile"} {
				extra := map[string]string{in: p}
				if in == "configFile" {
					cases = append(cases, checktest.Case{Name: in + " " + p, Inputs: extra, Want: "the input " + in})
					continue
				}
				cases = append(cases, checktest.Case{Name: in + " " + p, Inputs: with(extra), Want: "the input " + in})
			}
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{test: cmdrun.Result{Stdout: testOut(false, "")}, set: cmdrun.Result{Stdout: setOut}}
		err := run(r, f)
		if len(f.cmds) > 0 {
			return []string{"dsc ran"}, err
		}
		return f.calls, err
	})
}

func FuzzInputs(f *testing.F) {
	f.Add(doc, "", "", "", "warn", "")
	f.Add(doc, "siteName: web", "work", "", "trace", "true")
	f.Add("resources: [a", "x;echo INJECTED", "$(echo INJECTED)", "c.yaml", "verbose", "yes")
	f.Add("- a", "[1]", "..", "-x", "`whoami`", "1")
	f.Add("resources:\n- {name: a, type: X/Y, properties: {v: .nan}}", "a: .inf", "a|b", "x&y", "info", "false")
	f.Fuzz(func(t *testing.T, config, params, chdir, configFile, trace, ignore string) {
		in := map[string]string{"config": config, "parameters": params, "traceLevel": trace, "ignoreSettingsFile": ignore}
		if chdir != "" {
			in["chdir"] = t.TempDir() + string(os.PathSeparator) + chdir
		}
		if configFile != "" {
			in["configFile"] = configFile
		}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		task.Out = io.Discard
		setInputs(t, in)
		fk := &fake{test: cmdrun.Result{Stdout: testOut(false, "")}, set: cmdrun.Result{Stdout: setOut}}
		err := run(&task.Run{CheckOnly: len(config)%2 == 1}, fk)
		if err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
