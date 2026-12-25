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
	"minzo.dev/plugins/windows/internal/dism"
)

// fake is dism.exe on a machine with a few capabilities. Add and remove change its state and are recorded.
type fake struct {
	notAdmin bool
	order    []string
	states   map[string]string
	rc       int
	failOut  string
	calls    []string
	reads    []string
}

func newFake() *fake {
	return &fake{order: []string{"OpenSSH.Client~~~~0.0.1.0", "OpenSSH.Server~~~~0.0.1.0", "Language.Basic~~~en-US~0.0.1.0",
		"Language.Basic~~~de-DE~0.0.1.0", "Rsat.Dns.Tools~~~~0.0.1.0", "Rsat.DHCP.Tools~~~~0.0.1.0", "XPS.Viewer~~~~0.0.1.0", "Media.Old~~~~0.0.1.0"},
		states: map[string]string{"OpenSSH.Client~~~~0.0.1.0": "Installed", "OpenSSH.Server~~~~0.0.1.0": "Not Present",
			"Language.Basic~~~en-US~0.0.1.0": "Installed", "Language.Basic~~~de-DE~0.0.1.0": "Not Present",
			"Rsat.Dns.Tools~~~~0.0.1.0": "Install Pending", "Rsat.DHCP.Tools~~~~0.0.1.0": "Not Present", "XPS.Viewer~~~~0.0.1.0": "Uninstall Pending", "Media.Old~~~~0.0.1.0": "Superseded"}}
}

func (f *fake) Elevated() bool { return !f.notAdmin }

func (f *fake) Dism(args ...string) (string, int, error) {
	if len(args) < 3 || args[0] != "/Online" || args[1] != "/English" {
		return "", 87, fmt.Errorf("unexpected args %q", args)
	}
	i := slices.IndexFunc(args, func(a string) bool {
		return strings.HasSuffix(a, "-Capabilities") || strings.HasSuffix(a, "-Capability")
	})
	if i < 0 {
		return "", 87, fmt.Errorf("unexpected args %q", args)
	}
	switch args[i] {
	case "/Get-Capabilities":
		f.reads = append(f.reads, strings.Join(args[2:], " "))
		var b strings.Builder
		b.WriteString("\r\nDeployment Image Servicing and Management tool\r\nVersion: 10.0.19041.3636\r\n\r\nImage Version: 10.0.19045.3803\r\n\r\nCapability listing:\r\n\r\n" +
			"---------------------------------------------------- | -----------\r\nCapability Identity                                  | State\r\n" +
			"---------------------------------------------------- | -----------\r\n")
		for _, n := range f.order {
			fmt.Fprintf(&b, "%-52s | %s\r\n", n, f.states[n])
		}
		b.WriteString("\r\nThe operation completed successfully.\r\n")
		return b.String(), 0, nil
	case "/Add-Capability", "/Remove-Capability":
		f.calls = append(f.calls, strings.Join(args[2:], " "))
		if f.rc != 0 && f.rc != 3010 {
			return f.failOut, f.rc, nil
		}
		name := strings.TrimPrefix(args[i+1], "/CapabilityName:")
		f.states[name] = map[bool]string{true: "Installed", false: "Not Present"}[args[i] == "/Add-Capability"]
		return "The operation completed successfully.\r\n", f.rc, nil
	}
	return "", 87, fmt.Errorf("unexpected args %q", args)
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		rc        int
		calls     string
		changed   bool
		caps      string
		reboot    string
		log       string
	}{
		{"add by short name", map[string]string{"name": "openssh.server"}, false, 0,
			"/Add-Capability /CapabilityName:OpenSSH.Server~~~~0.0.1.0 /NoRestart", true, "OpenSSH.Server~~~~0.0.1.0", "false", "Changing: add the capability OpenSSH.Server~~~~0.0.1.0"},
		{"installed is kept, full name", map[string]string{"name": "OpenSSH.Client~~~~0.0.1.0"}, false, 0, "", false, "", "false", "Capability OpenSSH.Client~~~~0.0.1.0: Installed"},
		{"wildcard adds only the missing ones", map[string]string{"name": "OpenSSH.*"}, false, 3010,
			"/Add-Capability /CapabilityName:OpenSSH.Server~~~~0.0.1.0 /NoRestart", true, "OpenSSH.Server~~~~0.0.1.0", "true", "type=warning"},
		{"sources, no Windows Update, log options", map[string]string{"name": "Language.Basic~~~de-DE~0.0.1.0", "source": "D:\\fod\nE:\\fod2",
			"disableWindowsUpdate": "true", "logLevel": "3", "logPath": logPath},
			false, 0, "/LogPath:" + logPath + " /LogLevel:4 /Add-Capability /CapabilityName:Language.Basic~~~de-DE~0.0.1.0 /Source:D:\\fod /Source:E:\\fod2 /LimitAccess /NoRestart",
			true, "Language.Basic~~~de-DE~0.0.1.0", "false", ""},
		{"remove", map[string]string{"name": "OpenSSH.Client", "state": "absent", "source": "D:\\x", "disableWindowsUpdate": "true"}, false, 0,
			"/Remove-Capability /CapabilityName:OpenSSH.Client~~~~0.0.1.0 /NoRestart", true, "OpenSSH.Client~~~~0.0.1.0", "false", "Changing: remove"},
		{"absent is kept", map[string]string{"name": "OpenSSH.Server", "state": "absent"}, false, 0, "", false, "", "false", ""},
		{"install pending counts as installed", map[string]string{"name": "Rsat.Dns.Tools"}, false, 0, "", false, "", "true", "Install Pending"},
		{"superseded is not added again", map[string]string{"name": "Media.Old"}, false, 0, "", false, "", "false", "Capability Media.Old~~~~0.0.1.0: Superseded"},
		{"superseded is not removed", map[string]string{"name": "Media.Old", "state": "absent"}, false, 0, "", false, "", "false", ""},
		{"uninstall pending counts as absent", map[string]string{"name": "XPS.Viewer", "state": "absent"}, false, 0, "", false, "", "true", ""},
		{"several names and a wildcard, each once", map[string]string{"name": "Rsat.*\nrsat.dhcp.tools, OpenSSH.Client"}, false, 0,
			"/Add-Capability /CapabilityName:Rsat.DHCP.Tools~~~~0.0.1.0 /NoRestart", true, "Rsat.DHCP.Tools~~~~0.0.1.0", "true", ""},
		{"? wildcard", map[string]string{"name": "Language.Basic~~~??-??~0.0.1.0", "state": "absent"}, false, 0,
			"/Remove-Capability /CapabilityName:Language.Basic~~~en-US~0.0.1.0 /NoRestart", true, "Language.Basic~~~en-US~0.0.1.0", "false", ""},
		{"checkOnly changes nothing", map[string]string{"name": "OpenSSH.Server"}, true, 0, "", true, "OpenSSH.Server~~~~0.0.1.0", "false", "Would add the capability OpenSSH.Server~~~~0.0.1.0"},
		{"checkOnly absent", map[string]string{"name": "OpenSSH.*", "state": "absent"}, true, 0, "", true, "OpenSSH.Client~~~~0.0.1.0", "false", "Would remove"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.inputs)
			f := newFake()
			f.rc = tt.rc
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, func() (dism.System, error) { return f, nil }); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
			o := out.String()
			if !strings.Contains(o, "capabilities;isOutput=true]"+tt.caps+"\n") || !strings.Contains(o, "rebootRequired;isOutput=true]"+tt.reboot) || !strings.Contains(o, tt.log) {
				t.Errorf("output %q lacks capabilities %q, rebootRequired %s or %q", o, tt.caps, tt.reboot, tt.log)
			}
			if tt.checkOnly {
				return
			}
			f.calls, f.rc = nil, 0
			r = &task.Run{}
			if err := run(r, func() (dism.System, error) { return f, nil }); err != nil || r.Changed || len(f.calls) > 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

// logPath is an absolute path on the OS the tests run on, as check.Path wants; nothing writes it.
var logPath = filepath.Join(os.TempDir(), "mzcap.log")

func TestReadOptions(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"name": "OpenSSH.Client", "disableWindowsUpdate": "true", "logLevel": "0"})
	f := newFake()
	if err := run(&task.Run{}, func() (dism.System, error) { return f, nil }); err != nil {
		t.Fatal(err)
	}
	if want := "/LogLevel:1 /Get-Capabilities /Format:Table /LimitAccess"; len(f.reads) != 1 || f.reads[0] != want {
		t.Errorf("reads %q, want %q", f.reads, want)
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	t.Run("not elevated, also checkOnly", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "OpenSSH.Server"})
		for _, checkOnly := range []bool{false, true} {
			f := newFake()
			f.notAdmin = true
			err := run(&task.Run{CheckOnly: checkOnly}, func() (dism.System, error) { return f, nil })
			if err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || len(f.reads) > 0 {
				t.Errorf("checkOnly %v: err %v reads %q", checkOnly, err, f.reads)
			}
		}
	})
	t.Run("not on Windows", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "OpenSSH.Server"})
		if err := run(&task.Run{}, func() (dism.System, error) { return nil, errors.New("WinCapability runs on Windows agents only") }); err == nil {
			t.Error("no error")
		}
	})
	t.Run("dism fails", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "OpenSSH.Server"})
		f := newFake()
		f.rc = 0x800f0954
		f.failOut = "\r\nError: 0x800f0954\r\n\r\nDISM failed. No operation was performed.\r\nFor more information, review the log file.\r\n\r\nThe DISM log file can be found at C:\\WINDOWS\\Logs\\DISM\\dism.log\r\n"
		var out bytes.Buffer
		task.Out = &out
		r := &task.Run{}
		err := run(r, func() (dism.System, error) { return f, nil })
		task.Out = io.Discard
		want := "add the capability OpenSSH.Server~~~~0.0.1.0: dism.exe failed with error 0x800f0954: DISM failed. No operation was performed."
		if err == nil || !strings.Contains(err.Error(), want) || !r.Changed || !strings.Contains(out.String(), "rebootRequired;isOutput=true]false") {
			t.Errorf("err %v changed %v output %q, want %q", err, r.Changed, out.String(), want)
		}
	})
	t.Run("an empty listing", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "OpenSSH.Server"})
		f := newFake()
		f.order = nil
		if err := run(&task.Run{}, func() (dism.System, error) { return f, nil }); err == nil || !strings.Contains(err.Error(), "listed none") {
			t.Errorf("err %v", err)
		}
	})
}

// TestCapabilitiesOutputCapped: *.* on a machine with a thousand capabilities must not set an output near
// the agent's limits; checkOnly sets it too.
func TestCapabilitiesOutputCapped(t *testing.T) {
	setInputs(t, map[string]string{"name": "*.*"})
	f := newFake()
	for i := range 1000 {
		n := fmt.Sprintf("Language.Speech~~~x%03d-XX~0.0.1.0", i)
		f.order, f.states[n] = append(f.order, n), "Not Present"
	}
	var out bytes.Buffer
	task.Out = &out
	if err := run(&task.Run{CheckOnly: true}, func() (dism.System, error) { return f, nil }); err != nil {
		t.Fatal(err)
	}
	var got string
	for _, l := range strings.Split(out.String(), "\n") {
		if v, ok := strings.CutPrefix(l, "##mz[task.setvariable variable=capabilities;isOutput=true]"); ok {
			got = v
		}
	}
	if len(got) > maxListOutput || !strings.HasPrefix(got, "OpenSSH.Server~~~~0.0.1.0,") || strings.HasSuffix(got, ",") || !strings.Contains(out.String(), "holds only the first") {
		t.Errorf("capabilities output of %d bytes: %.80q...", len(got), got)
	}
}

func TestMatch(t *testing.T) {
	all := [][2]string{{"OpenSSH.Client~~~~0.0.1.0", ""}, {"OpenSSH.Server~~~~0.0.1.0", ""}, {"Language.Basic~~~en-US~0.0.1.0", ""}}
	for pattern, want := range map[string]int{"openssh.client": 1, "OpenSSH.*": 2, "OpenSSH.Client~~~~0.0.1.0": 1, "OpenSSH.Client~~~~0.0.2.0": 0,
		"Language.Basic": 1, "Language.Basic~~~*": 1, "*.Server": 1, "OpenSSH": 0, "OpenSSH.Clien?": 1, "Open*~~~~0.0.1.0": 2} {
		if got := match(pattern, all); len(got) != want {
			t.Errorf("match(%q) = %q, want %d", pattern, got, want)
		}
	}
}
