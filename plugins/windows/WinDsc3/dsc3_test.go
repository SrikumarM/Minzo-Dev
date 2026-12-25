// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

type fake struct {
	noDsc   bool
	test    cmdrun.Result
	set     cmdrun.Result
	cmds    []cmdrun.Cmd
	params  string   // the parameters file's content while dsc ran
	calls   []string // changing calls only
	runErr  error
	lookups int
}

func (f *fake) LookPath(name string) (string, error) {
	f.lookups++
	if f.noDsc {
		return "", errors.New("not found")
	}
	return `C:\Program Files\DSC\dsc.exe`, nil
}

func (f *fake) Run(c cmdrun.Cmd) (cmdrun.Result, error) {
	f.cmds = append(f.cmds, c)
	for i, a := range c.Argv {
		if a == "--parameters-file" {
			b, _ := os.ReadFile(c.Argv[i+1])
			f.params = string(b)
		}
	}
	if f.runErr != nil {
		return cmdrun.Result{RC: -1}, f.runErr
	}
	res := f.test
	if op(c) == "set" {
		f.calls = append(f.calls, "set")
		res = f.set
	}
	if res.RC > 0 {
		return res, errors.New("the command exited with code")
	}
	return res, nil
}

// op is the dsc config operation of a command.
func op(c cmdrun.Cmd) string {
	for i, a := range c.Argv {
		if a == "config" {
			for _, b := range c.Argv[i+1:] {
				if b == "test" || b == "set" {
					return b
				}
			}
		}
	}
	return ""
}

const doc = `resources:
- name: mztest key
  type: Microsoft.Windows/Registry
  properties:
    keyPath: HKCU\Software\MinzoTest
    _exist: true
`

func testOut(in bool, extra string) string {
	return `{"metadata":{"Microsoft.DSC":{"operation":"test"}},"results":[{"name":"mztest key","type":"Microsoft.Windows/Registry","result":{"desiredState":{"keyPath":"HKCU\\Software\\MinzoTest","_exist":true},"actualState":{"keyPath":"HKCU\\Software\\MinzoTest","_exist":` +
		map[bool]string{true: "true", false: "false"}[in] + `},"inDesiredState":` + map[bool]string{true: "true", false: "false"}[in] + `,"differingProperties":` +
		map[bool]string{true: "[]", false: `["_exist"]`}[in] + `}}` + extra + `],"messages":[],"hadErrors":false}`
}

const setOut = `{"metadata":{"Microsoft.DSC":{"operation":"set","restartRequired":[{"service":"mzsvc"}]}},"results":[{"metadata":{"Microsoft.DSC":{"restartRequired":[{"system":"host"}]}},"name":"mztest key","type":"Microsoft.Windows/Registry","result":{"beforeState":{},"afterState":{},"changedProperties":["_exist"]}}],"messages":[],"hadErrors":false}`

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func TestInDesiredState(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	setInputs(t, map[string]string{"config": doc})
	f := &fake{test: cmdrun.Result{Stdout: testOut(true, "")}}
	r := &task.Run{}
	if err := run(r, f); err != nil {
		t.Fatal(err)
	}
	if r.Changed || len(f.calls) > 0 || len(f.cmds) != 1 {
		t.Fatalf("changed %v calls %v cmds %d", r.Changed, f.calls, len(f.cmds))
	}
	for _, s := range []string{"In the desired state: mztest key (Microsoft.Windows/Registry)", "rebootRequired;isOutput=true]false", "variable=resultFile", `"inDesiredState":true`} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output lacks %q:\n%s", s, out.String())
		}
	}
}

func TestSetWhenDiffers(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	setInputs(t, map[string]string{"config": doc, "diff": "true"})
	f := &fake{test: cmdrun.Result{Stdout: testOut(false, "")}, set: cmdrun.Result{Stdout: setOut}}
	r := &task.Run{}
	if err := run(r, f); err != nil {
		t.Fatal(err)
	}
	if !r.Changed || strings.Join(f.calls, ",") != "set" {
		t.Fatalf("changed %v calls %v", r.Changed, f.calls)
	}
	for _, s := range []string{"Not in the desired state: mztest key (Microsoft.Windows/Registry), differing: _exist", `-  "_exist": false`, `+  "_exist": true`,
		"Changing: set the configuration (1 of 1 resources differ)", "Changed mztest key (Microsoft.Windows/Registry): _exist",
		"rebootRequired;isOutput=true]true", "restart is needed: service \"mzsvc\"", "restart is needed: system \"host\"", `"changedProperties":["_exist"`} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output lacks %q:\n%s", s, out.String())
		}
	}
}

func TestServiceRestartIsNotReboot(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	setInputs(t, map[string]string{"config": doc})
	set := `{"metadata":{"Microsoft.DSC":{"restartRequired":[{"process":{"name":"x","id":4}}]}},"results":[],"messages":[],"hadErrors":false}`
	f := &fake{test: cmdrun.Result{Stdout: testOut(false, "")}, set: cmdrun.Result{Stdout: set}}
	if err := run(&task.Run{}, f); err != nil || !strings.Contains(out.String(), "rebootRequired;isOutput=true]false") || !strings.Contains(out.String(), "restart is needed: process") {
		t.Fatalf("err %v:\n%s", err, out.String())
	}
}

func TestCheckOnlyTestsOnly(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	setInputs(t, map[string]string{"config": doc})
	f := &fake{test: cmdrun.Result{Stdout: testOut(false, "")}, set: cmdrun.Result{Stdout: setOut}}
	r := &task.Run{CheckOnly: true}
	if err := run(r, f); err != nil {
		t.Fatal(err)
	}
	if !r.Changed || len(f.calls) > 0 || len(f.cmds) != 1 || op(f.cmds[0]) != "test" {
		t.Fatalf("changed %v calls %v cmds %v", r.Changed, f.calls, f.cmds)
	}
	if !strings.Contains(out.String(), "Would set the configuration") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestGroupResults(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"config": doc})
	group := `,{"name":"grp","type":"Microsoft.DSC/Group","result":[{"name":"inner","type":"Microsoft.Windows/Registry","result":{"inDesiredState":false,"differingProperties":["valueData"]}}]}`
	f := &fake{test: cmdrun.Result{Stdout: testOut(true, group)}, set: cmdrun.Result{Stdout: setOut}}
	var out bytes.Buffer
	task.Out = &out
	r := &task.Run{}
	if err := run(r, f); err != nil || !r.Changed || !strings.Contains(out.String(), "Not in the desired state: grp/inner (Microsoft.Windows/Registry)") {
		t.Fatalf("err %v changed %v:\n%s", err, r.Changed, out.String())
	}
}

func TestArgv(t *testing.T) {
	task.Out = &bytes.Buffer{}
	dir := t.TempDir()
	setInputs(t, map[string]string{"config": doc, "parameters": "siteName: web\nport: 8080", "chdir": dir, "systemRoot": filepath.Join(dir, "img"),
		"resourcePath": filepath.Join(dir, "a") + "\n" + filepath.Join(dir, "b"), "ignoreSettingsFile": "true", "traceLevel": "Info"})
	f := &fake{test: cmdrun.Result{Stdout: testOut(true, "")}}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	c := f.cmds[0]
	var pf string
	for i, a := range c.Argv {
		if a == "--parameters-file" {
			pf = c.Argv[i+1]
		}
	}
	want := []string{`C:\Program Files\DSC\dsc.exe`, "--ignore-settings-file=true", "--trace-level", "info", "--trace-format", "plaintext", "--progress-format", "none",
		"config", "--parameters-file", pf, "--system-root", filepath.Join(dir, "img"), "test", "--file", "-", "--output-format", "json"}
	if strings.Join(c.Argv, " ") != strings.Join(want, " ") {
		t.Errorf("argv\n%q\nwant\n%q", c.Argv, want)
	}
	if f.params != `{"parameters":{"port":8080,"siteName":"web"}}` {
		t.Errorf("parameters file %q", f.params)
	}
	if _, err := os.Stat(pf); !os.IsNotExist(err) {
		t.Errorf("parameters file left behind: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(c.Stdin), &m); err != nil || m["$schema"] != schemaURL {
		t.Errorf("stdin %q", c.Stdin)
	}
	env := strings.Join(c.Env, "|")
	if c.Dir != dir || env != "DSC_CONFIG_ROOT="+dir+"|DSC_RESOURCE_PATH="+filepath.Join(dir, "a")+";"+filepath.Join(dir, "b") {
		t.Errorf("dir %q env %q", c.Dir, env)
	}
	for _, a := range c.Argv {
		if strings.Contains(a, "web") {
			t.Errorf("a parameter value reached the command line: %q", c.Argv)
		}
	}
}

func TestConfigFileAndOwnSchema(t *testing.T) {
	task.Out = &bytes.Buffer{}
	dir := t.TempDir()
	file := filepath.Join(dir, "web.dsc.config.yaml")
	exe := filepath.Join(dir, "dsc.exe")
	setInputs(t, map[string]string{"configFile": file, "executable": exe, "parametersFile": filepath.Join(dir, "p.yaml")})
	f := &fake{test: cmdrun.Result{Stdout: testOut(true, "")}}
	if err := run(&task.Run{}, f); err != nil {
		t.Fatal(err)
	}
	c := f.cmds[0]
	want := []string{exe, "--trace-level", "warn", "--trace-format", "plaintext", "--progress-format", "none", "config", "--parameters-file", filepath.Join(dir, "p.yaml"),
		"test", "--file", file, "--output-format", "json"}
	if strings.Join(c.Argv, " ") != strings.Join(want, " ") || c.Stdin != "" || len(c.Env) > 0 || f.lookups > 0 {
		t.Errorf("argv %q stdin %q env %q lookups %d", c.Argv, c.Stdin, c.Env, f.lookups)
	}
	b, err := document(`{"$schema": "https://example.test/own.json", "resources": [{"name": "a", "type": "X/Y"}]}`)
	if err != nil || !strings.Contains(string(b), `"$schema":"https://example.test/own.json"`) {
		t.Errorf("own schema: %s %v", b, err)
	}
}

func TestErrors(t *testing.T) {
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"config": doc})
	cases := []struct {
		name string
		f    *fake
		want string
	}{
		{"no dsc", &fake{noDsc: true}, "dsc.exe is not on this agent's PATH"},
		{"exit code", &fake{test: cmdrun.Result{RC: 5, Stderr: "WARN x\nERROR schema says no"}}, "exited with code 5 (a resource or value does not match its JSON schema): ERROR schema says no"},
		{"unknown exit code", &fake{test: cmdrun.Result{RC: 9}}, "code 9 (an unknown error)"},
		{"not started", &fake{runErr: errors.New("file not found")}, "dsc config test: file not found"},
		{"had errors", &fake{test: cmdrun.Result{Stdout: `{"results":[],"messages":[{"name":"k","level":"Error","message":"denied"}],"hadErrors":true}`}}, "dsc reported errors: k: denied"},
		{"not json", &fake{test: cmdrun.Result{Stdout: "resources: []"}}, "read the result of dsc"},
		{"set fails", &fake{test: cmdrun.Result{Stdout: testOut(false, "")}, set: cmdrun.Result{RC: 2, Stderr: "access denied"}}, "set the configuration (1 of 1 resources differ): dsc config set exited with code 2 (a resource raised an error): access denied"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &task.Run{}
			err := run(r, c.f)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err %v, want %q", err, c.want)
			}
			if r.Changed != (c.name == "set fails") {
				t.Errorf("changed %v", r.Changed)
			}
		})
	}
}
