// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/httpget"
	"minzo.dev/plugins/internal/task"
)

type fake struct {
	installed map[string]*entry
	versions  map[string]string // FileVersion by path
	services  map[string]bool
	code      int
	installs  string // the id an exec installs
	onExec    func() // runs on every exec or package add
	calls     []string
	cmds      []command
	readyErr  error
}

func (f *fake) Ready() error                      { return f.readyErr }
func (f *fake) Find(_, id string) (*entry, error) { return f.installed[id], nil }
func (f *fake) Exec(c command) (int, error) {
	f.calls = append(f.calls, c.Line)
	f.cmds = append(f.cmds, c)
	f.changed()
	return f.code, nil
}
func (f *fake) Appx(file, fullName string) error {
	if fullName != "" {
		f.calls = append(f.calls, "appx remove "+fullName)
		return nil
	}
	f.calls = append(f.calls, "appx add "+file)
	f.changed()
	return nil
}
func (f *fake) Service(name string) (bool, error)       { return f.services[name], nil }
func (f *fake) FileVersion(file string) (string, error) { return f.versions[file], nil }
func (f *fake) changed() {
	if f.installs != "" {
		f.installed[f.installs] = &entry{}
	}
	if f.onExec != nil {
		f.onExec()
	}
}

const (
	code  = "{0AB1C2D3-1111-2222-3333-444455556666}"
	prod1 = "{11111111-1111-1111-1111-111111111111}"
	prod2 = "{22222222-2222-2222-2222-222222222222}"
)

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	msi, exe, msp, msix := filepath.Join(dir, "app.msi"), filepath.Join(dir, "setup.exe"), filepath.Join(dir, "fix.msp"), filepath.Join(dir, "app.msix")
	marker := filepath.Join(dir, "marker.txt")
	for _, f := range []string{msi, exe, msp, msix, marker} {
		os.WriteFile(f, nil, 0o644)
	}
	log := filepath.Join(dir, "install.log")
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
		{"install an msi", map[string]string{"path": msi, "productId": strings.ToLower(strings.Trim(code, "{}"))}, nil, 0, code, false,
			`msiexec.exe /i "` + msi + `" /qn /norestart`, true, "restartNeeded;isOutput=true]false"},
		{"msi with arguments and 3010", map[string]string{"path": msi, "productId": code, "arguments": `INSTALLDIR="D:\A B"`}, nil, 3010, code, false,
			`msiexec.exe /i "` + msi + `" /qn /norestart INSTALLDIR="D:\A B"`, true, "rebootRequired;isOutput=true]true"},
		{"rc output", map[string]string{"path": msi, "productId": code}, nil, 3010, code, false,
			`msiexec.exe /i "` + msi + `" /qn /norestart`, true, "rc;isOutput=true]3010"},
		{"msi with a log", map[string]string{"path": msi, "productId": code, "logPath": log, "provider": "msi"}, nil, 0, code, false,
			`msiexec.exe /i "` + msi + `" /qn /norestart /L*V "` + log + `"`, true, ""},
		{"installed is kept", map[string]string{"path": msi, "productId": code}, map[string]*entry{code: msiEntry}, 0, "", false, "", false, ""},
		{"installed is kept without the installer file", map[string]string{"path": filepath.Join(dir, "gone.msi"), "productId": code}, map[string]*entry{code: msiEntry}, 0, "", false, "", false, ""},
		{"install an exe", map[string]string{"path": exe, "productId": "Tool", "arguments": "/S"}, nil, 0, "Tool", false, `"` + exe + `" /S`, true, ""},
		{"arguments as a list", map[string]string{"path": exe, "productId": "Tool", "arguments": "/S\n  /D=C:\\A B\n\nNAME=\"x\"\n"}, nil, 0, "Tool", false,
			`"` + exe + `" /S "/D=C:\A B" "NAME=\"x\""`, true, ""},
		{"download only when missing", map[string]string{"path": "https://example.test/x/app.msi", "productId": code}, nil, 0, code, false,
			`msiexec.exe /i "` + filepath.Join("dl", "app.msi") + `" /qn /norestart`, true, ""},
		{"remove an msi", map[string]string{"productId": code, "state": "absent"}, map[string]*entry{code: msiEntry}, 0, "", false,
			"msiexec.exe /x " + code + " /qn /norestart", true, ""},
		{"remove an msi with a log", map[string]string{"productId": code, "state": "absent", "logPath": log}, map[string]*entry{code: msiEntry}, 0, "", false,
			"msiexec.exe /x " + code + ` /qn /norestart /L*V "` + log + `"`, true, ""},
		{"remove an exe with its quiet string", map[string]string{"productId": "Tool", "state": "absent"}, map[string]*entry{"Tool": exeEntry}, 0, "", false,
			`"C:\Tool\uninst.exe" /S`, true, ""},
		{"auto with an exe path removes an MSI product by its code", map[string]string{"productId": code, "state": "absent", "path": exe},
			map[string]*entry{code: {MSI: true, QuietUninstall: "x.exe"}}, 0, "", false, "msiexec.exe /x " + code + " /qn /norestart", true, ""},
		{"provider registry removes with the quiet string", map[string]string{"productId": code, "state": "absent", "provider": "registry"},
			map[string]*entry{code: {MSI: true, QuietUninstall: `"C:\Tool\u.exe" /quiet`}}, 0, "", false, `"C:\Tool\u.exe" /quiet`, true, ""},
		{"absent is kept", map[string]string{"productId": code, "state": "absent"}, nil, 0, "", false, "", false, ""},
		{"checkOnly changes nothing", map[string]string{"path": "https://example.test/app.msi", "productId": code}, nil, 0, "", true, "", true, "Would install"},
		{"install a patch", map[string]string{"path": msp, "productId": code}, nil, 0, code, false, `msiexec.exe /p "` + msp + `" /qn /norestart`, true, ""},
		{"remove a patch from each product", map[string]string{"productId": code, "state": "absent", "provider": "msp"},
			map[string]*entry{code: {Products: []string{prod1, prod2}}}, 0, "", false,
			"msiexec.exe /package " + prod1 + " /uninstall " + code + " /qn /norestart|msiexec.exe /package " + prod2 + " /uninstall " + code + " /qn /norestart", true, ""},
		{"add an app package", map[string]string{"path": msix, "productId": "Contoso.App"}, nil, 0, "Contoso.App", false, "appx add " + msix, true, ""},
		{"remove an app package", map[string]string{"productId": "Contoso.App", "state": "absent", "provider": "msix"},
			map[string]*entry{"Contoso.App": {FullName: "Contoso.App_1.0.0.0_x64__abc"}}, 0, "", false, "appx remove Contoso.App_1.0.0.0_x64__abc", true, ""},
		{"remove by a local msi without productId", map[string]string{"path": msi, "state": "absent", "createsPath": marker}, nil, 0, "", false,
			`msiexec.exe /x "` + msi + `" /qn /norestart`, true, ""},
		{"remove by an uninstaller without productId", map[string]string{"path": exe, "state": "absent", "createsPath": marker, "arguments": "/S"}, nil, 0, "", false,
			`"` + exe + `" /S`, true, ""},
		{"creates only, gone, is kept absent", map[string]string{"path": exe, "state": "absent", "createsPath": filepath.Join(dir, "none")}, nil, 0, "", false, "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.inputs)
			if tt.installed == nil {
				tt.installed = map[string]*entry{}
			}
			f := &fake{installed: tt.installed, code: tt.code, installs: tt.installs}
			r := &task.Run{CheckOnly: tt.checkOnly}
			fetched := false
			err := run(r, f, func(u, dir string, o httpget.Options) (string, error) {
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

// TestCreates: every check given must hold; the run after an install checks them all again.
func TestCreates(t *testing.T) {
	dir := t.TempDir()
	exe, app := filepath.Join(dir, "setup.exe"), filepath.Join(dir, "app.exe")
	os.WriteFile(exe, nil, 0o644)
	installApp := func(f *fake) func() {
		return func() { os.WriteFile(app, nil, 0o644); f.versions[app] = "2.0.0.0"; f.services["MzSvc"] = true }
	}
	tests := []struct {
		name     string
		inputs   map[string]string
		before   func(f *fake) // the state before the run
		changed  bool
		wantErr  string
		noRecord bool // the installer does nothing
	}{
		{"path found", map[string]string{"createsPath": app}, func(f *fake) { os.WriteFile(app, nil, 0o644) }, false, "", false},
		{"path missing", map[string]string{"createsPath": app}, nil, true, "", false},
		{"version matches with fewer parts", map[string]string{"createsPath": app, "createsVersion": "2.0"}, func(f *fake) { os.WriteFile(app, nil, 0o644); f.versions[app] = "2.0.0.0" }, false, "", false},
		{"other version is installed over", map[string]string{"createsPath": app, "createsVersion": "2.0.0.0"}, func(f *fake) { os.WriteFile(app, nil, 0o644); f.versions[app] = "1.9.0.0" }, true, "", false},
		{"service missing", map[string]string{"createsService": "MzSvc"}, nil, true, "", false},
		{"service found", map[string]string{"createsService": "MzSvc"}, func(f *fake) { f.services["MzSvc"] = true }, false, "", false},
		{"productId found but path missing", map[string]string{"productId": "Tool", "createsPath": app}, func(f *fake) { f.installed["Tool"] = &entry{} }, true, "", false},
		{"all found", map[string]string{"productId": "Tool", "createsPath": app, "createsService": "MzSvc"}, func(f *fake) { installApp(f)(); f.installed["Tool"] = &entry{} }, false, "", false},
		{"still missing after the install", map[string]string{"createsPath": app}, nil, true, "is the productId right", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Remove(app)
			task.Out = &bytes.Buffer{}
			tt.inputs["path"] = exe
			setInputs(t, tt.inputs)
			f := &fake{installed: map[string]*entry{}, versions: map[string]string{}, services: map[string]bool{}}
			if tt.before != nil {
				tt.before(f)
			}
			if !tt.noRecord {
				f.onExec = installApp(f)
				f.installs = "Tool"
			}
			r := &task.Run{}
			err := run(r, f, nil)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err %v, want %q", err, tt.wantErr)
			}
			if r.Changed != tt.changed || len(f.calls) > 0 != tt.changed {
				t.Errorf("changed %v calls %q, want changed %v", r.Changed, f.calls, tt.changed)
			}
		})
	}
}

func TestCommandOptions(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "setup.exe")
	os.WriteFile(exe, nil, 0o644)
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"path": exe, "productId": "Tool", "chdir": dir, "waitForChildren": "true"})
	f := &fake{installed: map[string]*entry{}, installs: "Tool"}
	if err := run(&task.Run{}, f, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.cmds) != 1 || f.cmds[0].Dir != dir || !f.cmds[0].Wait {
		t.Errorf("commands %+v, want one in %s that waits", f.cmds, dir)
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
		{"productId is required", map[string]string{"path": msi}, nil, 0, ""},
		{"without \\ or /", map[string]string{"path": msi, "productId": `a\b`}, nil, 0, ""},
		{"path is required", map[string]string{"productId": code}, nil, 0, ""},
		{"must start with https", map[string]string{"path": "http://x.test/a.msi", "productId": code}, nil, 0, ""},
		{"plain file name", map[string]string{"path": "https://x.test/a/..%5C..%5Cevil.msi", "productId": code}, nil, 0, ""},
		{"must name a .msi", map[string]string{"path": "https://x.test/a.zip", "productId": code}, nil, 0, ""},
		{"cannot be read", map[string]string{"path": filepath.Join(dir, "none.msi"), "productId": code}, nil, 0, ""},
		{"not an integer", map[string]string{"path": msi, "productId": code, "expectedReturnCodes": "0,ok"}, nil, 0, ""},
		{"not one of the expected", map[string]string{"path": msi, "productId": code}, nil, 1603, code},
		{"is the productId right", map[string]string{"path": msi, "productId": code}, nil, 0, ""},
		{"no QuietUninstallString", map[string]string{"productId": "Tool", "state": "absent"}, map[string]*entry{"Tool": {}}, 0, ""},
		{"logPath works only for msi", map[string]string{"productId": "Tool", "state": "absent", "logPath": filepath.Join(dir, "l.log")}, map[string]*entry{"Tool": {QuietUninstall: "u.exe"}}, 0, ""},
		{"not applied to any product", map[string]string{"productId": code, "state": "absent", "provider": "msp"}, map[string]*entry{code: {}}, 0, ""},
		{"not a product code", map[string]string{"productId": code, "state": "absent", "provider": "msp"}, map[string]*entry{code: {Products: []string{"x /i y"}}}, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			task.Out = &bytes.Buffer{}
			setInputs(t, tt.inputs)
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

func TestQuoteArg(t *testing.T) {
	for in, want := range map[string]string{`/S`: `/S`, `a b`: `"a b"`, `a"b`: `"a\"b"`, `C:\x y\`: `"C:\x y\\"`, `a\"b`: `"a\\\"b"`, `C:\x\y`: `C:\x\y`} {
		if got := quoteArg(in); got != want {
			t.Errorf("quoteArg(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestDownload(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("plain")) }))
	defer plain.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect.msi":
			http.Redirect(w, r, plain.URL+"/a.msi", http.StatusFound)
		case "/missing.msi":
			http.NotFound(w, r)
		default:
			if r.Header.Get("X-Test") != "1" {
				http.Error(w, "no header", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Disposition", `attachment; filename="evil.bat"`)
			w.Write([]byte("msi bytes"))
		}
	}))
	defer srv.Close()
	o := httpget.Options{Insecure: true, Header: http.Header{"X-Test": {"1"}}}

	file, err := download(srv.URL+"/pkg/app.msi?sig=1", t.TempDir(), o)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); filepath.Base(file) != "app.msi" || string(b) != "msi bytes" {
		t.Errorf("file %s holds %q", file, b)
	}
	if _, err := download(srv.URL+"/x/..%5C..%5Cevil.msi", t.TempDir(), o); err == nil || !strings.Contains(err.Error(), "plain file name") {
		t.Errorf("err %v, want a refused file name", err)
	}
	for path, want := range map[string]string{"/redirect.msi": "refusing the redirect", "/missing.msi": "404"} {
		dir := t.TempDir()
		if _, err := download(srv.URL+path, dir, o); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err %v, want %q", path, err, want)
		}
		if left, _ := os.ReadDir(dir); len(left) > 0 {
			t.Errorf("%s: left %v behind", path, left)
		}
	}
}

// TestNotReady: an agent that is not an administrator fails before an installer or uninstaller would run, so
// the step reports no change; checkOnly still reports it. An msix package needs no administrator.
func TestNotReady(t *testing.T) {
	dir := t.TempDir()
	msi, msix := filepath.Join(dir, "app.msi"), filepath.Join(dir, "app.msix")
	os.WriteFile(msi, nil, 0o644)
	os.WriteFile(msix, nil, 0o644)
	notAdmin := errors.New("installing or removing a package needs an agent running as administrator")
	for _, in := range []map[string]string{
		{"path": msi, "productId": code, "state": "present"},
		{"path": "", "productId": code, "state": "absent"},
	} {
		task.Out = &bytes.Buffer{}
		setInputs(t, in)
		installed := map[string]*entry{}
		if in["state"] == "absent" {
			installed[code] = &entry{Name: "App", MSI: true}
		}
		f := &fake{installed: installed, installs: code, readyErr: notAdmin}
		r := &task.Run{}
		if err := run(r, f, nil); !errors.Is(err, notAdmin) || r.Changed || len(f.calls) > 0 {
			t.Errorf("%v: err %v, changed %v, calls %q", in, err, r.Changed, f.calls)
		}
		r = &task.Run{CheckOnly: true}
		if err := run(r, f, nil); err != nil || !r.Changed {
			t.Errorf("%v checkOnly: err %v, changed %v", in, err, r.Changed)
		}
	}
	task.Out = &bytes.Buffer{}
	setInputs(t, map[string]string{"path": msix, "productId": "Contoso.App", "state": "present", "provider": "msix"})
	f := &fake{installed: map[string]*entry{}, installs: "Contoso.App", readyErr: notAdmin}
	if err := run(&task.Run{}, f, nil); err != nil || len(f.calls) != 1 {
		t.Errorf("msix: err %v, calls %q", err, f.calls)
	}
}
