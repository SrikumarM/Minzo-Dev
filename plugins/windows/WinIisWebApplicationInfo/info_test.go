// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/iis"
)

type fake struct {
	apps    []app
	roleErr error
	lists   int
}

func (f *fake) Role() error { return f.roleErr }
func (f *fake) List() ([]app, error) {
	f.lists++
	return f.apps, nil
}

func newFake() *fake {
	return &fake{apps: []app{
		{Site: "Default Web Site", Path: "/api", ApplicationPool: "DefaultAppPool", PhysicalPath: `C:\inetpub\api`, EnabledProtocols: "http"},
		{Site: "Shop", Path: "/shop/api", ApplicationPool: "Shop", PhysicalPath: `\\files\api`, EnabledProtocols: "http,https", Username: `CONTOSO\web`},
		{Site: "Shop", Path: "/API", ApplicationPool: "Shop", PhysicalPath: `D:\api`},
	}}
}

// runWith runs the task with the inputs and returns its log and the decoded result file.
func runWith(t *testing.T, f *fake, in map[string]string) (string, []app, error) {
	t.Helper()
	var b bytes.Buffer
	old := task.Out
	task.Out = &b
	t.Cleanup(func() { task.Out = old })
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	for _, n := range []string{"name", "site"} {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
	err := run(f)
	files, _ := os.ReadDir(temp)
	if len(files) == 0 {
		return b.String(), nil, err
	}
	data, rerr := os.ReadFile(temp + "/" + files[0].Name())
	if rerr != nil {
		t.Fatal(rerr)
	}
	var res struct{ Applications []app }
	if jerr := json.Unmarshal(data, &res); jerr != nil {
		t.Fatalf("%v: %s", jerr, data)
	}
	return b.String(), res.Applications, err
}

func TestRun(t *testing.T) {
	cases := []struct {
		in    map[string]string
		paths []string
	}{
		{map[string]string{}, []string{"Default Web Site/api", "Shop/shop/api", "Shop/API"}},
		{map[string]string{"site": "shop"}, []string{"Shop/shop/api", "Shop/API"}},
		{map[string]string{"name": "api"}, []string{"Default Web Site/api", "Shop/API"}},
		{map[string]string{"name": "/api/", "site": "Default Web Site"}, []string{"Default Web Site/api"}},
		{map[string]string{"name": "Shop/API"}, []string{"Shop/shop/api"}},
		{map[string]string{"site": "Nope"}, nil},
		{map[string]string{"name": "x';Write-Output INJECTED;'x"}, nil},
	}
	for _, c := range cases {
		log, apps, err := runWith(t, newFake(), c.in)
		if strings.Contains(c.in["name"], "'") {
			if err == nil || !strings.Contains(err.Error(), "the input name") {
				t.Errorf("%v: err %v", c.in, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%v: %v", c.in, err)
		}
		var got []string
		for _, a := range apps {
			got = append(got, a.Site+a.Path)
		}
		if strings.Join(got, "|") != strings.Join(c.paths, "|") {
			t.Errorf("%v: %q, want %q", c.in, got, c.paths)
		}
		n := len(c.paths)
		for _, want := range []string{"variable=count;isOutput=true]" + strconv.Itoa(n) + "\n", "variable=exists;isOutput=true]" + strconv.FormatBool(n > 0) + "\n",
			"variable=resultFile;isOutput=true]", "variable=json;isOutput=true]{\"applications\":["} {
			if !strings.Contains(log, want) {
				t.Errorf("%v: log lacks %q:\n%s", c.in, want, log)
			}
		}
	}
}

func TestFields(t *testing.T) {
	_, apps, err := runWith(t, newFake(), map[string]string{"site": "Shop", "name": "shop/api"})
	if err != nil || len(apps) != 1 {
		t.Fatalf("%v %v", err, apps)
	}
	want := app{Name: "shop/api", Site: "Shop", Path: "/shop/api", ApplicationPool: "Shop", PhysicalPath: `\\files\api`, EnabledProtocols: "http,https",
		ConnectAs: "specific_user", Username: `CONTOSO\web`}
	if apps[0] != want {
		t.Errorf("got %+v\nwant %+v", apps[0], want)
	}
	_, apps, _ = runWith(t, newFake(), map[string]string{"name": "api", "site": "Default Web Site"})
	if len(apps) != 1 || apps[0].ConnectAs != "pass_through" || apps[0].Name != "api" {
		t.Errorf("got %+v", apps)
	}
}

func TestEmptyListIsAnArray(t *testing.T) {
	log, _, err := runWith(t, &fake{}, map[string]string{})
	if err != nil || !strings.Contains(log, `variable=json;isOutput=true]{"applications":[%5D}`) { // ] is escaped in a logging command
		t.Fatalf("%v\n%s", err, log)
	}
}

// TestDecode: the list decodes from an array, from one object as PowerShell 5.1 may write it, and from null.
func TestDecode(t *testing.T) {
	for text, n := range map[string]int{`{"items":[{"site":"a","path":"/x"},{"site":"b","path":"/y"}]}`: 2,
		`{"items":[{"site":"a","path":"/x"}]}`: 1, `{"items":{"site":"a","path":"/x"}}`: 1, `{"items":[]}`: 0, `{"items":null}`: 0, `{}`: 0} {
		var r listResult
		if err := json.Unmarshal([]byte(text), &r); err != nil || len(r.Items) != n || (n > 0 && r.Items[0].Site != "a") {
			t.Errorf("%s: %v, %+v", text, err, r.Items)
		}
	}
}

func TestRoleErrorStopsBeforeList(t *testing.T) {
	f := &fake{roleErr: errors.New(iis.NotInstalled)}
	_, apps, err := runWith(t, f, map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "IIS is not installed") || f.lists > 0 || apps != nil {
		t.Fatalf("err %v, lists %d", err, f.lists)
	}
}

func TestOtherOS(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the real server is not called from tests")
	}
	task.Out = &bytes.Buffer{}
	t.Setenv("MZ_TEMP", t.TempDir())
	if err := run(open()); err != errWindowsOnly {
		t.Fatalf("err %v", err)
	}
}
