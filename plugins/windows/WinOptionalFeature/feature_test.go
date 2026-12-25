// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/dism"
)

// fake is dism.exe on a machine with a few features. Enable and disable change its state and are recorded.
type fake struct {
	notAdmin bool
	order    []string
	states   map[string]string
	rc       int    // exit code of a change
	failOut  string // output of a change when rc is an error
	calls    []string
	reads    int
}

func newFake() *fake {
	return &fake{order: []string{"TelnetClient", "Microsoft-Windows-Subsystem-Linux", "NetFx3", "SMB1Protocol", "TFTP"},
		states: map[string]string{"TelnetClient": "Disabled", "Microsoft-Windows-Subsystem-Linux": "Enabled",
			"NetFx3": "Disabled with Payload Removed", "SMB1Protocol": "Disable Pending", "TFTP": "Enable Pending"}}
}

func (f *fake) Elevated() bool { return !f.notAdmin }

func (f *fake) Dism(args ...string) (string, int, error) {
	if len(args) < 3 || args[0] != "/Online" || args[1] != "/English" {
		return "", 87, fmt.Errorf("unexpected args %q", args)
	}
	switch args[2] {
	case "/Get-Features":
		f.reads++
		var b strings.Builder
		b.WriteString("\r\nDeployment Image Servicing and Management tool\r\nVersion: 10.0.19041.3636\r\n\r\nImage Version: 10.0.19045.3803\r\n\r\n" +
			"Features listing for package : Microsoft-Windows-Foundation-Package~31bf3856ad364e35~amd64~~10.0.19041.1\r\n\r\n" +
			"------------------------------------------- | --------\r\nFeature Name                                | State\r\n" +
			"------------------------------------------- | --------\r\n")
		for _, n := range f.order {
			fmt.Fprintf(&b, "%-43s | %s\r\n", n, f.states[n])
		}
		b.WriteString("\r\nThe operation completed successfully.\r\n")
		return b.String(), 0, nil
	case "/Enable-Feature", "/Disable-Feature":
		f.calls = append(f.calls, strings.Join(args[2:], " "))
		if f.rc != 0 && f.rc != 3010 {
			return f.failOut, f.rc, nil
		}
		name := strings.TrimPrefix(args[3], "/FeatureName:")
		if _, ok := f.states[name]; !ok {
			return "\r\nError: 0x800f080c\r\n\r\nFeature name " + name + " is unknown.\r\n", 0x800f080c, nil
		}
		if args[2] == "/Enable-Feature" {
			f.states[name] = "Enabled"
		} else {
			f.states[name] = "Disabled"
		}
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
		reboot    string
		log       string
	}{
		{"enable a disabled feature", map[string]string{"name": "telnetclient"}, false, 0, "/Enable-Feature /FeatureName:TelnetClient /NoRestart", true, "false", "Changing: enable the optional feature TelnetClient"},
		{"enabled is kept", map[string]string{"name": "Microsoft-Windows-Subsystem-Linux", "state": "present"}, false, 0, "", false, "false", "Feature Microsoft-Windows-Subsystem-Linux: Enabled"},
		{"only the disabled ones, once each", map[string]string{"name": "TelnetClient\nMicrosoft-Windows-Subsystem-Linux, TELNETCLIENT"}, false, 0, "/Enable-Feature /FeatureName:TelnetClient /NoRestart", true, "false", ""},
		{"parent and source", map[string]string{"name": "NetFx3", "includeParent": "true", "source": `D:\sources\sxs`}, false, 3010, `/Enable-Feature /FeatureName:NetFx3 /All /Source:D:\sources\sxs /NoRestart`, true, "true", "type=warning"},
		{"disable", map[string]string{"name": "Microsoft-Windows-Subsystem-Linux", "state": "absent", "includeParent": "true", "source": `D:\x`}, false, 3010, "/Disable-Feature /FeatureName:Microsoft-Windows-Subsystem-Linux /NoRestart", true, "true", "Changing: disable"},
		{"disabled is kept", map[string]string{"name": "TelnetClient,NetFx3", "state": "absent"}, false, 0, "", false, "false", ""},
		{"enable pending counts as enabled", map[string]string{"name": "TFTP"}, false, 0, "", false, "true", "Feature TFTP: Enable Pending"},
		{"disable pending counts as disabled", map[string]string{"name": "SMB1Protocol", "state": "absent"}, false, 0, "", false, "true", ""},
		{"enable pending is disabled when absent", map[string]string{"name": "TFTP", "state": "absent"}, false, 0, "/Disable-Feature /FeatureName:TFTP /NoRestart", true, "true", ""},
		{"checkOnly changes nothing", map[string]string{"name": "TelnetClient"}, true, 0, "", true, "false", "Would enable the optional feature TelnetClient"},
		{"checkOnly absent", map[string]string{"name": "Microsoft-Windows-Subsystem-Linux", "state": "absent"}, true, 0, "", true, "false", "Would disable"},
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
			if !strings.Contains(out.String(), "rebootRequired;isOutput=true]"+tt.reboot) || !strings.Contains(out.String(), tt.log) {
				t.Errorf("output %q lacks rebootRequired %s or %q", out.String(), tt.reboot, tt.log)
			}
			if tt.checkOnly {
				return
			}
			// The second run finds everything done.
			f.calls, f.rc = nil, 0
			r = &task.Run{}
			if err := run(r, func() (dism.System, error) { return f, nil }); err != nil || r.Changed || len(f.calls) > 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, f.calls)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	t.Run("not elevated, also checkOnly", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "TelnetClient"})
		for _, checkOnly := range []bool{false, true} {
			f := newFake()
			f.notAdmin = true
			err := run(&task.Run{CheckOnly: checkOnly}, func() (dism.System, error) { return f, nil })
			if err == nil || !strings.Contains(err.Error(), "needs an agent running as administrator") || f.reads > 0 {
				t.Errorf("checkOnly %v: err %v reads %d", checkOnly, err, f.reads)
			}
		}
	})
	t.Run("not on Windows", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "TelnetClient"})
		if err := run(&task.Run{}, func() (dism.System, error) { return nil, errors.New("WinOptionalFeature runs on Windows agents only") }); err == nil {
			t.Error("no error")
		}
	})
	t.Run("dism fails", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "NetFx3"})
		f := newFake()
		f.rc = 0x800f081f
		f.failOut = "\r\nError: 0x800f081f\r\n\r\nThe source files could not be found.\r\nUse the \"Source\" option to specify the location of the files that are required to restore the feature.\r\n\r\nThe DISM log file can be found at C:\\WINDOWS\\Logs\\DISM\\dism.log\r\n"
		var out bytes.Buffer
		task.Out = &out
		r := &task.Run{}
		err := run(r, func() (dism.System, error) { return f, nil })
		task.Out = io.Discard
		want := `enable the optional feature NetFx3: dism.exe failed with error 0x800f081f: The source files could not be found. Use the "Source" option`
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "log file") || !r.Changed {
			t.Errorf("err %v changed %v, want %q", err, r.Changed, want)
		}
		if !strings.Contains(out.String(), "rebootRequired;isOutput=true]false") {
			t.Errorf("no rebootRequired output on failure: %q", out.String())
		}
	})
	t.Run("dism cannot start", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "TelnetClient"})
		err := run(&task.Run{}, func() (dism.System, error) { return startFails{}, nil })
		if err == nil || !strings.Contains(err.Error(), "read the optional features: run dism.exe: not found") {
			t.Errorf("err %v", err)
		}
	})
	t.Run("an empty listing", func(t *testing.T) {
		setInputs(t, map[string]string{"name": "TelnetClient"})
		err := run(&task.Run{}, func() (dism.System, error) { return emptyList{}, nil })
		if err == nil || !strings.Contains(err.Error(), "listed none") {
			t.Errorf("err %v", err)
		}
	})
}

type startFails struct{}

func (startFails) Elevated() bool                      { return true }
func (startFails) Dism(...string) (string, int, error) { return "", -1, errors.New("not found") }

type emptyList struct{}

func (emptyList) Elevated() bool { return true }
func (emptyList) Dism(...string) (string, int, error) {
	return "The operation completed successfully.\r\n", 0, nil
}
