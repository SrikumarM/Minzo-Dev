// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	server bool
	err    error
	calls  []string
}

func (f *fake) Server() bool { f.calls = append(f.calls, "Server"); return f.server }

func (f *fake) ServerFeatures() ([]feature, error) {
	f.calls = append(f.calls, "ServerFeatures")
	return []feature{
		{Name: "Web-Server", DisplayName: "Web Server (IIS)", Installed: true, InstallState: "Installed", FeatureType: "Role", SubFeatures: []string{"Web-WebServer"}},
		{Name: "Web-WebServer", Installed: true, InstallState: "Installed", FeatureType: "Role Service", Depth: 2, Parent: "Web-Server"},
		{Name: "Telnet-Client", InstallState: "Available", FeatureType: "Feature"},
	}, f.err
}

func (f *fake) OptionalFeatures() ([]optional, error) {
	f.calls = append(f.calls, "OptionalFeatures")
	return []optional{{"TelnetClient", "Telnet Client", 2}, {"Microsoft-Hyper-V", "Hyper-V", 1}, {"SMB1Protocol", "SMB 1.0", 3}, {"Odd", "", 4}}, f.err
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

func runWith(t *testing.T, f *fake, inputs map[string]string) (map[string]string, string, []feature, error) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	for k, v := range inputs {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
	var out bytes.Buffer
	old := task.Out
	task.Out = &out
	defer func() { task.Out = old }()
	err := run(f)
	outs := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = unescape.Replace(v)
		}
	}
	var res struct {
		Features []feature `json:"features"`
	}
	if p := outs["resultFile"]; p != "" {
		b, rerr := os.ReadFile(p)
		if rerr != nil || json.Unmarshal(b, &res) != nil {
			t.Fatalf("result file %s: %v", p, rerr)
		}
	}
	return outs, out.String(), res.Features, err
}

func names(fs []feature) string {
	var n []string
	for _, f := range fs {
		n = append(n, f.Name)
	}
	return strings.Join(n, ",")
}

func TestServer(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"", "Web-Server,Web-WebServer,Telnet-Client"},
		{"*", "Web-Server,Web-WebServer,Telnet-Client"},
		{"web-*", "Web-Server,Web-WebServer"},
		{"Web-Server", "Web-Server"},
		{"WEB-SERVER", "Web-Server"},
		{"Web", ""},
		{"Telnet-Clien?", "Telnet-Client"},
		{"[W]eb-Server", ""},
		{"Web-Server;echo INJECTED", ""},
	} {
		f := &fake{server: true}
		outs, log, fs, err := runWith(t, f, map[string]string{"name": tc.name})
		if err != nil || names(fs) != tc.want {
			t.Errorf("%q: %q, %v", tc.name, names(fs), err)
		}
		if outs["exists"] != map[bool]string{true: "true", false: "false"}[tc.want != ""] || outs["json"] == "" || strings.Contains(log, "optional features") {
			t.Errorf("%q: outputs %v log %q", tc.name, outs, log)
		}
		if strings.Contains(strings.Join(f.calls, ","), "Optional") {
			t.Errorf("a server read the client's features: %q", f.calls)
		}
	}
	_, _, fs, _ := runWith(t, &fake{server: true}, map[string]string{"name": "Web-WebServer"})
	if fs[0].Parent != "Web-Server" || fs[0].Depth != 2 || fs[0].FeatureType != "Role Service" {
		t.Fatalf("%+v", fs[0])
	}
}

func TestClient(t *testing.T) {
	outs, log, fs, err := runWith(t, &fake{}, nil)
	if err != nil || names(fs) != "Microsoft-Hyper-V,Odd,SMB1Protocol,TelnetClient" || outs["count"] != "4" {
		t.Fatalf("%q %v %v", names(fs), outs, err)
	}
	if !strings.Contains(log, "not Windows Server") {
		t.Fatalf("log %q", log)
	}
	want := map[string]string{"Microsoft-Hyper-V": "Installed true", "Odd": "Unknown false", "SMB1Protocol": "Removed false", "TelnetClient": "Available false"}
	for _, f := range fs {
		if got := f.InstallState + " " + map[bool]string{true: "true", false: "false"}[f.Installed]; got != want[f.Name] || f.FeatureType != "Optional Feature" || f.SubFeatures == nil {
			t.Errorf("%s: %q %+v", f.Name, got, f)
		}
	}
	_, _, fs, _ = runWith(t, &fake{}, map[string]string{"name": "telnet*"})
	if names(fs) != "TelnetClient" || fs[0].DisplayName != "Telnet Client" {
		t.Fatalf("%+v", fs)
	}
}

func TestReadError(t *testing.T) {
	for _, server := range []bool{true, false} {
		outs, _, _, err := runWith(t, &fake{server: server, err: errors.New("the PowerShell module ServerManager is not installed on this agent; install it first")}, nil)
		if err == nil || !strings.Contains(err.Error(), "read the") || len(outs) != 0 {
			t.Errorf("server %v: %v %v", server, err, outs)
		}
	}
}
