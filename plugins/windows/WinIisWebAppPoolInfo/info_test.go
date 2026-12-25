// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
	"minzo.dev/plugins/windows/internal/iis"
)

type fake struct {
	pools   []json.RawMessage
	roleErr error
	calls   []string
}

func (f *fake) Role() error { return f.roleErr }
func (f *fake) Pools(name string) ([]json.RawMessage, error) {
	f.calls = append(f.calls, "Pools "+name)
	if name == "" {
		return f.pools, nil
	}
	var out []json.RawMessage
	for _, p := range f.pools {
		var x struct{ Name string }
		json.Unmarshal(p, &x)
		if strings.EqualFold(x.Name, name) {
			out = append(out, p)
		}
	}
	return out, nil
}

func newFake() *fake {
	return &fake{pools: []json.RawMessage{
		json.RawMessage(`{"name":"DefaultAppPool","state":"Started","attributes":{"managedPipelineMode":"Integrated"},"processModel":{"identityType":"ApplicationPoolIdentity"},"recycling":{"periodicRestart":{"time":"1.05:00:00","schedule":[]}}}`),
		json.RawMessage(`{"name":"MzPool","state":"Stopped","attributes":{"autoStart":false}}`),
	}}
}

// runWith runs with name and returns the outputs and the decoded result file.
func runWith(t *testing.T, f *fake, name string) (string, map[string]any, error) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	t.Setenv("INPUT_NAME", name)
	var b bytes.Buffer
	task.Out = &b
	err := run(f)
	var res map[string]any
	if i := strings.Index(b.String(), "variable=resultFile;isOutput=true]"); i >= 0 {
		path := strings.SplitN(b.String()[i+len("variable=resultFile;isOutput=true]"):], "\n", 2)[0]
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if jerr := json.Unmarshal(data, &res); jerr != nil {
			t.Fatal(jerr)
		}
	}
	return b.String(), res, err
}

func TestList(t *testing.T) {
	out, res, err := runWith(t, newFake(), "")
	if err != nil {
		t.Fatal(err)
	}
	if pools := res["appPools"].([]any); len(pools) != 2 || res["exists"] != true {
		t.Errorf("result %v", res)
	}
	for _, want := range []string{"variable=count;isOutput=true]2\n", "variable=exists;isOutput=true]true\n", `"time":"1.05:00:00"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestOne(t *testing.T) {
	out, res, err := runWith(t, newFake(), "mzpool")
	if err != nil {
		t.Fatal(err)
	}
	pools := res["appPools"].([]any)
	if len(pools) != 1 || pools[0].(map[string]any)["state"] != "Stopped" || !strings.Contains(out, "count;isOutput=true]1\n") {
		t.Errorf("result %v\n%s", res, out)
	}
}

func TestMissing(t *testing.T) {
	out, res, err := runWith(t, newFake(), "MinzoNoSuchPool")
	if err != nil {
		t.Fatal(err)
	}
	if pools := res["appPools"].([]any); len(pools) != 0 || res["exists"] != false || !strings.Contains(out, "exists;isOutput=true]false\n") {
		t.Errorf("result %v\n%s", res, out)
	}
}

func TestNoIIS(t *testing.T) {
	f := newFake()
	f.roleErr = errors.New(iis.NotInstalled)
	if _, _, err := runWith(t, f, ""); err == nil || !strings.Contains(err.Error(), "IIS is not installed") || len(f.calls) > 0 {
		t.Errorf("%v, calls %q", err, f.calls)
	}
}

func TestScriptIsData(t *testing.T) {
	for _, bad := range []string{"$env:", "Invoke-Expression", `IIS:\`} {
		if strings.Contains(poolsScript, bad) {
			t.Errorf("the script holds %s", bad)
		}
	}
}

func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	cases := []checktest.Case{
		{"name with a new line", map[string]string{"name": "Mz\nPool"}, "the input name"},
		{"name with a tab", map[string]string{"name": "Mz\tPool"}, "the input name"},
		{"name wildcard", map[string]string{"name": "Mz*"}, "the input name"},
		{"name path", map[string]string{"name": `..\x`}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("a", 256)}, "the input name"},
	}
	for _, s := range checktest.Injections {
		if strings.ContainsAny(s, iis.BadNameChars) || strings.HasPrefix(s, "-") {
			cases = append(cases, checktest.Case{Name: "name " + s, Inputs: map[string]string{"name": s}, Want: "the input name"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := newFake()
		err := run(f)
		if left, _ := os.ReadDir(temp); len(left) > 0 {
			f.calls = append(f.calls, "a result file was written")
		}
		return f.calls, err
	})
}

// TestInjectionIsData: payloads that are valid names reach IIS only as data and match nothing.
func TestInjectionIsData(t *testing.T) {
	for _, p := range []string{"x`", "Write-Output INJECTED", "x (INJECTED)"} {
		if _, res, err := runWith(t, newFake(), p); err != nil || len(res["appPools"].([]any)) != 0 {
			t.Errorf("%q: %v, %v", p, err, res)
		}
	}
}

func FuzzInputs(f *testing.F) {
	for _, s := range []string{"DefaultAppPool", "", "Mz Pool", "Mz\nPool", "x';Write-Output INJECTED;'", "$(x)", "-x", "a*", strings.Repeat("a", 256)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if strings.ContainsRune(name, 0) {
			t.Skip("an environment variable cannot hold NUL")
		}
		task.Out = io.Discard
		t.Setenv("MZ_TEMP", t.TempDir())
		t.Setenv("INPUT_NAME", name)
		fk := newFake()
		if err := run(fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after reading IIS", err)
		}
	})
}

// Environment variable values can hold secrets; the script must list their names only.
func TestEnvironmentVariablesNamesOnly(t *testing.T) {
	if !strings.Contains(poolsScript, `-eq 'environmentVariables') { $m['environmentVariables'] = @(foreach ($x in $c.GetCollection()) { [string]$x.GetAttributeValue('name') }); continue }`) {
		t.Error("the script no longer keeps environment variable values out of the result")
	}
}
