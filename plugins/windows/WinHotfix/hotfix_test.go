// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const (
	idA     = "Package_for_KB5034441~31bf3856ad364e35~amd64~~19041.3920.1.0"
	idSSU   = "Package_for_ServicingStack_3920~31bf3856ad364e35~amd64~~19041.3920.1.1"
	idLCU   = "Package_for_RollupFix~31bf3856ad364e35~amd64~~19041.3930.1.8"
	idOld   = "Package_for_RollupFix~31bf3856ad364e35~amd64~~19041.3803.1.6"
	idOther = "Package_for_KB5011048~31bf3856ad364e35~amd64~~10.0.9277.1"
	idWim   = "Package_for_KB5040000~31bf3856ad364e35~amd64~~26100.1.1.0" // installed from wim.msu, which holds no .cab
)

// fake is dism.exe and expand.exe. installed holds package states; a missing package is Not Present.
// cabs maps a .cab path (a source, or one Expand returns) to the package it holds and its KB.
type fake struct {
	notAdmin  bool
	order     []string
	installed map[string]string
	kbs       map[string]string // package -> KB, for /Get-PackageInfo
	cabs      map[string]string // cab path -> package
	msu       map[string][]string
	rc        int
	failOut   string
	calls     []string
	reads     []string
	cleaned   int
}

func newFake(dir string) *fake {
	return &fake{order: []string{idOther, idSSU, idOld, idLCU},
		installed: map[string]string{idOther: "Installed", idSSU: "Installed", idOld: "Superseded", idLCU: "Not Present"},
		kbs:       map[string]string{idA: "KB5034441", idSSU: "KB5034584", idLCU: "KB5034763", idOld: "KB5033372", idOther: "KB5011048"},
		cabs: map[string]string{filepath.Join(dir, "a.cab"): idA, `X:\exp\Windows10.0-KB5034763-x64.cab`: idLCU,
			`X:\exp\SSU-19041.3920-x64.cab`: idSSU, filepath.Join(dir, "other.cab"): idOther},
		msu: map[string][]string{filepath.Join(dir, "lcu.msu"): {`X:\exp\SSU-19041.3920-x64.cab`, `X:\exp\Windows10.0-KB5034763-x64.cab`},
			filepath.Join(dir, "wim.msu"): nil}}
}

func (f *fake) Elevated() bool { return !f.notAdmin }

func (f *fake) Expand(msu string) ([]string, func(), error) {
	f.reads = append(f.reads, "expand "+msu)
	cabs, ok := f.msu[msu]
	if !ok {
		return nil, nil, errors.New("expand.exe exited with code 1: Can't open input file")
	}
	return cabs, func() { f.cleaned++ }, nil
}

func (f *fake) state(id string) string {
	if s := f.installed[id]; s != "" {
		return s
	}
	return "Not Present"
}

func (f *fake) info(id string) string {
	kb := strings.TrimPrefix(f.kbs[id], "KB")
	return fmt.Sprintf("\r\nPackage information:\r\n\r\nPackage Identity : %s\r\nApplicable : Yes\r\nDescription : Fix for KB%s\r\n"+
		"Release Type : Security Update\r\nRestart Required : Possible\r\nSupport Information : http://support.microsoft.com/?kbid=%s\r\n"+
		"State : %s\r\n\r\nThe operation completed successfully.\r\n", id, kb, kb, f.state(id))
}

func (f *fake) Dism(args ...string) (string, int, error) {
	if len(args) < 3 || args[0] != "/Online" || args[1] != "/English" {
		return "", 87, fmt.Errorf("unexpected args %q", args)
	}
	call := strings.Join(args[2:], " ")
	arg := func(prefix string) string { return strings.TrimPrefix(args[3], prefix) }
	switch args[2] {
	case "/Get-Packages":
		f.reads = append(f.reads, call)
		var b strings.Builder
		b.WriteString("\r\nDeployment Image Servicing and Management tool\r\nVersion: 10.0.19041.3636\r\n\r\nImage Version: 10.0.19045.3803\r\n\r\nPackages listing:\r\n\r\n" +
			"------------------------------------------------------------------------- | ------------- | --------------- | ------------------\r\n" +
			"Package Identity                                                          | State         | Release Type    | Install Time      \r\n" +
			"------------------------------------------------------------------------- | ------------- | --------------- | ------------------\r\n")
		for _, id := range f.order {
			if s := f.installed[id]; s != "" && s != "Not Present" {
				fmt.Fprintf(&b, "%-73s | %-13s | Security Update | 1/9/2024 9:00 PM\r\n", id, s)
			}
		}
		b.WriteString("\r\nThe operation completed successfully.\r\n")
		return b.String(), 0, nil
	case "/Get-PackageInfo":
		f.reads = append(f.reads, call)
		if strings.HasPrefix(args[3], "/PackageName:") {
			return f.info(arg("/PackageName:")), 0, nil
		}
		id, ok := f.cabs[arg("/PackagePath:")]
		if !ok {
			return "\r\nError: 2\r\n\r\nThe system cannot find the file specified.\r\n", 2, nil
		}
		return f.info(id), 0, nil
	case "/Add-Package", "/Remove-Package":
		f.calls = append(f.calls, call)
		if f.rc != 0 && f.rc != 3010 {
			return f.failOut, f.rc, nil
		}
		pending := map[bool]string{true: " Pending", false: ""}[f.rc == 3010]
		if args[2] == "/Remove-Package" {
			f.installed[arg("/PackageName:")] = map[bool]string{true: "Uninstall Pending", false: ""}[f.rc == 3010]
			return "", f.rc, nil
		}
		src := arg("/PackagePath:")
		ids := []string{f.cabs[src]}
		if cabs, ok := f.msu[src]; ok {
			ids = []string{idWim}
			if len(cabs) > 0 {
				ids = nil
			}
			for _, c := range cabs {
				ids = append(ids, f.cabs[c])
			}
		}
		for _, id := range ids {
			if !slices.Contains(f.order, id) {
				f.order = append(f.order, id)
			}
			f.installed[id] = "Install" + pending
			if pending == "" {
				f.installed[id] = "Installed"
			}
		}
		return "", f.rc, nil
	}
	return "", 87, fmt.Errorf("unexpected args %q", args)
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

// files makes the update files the fake knows, so the task's stat finds them.
func files(t *testing.T) string {
	dir := t.TempDir()
	for _, n := range []string{"a.cab", "lcu.msu", "wim.msu", "other.cab"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRun(t *testing.T) {
	dir := files(t)
	cab, msu, wim, other := filepath.Join(dir, "a.cab"), filepath.Join(dir, "lcu.msu"), filepath.Join(dir, "wim.msu"), filepath.Join(dir, "other.cab")
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		rc        int
		calls     string
		changed   bool
		outs      []string
	}{
		{"install a cab", map[string]string{"source": cab}, false, 0, "/Add-Package /PackagePath:" + cab + " /NoRestart", true,
			[]string{"identifier;isOutput=true]" + idA, "kb;isOutput=true]KB5034441", "rebootRequired;isOutput=true]false", "Changing: install the update"}},
		{"install an msu with a restart", map[string]string{"source": msu, "hotfixKb": "5034763"}, false, 3010, "/Add-Package /PackagePath:" + msu + " /NoRestart", true,
			[]string{"identifiers;isOutput=true]" + idSSU + "," + idLCU, "kbs;isOutput=true]KB5034584,KB5034763", "rebootRequired;isOutput=true]true", "type=warning"}},
		{"installed by name, the file is not opened", map[string]string{"source": filepath.Join(dir, "gone.cab"), "hotfixIdentifier": strings.ToLower(idOther)}, false, 0, "", false,
			[]string{"identifier;isOutput=true]" + idOther, "kb;isOutput=true]KB5011048", "Hotfix " + idOther + ": Installed"}},
		{"installed by KB", map[string]string{"source": other, "hotfixKb": "kb5011048"}, false, 0, "", false, []string{"identifier;isOutput=true]" + idOther}},
		{"installed, read from the file", map[string]string{"source": other}, false, 0, "", false, []string{"kbs;isOutput=true]KB5011048"}},
		{"superseded counts as present", map[string]string{"source": msu, "hotfixIdentifier": idOld}, false, 0, "", false, []string{"identifier;isOutput=true]" + idOld, "Superseded"}},
		{"an msu without cabs installs by the name given", map[string]string{"source": wim, "hotfixKb": "KB5040000"}, false, 0, "/Add-Package /PackagePath:" + wim + " /NoRestart", true,
			[]string{"kb;isOutput=true]KB5040000", "identifier;isOutput=true]\n"}},
		{"checkOnly installs nothing", map[string]string{"source": msu}, true, 0, "", true, []string{"Would install the update " + msu}},
		{"remove by name", map[string]string{"hotfixIdentifier": idOther, "state": "absent", "source": cab}, false, 3010, "/Remove-Package /PackageName:" + idOther + " /NoRestart", true,
			[]string{"rebootRequired;isOutput=true]true", "Changing: remove the package " + idOther}},
		{"remove by KB in the name", map[string]string{"hotfixKb": "KB5011048", "state": "absent"}, false, 0, "/Remove-Package /PackageName:" + idOther + " /NoRestart", true, nil},
		{"remove an update without its KB in its name", map[string]string{"hotfixKb": "KB5034584", "state": "absent"}, false, 0, "/Remove-Package /PackageName:" + idSSU + " /NoRestart", true,
			[]string{"kb;isOutput=true]KB5034584"}},
		{"absent by name is kept", map[string]string{"hotfixIdentifier": idA, "state": "absent"}, false, 0, "", false, []string{"identifier;isOutput=true]" + idA}},
		{"absent by KB is kept, with a hint", map[string]string{"hotfixKb": "KB1234567", "state": "absent"}, false, 0, "", false, []string{"No installed package names KB1234567"}},
		{"superseded is not removed", map[string]string{"hotfixIdentifier": idOld, "state": "absent"}, false, 0, "", false, nil},
		{"checkOnly removes nothing", map[string]string{"hotfixKb": "5011048", "state": "absent"}, true, 0, "", true, []string{"Would remove the package " + idOther}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.inputs)
			f := newFake(dir)
			f.rc = tt.rc
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, func() (hotfixSystem, error) { return f, nil }); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			for _, o := range tt.outs {
				if !strings.Contains(out.String(), o) {
					t.Errorf("output %q lacks %q", out.String(), o)
				}
			}
			if expands := len(slices.DeleteFunc(slices.Clone(f.reads), func(s string) bool { return !strings.HasPrefix(s, "expand ") })); expands != f.cleaned {
				t.Errorf("%d expands, %d cleanups", expands, f.cleaned)
			}
			if tt.checkOnly {
				return
			}
			f.calls, f.rc = nil, 0
			r = &task.Run{}
			if err := run(r, func() (hotfixSystem, error) { return f, nil }); err != nil || r.Changed || len(f.calls) > 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	dir := files(t)
	cab, msu := filepath.Join(dir, "a.cab"), filepath.Join(dir, "lcu.msu")
	for _, tt := range []struct {
		name   string
		inputs map[string]string
		fake   func(*fake)
		want   string
	}{
		{"not elevated", map[string]string{"source": cab}, func(f *fake) { f.notAdmin = true }, "needs an agent running as administrator"},
		{"not elevated, absent", map[string]string{"hotfixKb": "KB1", "state": "absent"}, func(f *fake) { f.notAdmin = true }, "needs an agent running as administrator"},
		{"file gone", map[string]string{"source": filepath.Join(dir, "gone.msu")}, nil, "the input source names " + filepath.Join(dir, "gone.msu") + ", which cannot be read"},
		{"msu that expand cannot open", map[string]string{"source": filepath.Join(dir, "other.cab") + ".msu"}, nil, "the input source names"},
		{"an msu without cabs and no name", map[string]string{"source": filepath.Join(dir, "wim.msu")}, nil, "holds no .cab package"},
		{"identifier not in the file", map[string]string{"source": msu, "hotfixIdentifier": idA}, nil, "the input hotfixIdentifier is " + idA + ", but " + msu + " holds " + idSSU + ", " + idLCU},
		{"KB not in the file", map[string]string{"source": cab, "hotfixKb": "KB1"}, nil, "the input hotfixKb is KB1, but " + cab + " holds KB5034441"},
		{"install fails", map[string]string{"source": cab}, func(f *fake) {
			f.rc = 0x800f081e
			f.failOut = "\r\nError: 0x800f081e\r\n\r\nThe specified package is not applicable to this image.\r\n\r\nThe DISM log file can be found at C:\\WINDOWS\\Logs\\DISM\\dism.log\r\n"
		}, "install the update " + cab + ": dism.exe failed with error 0x800f081e: The specified package is not applicable to this image."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "msu that expand cannot open" {
				os.WriteFile(tt.inputs["source"], []byte("x"), 0o644)
			}
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.inputs)
			f := newFake(dir)
			if tt.fake != nil {
				tt.fake(f)
			}
			err := run(&task.Run{}, func() (hotfixSystem, error) { return f, nil })
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err %v, want %q", err, tt.want)
			}
			if f.notAdmin && len(f.reads) > 0 {
				t.Errorf("read %q without rights", f.reads)
			}
			if !strings.Contains(out.String(), "rebootRequired;isOutput=true]false") && !f.notAdmin {
				t.Errorf("no rebootRequired output: %q", out.String())
			}
		})
	}
	t.Run("not on Windows", func(t *testing.T) {
		task.Out = io.Discard
		setInputs(t, map[string]string{"source": cab})
		if err := run(&task.Run{}, func() (hotfixSystem, error) { return nil, errors.New("WinHotfix runs on Windows agents only") }); err == nil {
			t.Error("no error")
		}
	})
}

func TestKbOf(t *testing.T) {
	for want, f := range map[string]map[string]string{
		"KB5034763": {"support information": "http://support.microsoft.com/?kbid=5034763", "description": "Fix for KB1"},
		"KB42":      {"description": "Fix for kb42", "package identity": "Package_for_KB7~x"},
		"KB7":       {"package identity": "Package_for_KB7~x"},
		"":          {"package identity": "Package_for_RollupFix~x"},
	} {
		if got := kbOf(f); got != want {
			t.Errorf("kbOf(%q) = %q, want %q", f, got, want)
		}
	}
}
