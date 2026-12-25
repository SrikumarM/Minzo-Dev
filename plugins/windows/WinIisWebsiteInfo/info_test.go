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
	sites   []site
	roleErr error
	calls   []string
}

func (f *fake) Role() error { return f.roleErr }
func (f *fake) Sites(name string) ([]site, error) {
	f.calls = append(f.calls, "Sites "+name)
	var out []site
	for _, s := range f.sites {
		if name == "" || strings.EqualFold(s.Name, name) {
			out = append(out, s)
		}
	}
	return out, nil
}

func newFake() *fake {
	return &fake{sites: []site{
		{Name: "Default Web Site", ID: 1, State: "Started", PhysicalPath: `%SystemDrive%\inetpub\wwwroot`, ApplicationPool: "DefaultAppPool",
			Bindings: []binding{{Protocol: "http", Info: "*:80:"}, {Protocol: "net.tcp", Info: "808:*"}}},
		{Name: "MinzoTestSite", ID: 7, State: "Stopped", PhysicalPath: `C:\inetpub\mz`, ApplicationPool: "MzPool",
			Bindings: []binding{{Protocol: "https", Info: "[::1]:8443:mz.example.com", SslFlags: 3, CertificateHash: "AB", CertificateStoreName: "My"}}},
		{Name: "Empty", ID: 9},
	}}
}

func runWith(t *testing.T, f *fake, name string) (string, map[string]any, error) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	t.Setenv("INPUT_NAME", name)
	var b bytes.Buffer
	task.Out = &b
	err := run(f)
	var res map[string]any
	const tag = "variable=resultFile;isOutput=true]"
	if i := strings.Index(b.String(), tag); i >= 0 {
		data, rerr := os.ReadFile(strings.SplitN(b.String()[i+len(tag):], "\n", 2)[0])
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
	sites := res["sites"].([]any)
	if len(sites) != 3 || !strings.Contains(out, "count;isOutput=true]3\n") || !strings.Contains(out, "exists;isOutput=true]true\n") {
		t.Fatalf("result %v\n%s", res, out)
	}
	first := sites[0].(map[string]any)["bindings"].([]any)
	if b := first[0].(map[string]any); b["ip"] != "*" || b["port"] != 80.0 || b["hostname"] != "" {
		t.Errorf("http binding %v", b)
	}
	if b := first[1].(map[string]any); b["ip"] != "" || b["port"] != 0.0 || b["bindingInformation"] != "808:*" {
		t.Errorf("net.tcp binding %v", b)
	}
	b := sites[1].(map[string]any)["bindings"].([]any)[0].(map[string]any)
	if b["ip"] != "[::1]" || b["port"] != 8443.0 || b["hostname"] != "mz.example.com" || b["useSni"] != true || b["useCcs"] != true {
		t.Errorf("https binding %v", b)
	}
	if bs, ok := sites[2].(map[string]any)["bindings"].([]any); !ok || len(bs) != 0 {
		t.Errorf("a site without bindings gives %v, want []", sites[2])
	}
}

func TestOneAndMissing(t *testing.T) {
	_, res, err := runWith(t, newFake(), "minzotestsite")
	if err != nil || len(res["sites"].([]any)) != 1 {
		t.Errorf("one: %v %v", err, res)
	}
	out, res, err := runWith(t, newFake(), "MinzoNoSuchSite")
	if err != nil || len(res["sites"].([]any)) != 0 || res["exists"] != false || !strings.Contains(out, "exists;isOutput=true]false\n") {
		t.Errorf("missing: %v %v", err, res)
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
		if strings.Contains(sitesScript, bad) {
			t.Errorf("the script holds %s", bad)
		}
	}
}

func TestInvalidInputs(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	cases := []checktest.Case{
		{"name with a new line", map[string]string{"name": "Mz\nSite"}, "the input name"},
		{"name with a tab", map[string]string{"name": "Mz\tSite"}, "the input name"},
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

func TestInjectionIsData(t *testing.T) {
	for _, p := range []string{"x`", "Write-Output INJECTED", "x (INJECTED)"} {
		if _, res, err := runWith(t, newFake(), p); err != nil || len(res["sites"].([]any)) != 0 {
			t.Errorf("%q: %v, %v", p, err, res)
		}
	}
}

func FuzzInputs(f *testing.F) {
	for _, s := range []string{"Default Web Site", "", "Mz\nSite", "x';Write-Output INJECTED;'", "$(x)", "-x", "a*", strings.Repeat("a", 256)} {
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
