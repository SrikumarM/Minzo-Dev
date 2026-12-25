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
	dirs    []dir
	roleErr error
	lists   int
}

func (f *fake) Role() error { return f.roleErr }
func (f *fake) List() ([]dir, error) {
	f.lists++
	return f.dirs, nil
}

func newFake() *fake {
	return &fake{dirs: []dir{
		{Site: "Default Web Site", Application: "/", Name: "/images", PhysicalPath: `C:\inetpub\images`},
		{Site: "Default Web Site", Application: "/api", Name: "/images", PhysicalPath: `C:\inetpub\api-images`},
		{Site: "Shop", Application: "/shop/api", Name: "/assets/img", PhysicalPath: `\\files\img`, Username: `CONTOSO\web`},
	}}
}

// runWith runs the task with the inputs and returns its log and the decoded result file.
func runWith(t *testing.T, f *fake, in map[string]string) (string, []dir, error) {
	t.Helper()
	var b bytes.Buffer
	old := task.Out
	task.Out = &b
	t.Cleanup(func() { task.Out = old })
	temp := t.TempDir()
	t.Setenv("MZ_TEMP", temp)
	for _, n := range []string{"name", "site", "application"} {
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
	var res struct{ Directories []dir }
	if jerr := json.Unmarshal(data, &res); jerr != nil {
		t.Fatalf("%v: %s", jerr, data)
	}
	return b.String(), res.Directories, err
}

func TestRun(t *testing.T) {
	cases := []struct {
		in    map[string]string
		paths []string
	}{
		{map[string]string{}, []string{"Default Web Site/images", "Default Web Site/api/images", "Shop/shop/api/assets/img"}},
		{map[string]string{"name": "IMAGES"}, []string{"Default Web Site/images", "Default Web Site/api/images"}},
		{map[string]string{"name": "images", "application": "/"}, []string{"Default Web Site/images"}},
		{map[string]string{"application": "API"}, []string{"Default Web Site/api/images"}},
		{map[string]string{"site": "shop", "application": "/shop/api/", "name": "/assets/img"}, []string{"Shop/shop/api/assets/img"}},
		{map[string]string{"site": "Nope"}, nil},
		{map[string]string{"application": "shop"}, nil},
	}
	for _, c := range cases {
		log, dirs, err := runWith(t, newFake(), c.in)
		if err != nil {
			t.Fatalf("%v: %v", c.in, err)
		}
		var got []string
		for _, d := range dirs {
			got = append(got, d.Site+d.Path)
		}
		if strings.Join(got, "|") != strings.Join(c.paths, "|") {
			t.Errorf("%v: %q, want %q", c.in, got, c.paths)
		}
		n := len(c.paths)
		for _, want := range []string{"variable=count;isOutput=true]" + strconv.Itoa(n) + "\n", "variable=exists;isOutput=true]" + strconv.FormatBool(n > 0) + "\n",
			"variable=resultFile;isOutput=true]", "variable=json;isOutput=true]{\"directories\":["} {
			if !strings.Contains(log, want) {
				t.Errorf("%v: log lacks %q:\n%s", c.in, want, log)
			}
		}
	}
}

func TestFields(t *testing.T) {
	_, dirs, err := runWith(t, newFake(), map[string]string{"site": "Shop"})
	if err != nil || len(dirs) != 1 {
		t.Fatalf("%v %v", err, dirs)
	}
	want := dir{Name: "assets/img", Site: "Shop", Application: "/shop/api", Path: "/shop/api/assets/img", PhysicalPath: `\\files\img`,
		ConnectAs: "specific_user", Username: `CONTOSO\web`}
	if dirs[0] != want {
		t.Errorf("got %+v\nwant %+v", dirs[0], want)
	}
	_, dirs, _ = runWith(t, newFake(), map[string]string{"application": "/", "name": "images"})
	if len(dirs) != 1 || dirs[0].ConnectAs != "pass_through" || dirs[0].Name != "images" || dirs[0].Path != "/images" {
		t.Errorf("got %+v", dirs)
	}
}

func TestEmptyListIsAnArray(t *testing.T) {
	log, _, err := runWith(t, &fake{}, map[string]string{})
	if err != nil || !strings.Contains(log, `variable=json;isOutput=true]{"directories":[%5D}`) { // ] is escaped in a logging command
		t.Fatalf("%v\n%s", err, log)
	}
}

// TestDecode: the list decodes from an array, from one object as PowerShell 5.1 may write it, and from null.
func TestDecode(t *testing.T) {
	for text, n := range map[string]int{`{"items":[{"site":"a","name":"/x"},{"site":"b","name":"/y"}]}`: 2,
		`{"items":[{"site":"a","name":"/x"}]}`: 1, `{"items":{"site":"a","name":"/x"}}`: 1, `{"items":[]}`: 0, `{"items":null}`: 0, `{}`: 0} {
		var r listResult
		if err := json.Unmarshal([]byte(text), &r); err != nil || len(r.Items) != n || (n > 0 && r.Items[0].Site != "a") {
			t.Errorf("%s: %v, %+v", text, err, r.Items)
		}
	}
}

func TestRoleErrorStopsBeforeList(t *testing.T) {
	f := &fake{roleErr: errors.New(iis.NotInstalled)}
	_, dirs, err := runWith(t, f, map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "IIS is not installed") || f.lists > 0 || dirs != nil {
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
