// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"maps"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// with is the valid File case with some inputs replaced.
func with(kv ...string) map[string]string {
	m := maps.Clone(fileInputs)
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

func props(p string) map[string]string { return with("properties", p) }

// TestInvalidInputs: every case fails before the first Test call, so the fake sees no call at all.
func TestInvalidInputs(t *testing.T) {
	cases := []checktest.Case{
		{"resource missing", with("resource", ""), "resource is required"},
		{"resource spaces", with("resource", "   "), "resource is required"},
		{"resource newline only", with("resource", "\n"), "resource is required"},
		{"resource with a dash", with("resource", "-File"), "the input resource"},
		{"resource with a dot", with("resource", "PSDesiredStateConfiguration.File"), "the input resource"},
		{"resource with a space", with("resource", "My File"), "the input resource"},
		{"resource with a new line", with("resource", "File\nRegistry"), "the input resource"},
		{"resource wildcard", with("resource", "Fi*"), "the input resource"},
		{"resource too long", with("resource", strings.Repeat("a", 256)), "the input resource"},
		{"module missing", with("module", ""), "module is required"},
		{"module tab only", with("module", "\t"), "module is required"},
		{"module leading dot", with("module", ".Module"), "the input module"},
		{"module trailing dot", with("module", "Module."), "the input module"},
		{"module double dot", with("module", "A..B"), "the input module"},
		{"module path", with("module", `C:\Modules\Mine`), "the input module"},
		{"module relative path", with("module", `..\Mine`), "the input module"},
		{"module unix path", with("module", "/opt/mine"), "the input module"},
		{"module wildcard", with("module", "PS*"), "the input module"},
		{"module dash", with("module", "-Force"), "the input module"},
		{"version word", with("moduleVersion", "latest"), "the input moduleVersion"},
		{"version one number", with("moduleVersion", "2"), "the input moduleVersion"},
		{"version five numbers", with("moduleVersion", "1.2.3.4.5"), "the input moduleVersion"},
		{"version negative", with("moduleVersion", "-1.0"), "the input moduleVersion"},
		{"version prerelease", with("moduleVersion", "1.0.0-beta"), "the input moduleVersion"},
		{"version trailing dot", with("moduleVersion", "1.0."), "the input moduleVersion"},
		{"version huge part", with("moduleVersion", "1.99999999999"), "the input moduleVersion"},
		{"properties missing", props(""), "properties is required"},
		{"properties whitespace", props("  \t "), "properties is required"},
		{"properties newlines only", props("\n\r\n\n"), "properties is required"},
		{"property without =", props("DestinationPath"), "the input properties line 1 has no ="},
		{"property without name", props("=x"), "the input properties line 1"},
		{"property name dash", props("-DestinationPath=x"), "the input properties line 1"},
		{"property name space", props("Destination Path=x"), "the input properties line 1"},
		{"property name dollar", props("$x=1"), "the input properties line 1"},
		{"property name too long", props(strings.Repeat("N", 256) + "=x"), "the input properties line 1"},
		{"property unknown type", props("Force:boolean=true"), "the input properties line 1 (Force) has the type"},
		{"property empty type", props("Force:=true"), "the input properties line 1 (Force) has the type"},
		{"bool yes", props("Force:bool=yes"), "the input properties line 1 (Force) is typed bool"},
		{"bool 1", props("Force:bool=1"), "the input properties line 1 (Force) is typed bool"},
		{"bool empty", props("Force:bool="), "the input properties line 1 (Force) is typed bool"},
		{"int abc", props("Size:int=abc"), "the input properties line 1 (Size) is typed int"},
		{"int fraction", props("Size:int=1.5"), "the input properties line 1 (Size) is typed int"},
		{"int huge", props("Size:int=99999999999999999999"), "the input properties line 1 (Size) is typed int"},
		{"int hex", props("Size:int=0x10"), "the input properties line 1 (Size) is typed int"},
		{"int empty", props("Size:int="), "the input properties line 1 (Size) is typed int"},
		{"duplicate property", props("Ensure=Present\nensure=Absent"), "sets ensure more than once (line 2)"},
		{"tab in a value", props("Contents=a\tb"), "the input properties line 1 (Contents) holds a control character"},
		{"bell in a value", props("Contents=a\x07b"), "the input properties line 1 (Contents) holds a control character"},
		{"bare CR in a value", props("Contents=a\rb"), "the input properties line 1 (Contents) holds a control character"},
		{"bad line after a good one", props("Ensure=Present\n\nbroken"), "the input properties line 3 has no ="},
		{"secret not a property", with("secretProperties", "Password"), "secretProperties names Password, which the input properties does not set"},
		{"secret bool", with("properties", "Force:bool=true", "secretProperties", "Force"), "typed bool; only text and list"},
		{"secret int", with("properties", "Size:int=5", "secretProperties", "Size"), "typed int; only text and list"},
		{"secret bad name", with("secretProperties", "Pass word"), "the input secretProperties"},
		{"secret dash", with("secretProperties", "-Contents"), "the input secretProperties"},
		{"checkOnly yes", with("checkOnly", "yes"), "the input checkOnly"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases,
			checktest.Case{Name: "resource " + p, Inputs: with("resource", p), Want: "the input resource"},
			checktest.Case{Name: "module " + p, Inputs: with("module", p), Want: "the input module"},
			checktest.Case{Name: "version " + p, Inputs: with("moduleVersion", p), Want: "the input moduleVersion"},
			checktest.Case{Name: "property name " + p, Inputs: props(p + "=x"), Want: "the input properties line 1"},
			checktest.Case{Name: "secret name " + p, Inputs: with("secretProperties", p), Want: "the input secretProperties"},
		)
	}
	for _, p := range []string{"x;echo INJECTED", "$(echo INJECTED)", "a`b", `a"b`, "a'b", "a|b", "a&b"} {
		cases = append(cases, checktest.Case{Name: "resource " + p, Inputs: with("resource", p), Want: "the input resource"})
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{}
		err := runMain(r, f)
		return f.calls, err
	})
}

// runMain is run with the checkOnly input read as task.Main reads it.
func runMain(r *task.Run, f *fake) error {
	if _, _, err := task.Bool("checkOnly"); err != nil {
		return err
	}
	return run(r, f)
}

// TestNUL: a NUL cannot reach a task through its environment on Windows; where the OS takes one, it fails the input.
func TestNUL(t *testing.T) {
	task.Out = &bytes.Buffer{}
	for input, want := range map[string]string{"resource": "the input resource", "module": "the input module",
		"properties": "the input properties line 1 (Contents) holds a control character"} {
		t.Run(input, func(t *testing.T) {
			setInputs(t, fileInputs)
			v := "File\x00x"
			if input == "properties" {
				v = "Contents=a\x00b"
			}
			if err := os.Setenv("INPUT_"+task.EnvName(input), v); err != nil {
				t.Skipf("this OS refuses a NUL in the environment: %v", err)
			}
			f := &fake{}
			err := run(&task.Run{}, f)
			if err == nil || !strings.Contains(err.Error(), want) || len(f.calls) != 0 {
				t.Errorf("err %v calls %q", err, f.calls)
			}
		})
	}
}

// TestValuesStayData: a property value is data passed as written, never checked as a name or run.
func TestValuesStayData(t *testing.T) {
	task.Out = &bytes.Buffer{}
	for _, p := range append(checktest.Injections, "x;echo INJECTED", "../..", `C:\`, `\\server\share`, "-Recurse") {
		setInputs(t, props("Contents="+p))
		f := &fake{inState: true}
		if err := run(&task.Run{}, f); err != nil || len(f.reqs) != 1 || f.reqs[0].Properties[0].Value != p {
			t.Errorf("value %q: err %v reqs %v", p, err, f.reqs)
		}
	}
}

func FuzzInputs(f *testing.F) {
	f.Add("File", "PSDesiredStateConfiguration", "", "DestinationPath=C:\\minzo-plugin-test\\a\nForce:bool=true", "", "false")
	f.Add("Registry", "PSDesiredStateConfiguration", "1.1", "Key=HKLM:\\SOFTWARE\\Minzo\nValueData:list=a,b\nN:int=5", "ValueData", "true")
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "1", "a`b=c", "-x", "yes")
	f.Add("File", "A..B", "1.0.0-beta", "Size:int=abc\nSize=2", "Size", "")
	f.Add("-File", "-Force", "latest", "=x\n\n\r\n", "Password", "maybe")
	f.Add("File", "M", "", "Force:bool=yes|x&y", "", "")
	f.Add("File", "M", "", "Contents=a\x00b", "", "")
	f.Fuzz(func(t *testing.T, resource, module, version, properties, secretProps, checkOnly string) {
		in := map[string]string{"resource": resource, "module": module, "moduleVersion": version,
			"properties": properties, "secretProperties": secretProps, "checkOnly": checkOnly}
		for k, v := range in {
			if strings.ContainsRune(v, 0) && os.Setenv("INPUT_"+task.EnvName(k), v) != nil {
				t.Skip("this OS refuses a NUL in the environment")
			}
			t.Setenv("INPUT_"+task.EnvName(k), v)
		}
		task.Out = &bytes.Buffer{}
		co, _, err := task.Bool("checkOnly")
		if err != nil {
			return // task.Main fails the step before run
		}
		r := &task.Run{CheckOnly: co}
		fk := &fake{}
		// The fake never fails, so an error is an input error and must come before any call.
		if err := run(r, fk); err != nil {
			if len(fk.calls) != 0 || r.Changed {
				t.Errorf("calls %q changed %v after the error %v", fk.calls, r.Changed, err)
			}
			return
		}
		if co && len(fk.changes()) != 0 {
			t.Errorf("checkOnly made a changing call: %q", fk.calls)
		}
	})
}
