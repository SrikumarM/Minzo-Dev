// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	installed map[string]*entry
	code      int
	installs  string // the id an exec installs
	calls     []string
}

func (f *fake) Find(id string) (*entry, error) { return f.installed[id], nil }
func (f *fake) Exec(cmdline string) (int, error) {
	f.calls = append(f.calls, cmdline)
	if f.installs != "" {
		f.installed[f.installs] = &entry{}
	}
	return f.code, nil
}

const code = "{0AB1C2D3-1111-2222-3333-444455556666}"

func TestRun(t *testing.T) {
	dir := t.TempDir()
	msi, exe := filepath.Join(dir, "app.msi"), filepath.Join(dir, "setup.exe")
	os.WriteFile(msi, nil, 0o644)
	os.WriteFile(exe, nil, 0o644)
	msiEntry := &entry{Name: "App", MSI: true}
	exeEntry := &entry{Name: "Tool", QuietUninstall: `"C:\Tool\uninst.exe" /S`}
	tests := []struct {
		name      string
		inputs    map[string]string
		installed map[string]*entry
		code      int
		installs  string
		checkOnly bool
		calls     string
		changed   bool
		out       string
	}{
		{"install an msi", map[string]string{"PATH": msi, "PRODUCTID": strings.ToLower(strings.Trim(code, "{}"))}, nil, 0, code, false,
			`msiexec.exe /i "` + msi + `" /qn /norestart`, true, "restartNeeded;isOutput=true]false"},
		{"msi with arguments and 3010", map[string]string{"PATH": msi, "PRODUCTID": code, "ARGUMENTS": `INSTALLDIR="D:\A B"`}, nil, 3010, code, false,
			`msiexec.exe /i "` + msi + `" /qn /norestart INSTALLDIR="D:\A B"`, true, "restartNeeded;isOutput=true]true"},
		{"installed is kept", map[string]string{"PATH": msi, "PRODUCTID": code}, map[string]*entry{code: msiEntry}, 0, "", false, "", false, ""},
		{"installed is kept without the installer file", map[string]string{"PATH": filepath.Join(dir, "gone.msi"), "PRODUCTID": code}, map[string]*entry{code: msiEntry}, 0, "", false, "", false, ""},
		{"install an exe", map[string]string{"PATH": exe, "PRODUCTID": "Tool", "ARGUMENTS": "/S"}, nil, 0, "Tool", false, `"` + exe + `" /S`, true, ""},
		{"download only when missing", map[string]string{"PATH": "https://example.test/x/app.msi", "PRODUCTID": code}, nil, 0, code, false,
			`msiexec.exe /i "` + filepath.Join("dl", "app.msi") + `" /qn /norestart`, true, ""},
		{"remove an msi", map[string]string{"PRODUCTID": code, "STATE": "absent"}, map[string]*entry{code: msiEntry}, 0, "", false,
			"msiexec.exe /x " + code + " /qn /norestart", true, ""},
		{"remove an exe with its quiet string", map[string]string{"PRODUCTID": "Tool", "STATE": "absent"}, map[string]*entry{"Tool": exeEntry}, 0, "", false,
			`"C:\Tool\uninst.exe" /S`, true, ""},
		{"absent is kept", map[string]string{"PRODUCTID": code, "STATE": "absent"}, nil, 0, "", false, "", false, ""},
		{"checkOnly changes nothing", map[string]string{"PATH": "https://example.test/app.msi", "PRODUCTID": code}, nil, 0, "", true, "", true, "Would install"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			if tt.installed == nil {
				tt.installed = map[string]*entry{}
			}
			f := &fake{installed: tt.installed, code: tt.code, installs: tt.installs}
			r := &task.Run{CheckOnly: tt.checkOnly}
			fetched := false
			err := run(r, f, func(u, dir string) (string, error) {
				fetched = true
				return filepath.Join("dl", "app.msi"), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			if fetched != strings.HasPrefix(tt.calls, `msiexec.exe /i "dl`) {
				t.Errorf("fetched %v", fetched)
			}
			if !strings.Contains(out.String(), tt.out) {
				t.Errorf("output %q lacks %q", out.String(), tt.out)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	dir := t.TempDir()
	msi := filepath.Join(dir, "app.msi")
	os.WriteFile(msi, nil, 0o644)
	tests := []struct {
		want      string
		inputs    map[string]string
		installed map[string]*entry
		code      int
		installs  string
	}{
		{"productId is required", map[string]string{"PATH": msi}, nil, 0, ""},
		{"without \\ or /", map[string]string{"PATH": msi, "PRODUCTID": `a\b`}, nil, 0, ""},
		{"path is required", map[string]string{"PRODUCTID": code}, nil, 0, ""},
		{"must start with https", map[string]string{"PATH": "http://x.test/a.msi", "PRODUCTID": code}, nil, 0, ""},
		{"plain file name", map[string]string{"PATH": "https://x.test/a/..%5C..%5Cevil.msi", "PRODUCTID": code}, nil, 0, ""},
		{"must name a .msi or .exe", map[string]string{"PATH": "https://x.test/a.zip", "PRODUCTID": code}, nil, 0, ""},
		{"cannot be read", map[string]string{"PATH": filepath.Join(dir, "none.msi"), "PRODUCTID": code}, nil, 0, ""},
		{"not an integer", map[string]string{"PATH": msi, "PRODUCTID": code, "EXPECTEDRETURNCODES": "0,ok"}, nil, 0, ""},
		{"not one of the expected", map[string]string{"PATH": msi, "PRODUCTID": code}, nil, 1603, code},
		{"is the productId right", map[string]string{"PATH": msi, "PRODUCTID": code}, nil, 0, ""},
		{"no QuietUninstallString", map[string]string{"PRODUCTID": "Tool", "STATE": "absent"}, map[string]*entry{"Tool": {}}, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			task.Out = &bytes.Buffer{}
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			if tt.installed == nil {
				tt.installed = map[string]*entry{}
			}
			err := run(&task.Run{}, &fake{installed: tt.installed, code: tt.code, installs: tt.installs}, nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want %q", err, tt.want)
			}
		})
	}
}

func TestDownload(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("plain")) }))
	defer plain.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect.msi" {
			http.Redirect(w, r, plain.URL+"/a.msi", http.StatusFound)
			return
		}
		w.Write([]byte("msi bytes"))
	}))
	defer srv.Close()
	old := http.DefaultTransport
	http.DefaultTransport = srv.Client().Transport
	defer func() { http.DefaultTransport = old }()

	file, err := download(srv.URL+"/pkg/app.msi?sig=1", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); filepath.Base(file) != "app.msi" || string(b) != "msi bytes" {
		t.Errorf("file %s holds %q", file, b)
	}
	if _, err := download(srv.URL+"/x/..%5C..%5Cevil.msi", t.TempDir()); err == nil || !strings.Contains(err.Error(), "plain file name") {
		t.Errorf("err %v, want a refused file name", err)
	}
	if _, err := download(srv.URL+"/redirect.msi", t.TempDir()); err == nil || !strings.Contains(err.Error(), "refusing the redirect") {
		t.Errorf("err %v, want a refused redirect", err)
	}
}
