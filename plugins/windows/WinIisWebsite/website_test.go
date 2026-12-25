// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/iis"
)

const hashA = "0123456789ABCDEF0123456789ABCDEF01234567"
const hashB = "89abcdef0123456789abcdef0123456789abcdef"

// fake is IIS with at most one site of interest, other sites' ids and a set of pools.
type fake struct {
	s        site
	pools    map[string]bool
	ids      map[int64]string
	roleErr  error
	noFolder bool // the physicalPath folder is missing
	reads    int
	calls    []string
}

func (f *fake) Role() error { return f.roleErr }
func (f *fake) Read(_, pool, path string, id int64) (*site, error) {
	f.reads++
	s := f.s
	s.PoolExists = f.pools[strings.ToLower(pool)]
	s.IDOwner = f.ids[id]
	s.FolderExists = path != "" && !f.noFolder
	return &s, nil
}
func (f *fake) Apply(op string, args map[string]any) error {
	c := op
	for _, k := range []string{"property", "value", "physicalPath", "applicationPool", "id", "preload", "autoStart"} {
		if v, ok := args[k]; ok {
			c += fmt.Sprintf(" %s=%v", k, v)
		}
	}
	for _, k := range []string{"bindings", "remove", "add"} {
		if v, ok := args[k].([]binding); ok {
			c += " " + k + "=[" + describeBindings(v) + "]"
		}
	}
	f.calls = append(f.calls, c)
	return nil
}

var inputNames = []string{"name", "siteId", "state", "physicalPath", "applicationPool", "bindings", "preloadEnabled"}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+task.EnvName(n), in[n])
	}
}

func existing() *fake {
	return &fake{s: site{Exists: true, ID: 5, State: "Started", PhysicalPath: `%SystemDrive%\inetpub\mzsite`, ExpandedPath: `C:\inetpub\mzsite`,
		ApplicationPool: "MzPool", Bindings: []binding{
			{Protocol: "http", Info: "*:8080:"},
			{Protocol: "https", Info: "*:8443:mz.example.com", SslFlags: 1, CertificateHash: hashA, CertificateStoreName: "My"},
		}}, pools: map[string]bool{"mzpool": true, "mzpool2": true}, ids: map[int64]string{1: "Default Web Site"}}
}

func TestRun(t *testing.T) {
	t.Setenv("SystemDrive", "C:")
	cases := []struct {
		name  string
		f     *fake
		in    map[string]string
		calls []string
		err   string
	}{
		{"create with defaults", &fake{}, map[string]string{"physicalPath": `C:\inetpub\mzsite`},
			[]string{"create physicalPath=C:\\inetpub\\mzsite applicationPool= id=0 preload= autoStart=true bindings=[http *:80:]", "start"}, ""},
		{"create with all", &fake{pools: map[string]bool{"mzpool": true}}, map[string]string{"physicalPath": `C:\inetpub\mzsite`, "applicationPool": "MzPool", "siteId": "7",
			"preloadEnabled": "true", "state": "stopped", "bindings": "add:\n  - {port: 8080}\n  - {protocol: https, hostname: mz.example.com, certificateHash: " + hashB + ", use_sni: true}"},
			[]string{"create physicalPath=C:\\inetpub\\mzsite applicationPool=MzPool id=7 preload=true autoStart=false bindings=[http *:8080:, https *:443:mz.example.com certificate " + strings.ToUpper(hashB) + " SNI]", "stop"}, ""},
		{"create with only a remove keeps port 80", &fake{}, map[string]string{"physicalPath": `C:\x`, "bindings": "remove: [{port: 81}]"},
			[]string{"create physicalPath=C:\\x applicationPool= id=0 preload= autoStart=true bindings=[http *:80:]", "start"}, ""},
		{"create needs a path", &fake{}, map[string]string{}, nil, "the input physicalPath is needed"},
		{"create with a missing pool", &fake{}, map[string]string{"physicalPath": `C:\x`, "applicationPool": "NoPool"}, nil, "the input applicationPool is NoPool, which does not exist"},
		{"id taken", existing(), map[string]string{"siteId": "1"}, nil, "the site Default Web Site has already"},
		{"create in a missing folder", &fake{noFolder: true}, map[string]string{"physicalPath": `C:\nope`}, nil, "a folder that does not exist"},
		{"move to a missing folder", &fake{s: existing().s, noFolder: true}, map[string]string{"physicalPath": `D:\nope`}, nil, "a folder that does not exist"},
		{"set no binding on a started site", existing(), map[string]string{"bindings": "set: []"}, nil, "with no binding"},
		{"remove every binding", existing(), map[string]string{"bindings": "remove: [{port: 8080}, {port: 8443, hostname: mz.example.com}]"}, nil, "with no binding"},
		{"create with no binding", &fake{}, map[string]string{"physicalPath": `C:\x`, "bindings": "set: []"}, nil, "with no binding"},
		{"set no binding on a stopped site", existing(), map[string]string{"bindings": "set: []", "state": "stopped"},
			[]string{"bindings remove=[http *:8080:, https *:8443:mz.example.com certificate " + hashA + " SNI] add=[]", "stop"}, ""},
		{"in place", existing(), map[string]string{"physicalPath": `C:\inetpub\mzsite\`, "applicationPool": "mzpool", "siteId": "5",
			"bindings": "add: [{port: 8080, ip: '*'}, {protocol: https, port: 8443, hostname: MZ.example.com, useSni: true}]"}, nil, ""},
		{"in place by the stored path", existing(), map[string]string{"physicalPath": `%SystemDrive%\inetpub\mzsite`}, nil, ""},
		{"in place set", existing(), map[string]string{"bindings": "set:\n- port: 8080\n- protocol: https\n  port: 8443\n  hostname: mz.example.com\n  certificateHash: " + strings.ToLower(hashA) + "\n  useSni: true"}, nil, ""},
		{"change settings", existing(), map[string]string{"physicalPath": `D:\sites\mz`, "applicationPool": "MzPool2", "siteId": "9", "preloadEnabled": "true"},
			[]string{"set property=id value=9", "set property=physicalPath value=D:\\sites\\mz", "set property=applicationPool value=MzPool2", "set property=preloadEnabled value=true"}, ""},
		{"add a binding", existing(), map[string]string{"bindings": "add: [{ip: 10.0.0.5, port: 80, hostname: www.example.com}]"},
			[]string{"bindings remove=[] add=[http 10.0.0.5:80:www.example.com]"}, ""},
		{"add an IPv6 binding", existing(), map[string]string{"bindings": "add: [{ip: '::1', port: 80}]"},
			[]string{"bindings remove=[] add=[http [::1]:80:]"}, ""},
		{"remove a binding", existing(), map[string]string{"bindings": "remove: [{port: 8080}]"},
			[]string{"bindings remove=[http *:8080:] add=[]"}, ""},
		{"remove a missing binding", existing(), map[string]string{"bindings": "remove: [{port: 9999}]"}, nil, ""},
		{"new certificate", existing(), map[string]string{"bindings": "add: [{protocol: https, port: 8443, hostname: mz.example.com, certificateHash: " + hashB + ", useSni: true}]"},
			[]string{"bindings remove=[https *:8443:mz.example.com certificate " + hashA + " SNI] add=[https *:8443:mz.example.com certificate " + strings.ToUpper(hashB) + " SNI]"}, ""},
		{"drop SNI keeps the certificate", existing(), map[string]string{"bindings": "add: [{protocol: https, port: 8443, hostname: mz.example.com}]"},
			[]string{"bindings remove=[https *:8443:mz.example.com certificate " + hashA + " SNI] add=[https *:8443:mz.example.com certificate " + hashA + "]"}, ""},
		{"set replaces all", existing(), map[string]string{"bindings": "set: [{port: 80}]"},
			[]string{"bindings remove=[http *:8080:, https *:8443:mz.example.com certificate " + hashA + " SNI] add=[http *:80:]"}, ""},
		{"stop", existing(), map[string]string{"state": "stopped"}, []string{"stop"}, ""},
		{"start a stopped site", &fake{s: site{Exists: true, ID: 5, State: "Stopped"}}, map[string]string{}, []string{"start"}, ""},
		{"restart always", existing(), map[string]string{"state": "restarted"}, []string{"restart"}, ""},
		{"remove", existing(), map[string]string{"state": "absent"}, []string{"remove"}, ""},
		{"remove a missing site", &fake{}, map[string]string{"state": "absent"}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.in["name"] = "MinzoTestSite"
			setInputs(t, c.in)
			for _, checkOnly := range []bool{false, true} {
				var b bytes.Buffer
				task.Out = &b
				f := *c.f
				f.calls = nil
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, &f)
				if c.err != "" {
					if err == nil || !strings.Contains(err.Error(), c.err) || len(f.calls) > 0 {
						t.Fatalf("err %v, calls %q; want %q and no call", err, f.calls, c.err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("checkOnly %v: %v", checkOnly, err)
				}
				want := c.calls
				if checkOnly {
					want = nil
					if n := strings.Count(b.String(), "Would "); n != len(c.calls) {
						t.Errorf("checkOnly logged %d Would lines, want %d:\n%s", n, len(c.calls), b.String())
					}
				}
				if fmt.Sprint(f.calls) != fmt.Sprint(want) {
					t.Errorf("checkOnly %v:\ncalls %q\nwant  %q", checkOnly, f.calls, want)
				}
				if r.Changed != (len(c.calls) > 0) {
					t.Errorf("checkOnly %v: changed %v", checkOnly, r.Changed)
				}
			}
		})
	}
}

// TestSecondRun: after a create, the site as IIS then reports it gives no change.
func TestSecondRun(t *testing.T) {
	in := map[string]string{"name": "MinzoTestSite", "physicalPath": `C:\inetpub\mzsite`, "applicationPool": "MzPool",
		"bindings": "add: [{port: 8080}, {protocol: https, port: 8443, hostname: mz.example.com, certificateHash: " + hashA + ", useSni: true}]"}
	setInputs(t, in)
	task.Out = io.Discard
	f := &fake{pools: map[string]bool{"mzpool": true}}
	r := &task.Run{}
	if err := run(r, f); err != nil || !r.Changed {
		t.Fatalf("first run: %v %v", err, r.Changed)
	}
	f = existing()
	f.s.PhysicalPath = `C:\inetpub\mzsite`
	r = &task.Run{}
	if err := run(r, f); err != nil || r.Changed {
		t.Fatalf("second run: %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
}

func TestOutputs(t *testing.T) {
	setInputs(t, map[string]string{"name": "MinzoTestSite", "state": "stopped"})
	var b bytes.Buffer
	task.Out = &b
	if err := run(&task.Run{CheckOnly: true}, existing()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"siteId;isOutput=true]5\n", "state;isOutput=true]stopped\n", "applicationPool;isOutput=true]MzPool\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, b.String())
		}
	}
}

func TestKey(t *testing.T) {
	for in, want := range map[string]string{"*:80:": "*:80:", ":80:": "*:80:", "0:80:x": "0:80:x", "[::1]:443:Mz.Example.com": "[::1]:443:mz.example.com",
		"[0:0:0:0:0:0:0:1]:443:": "[::1]:443:", "10.0.0.5:80:": "10.0.0.5:80:", "808:*": "808:*", "x": "x"} {
		if got := key(in); got != want {
			t.Errorf("key(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckPath(t *testing.T) {
	for _, ok := range []string{`C:\inetpub\mz`, `c:/inetpub/mz`, `%SystemDrive%\inetpub\wwwroot`, `\\server\share\mz`, `D:\a b\c`} {
		if err := checkPath("physicalPath", ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}

func TestFailures(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"name": "MinzoTestSite"})
	f := existing()
	f.roleErr = errors.New(iis.NotInstalled)
	if err := run(&task.Run{CheckOnly: true}, f); err == nil || !strings.Contains(err.Error(), "IIS is not installed") || f.reads > 0 {
		t.Errorf("no IIS: %v, reads %d", err, f.reads)
	}
}

// TestScriptCoversOps: every op and setting a plan can name has a branch in the apply script.
func TestScriptCoversOps(t *testing.T) {
	for _, op := range []string{"create", "set", "bindings", "start", "stop", "restart", "remove"} {
		if !strings.Contains(applyScript, "\n  '"+op+"' {") {
			t.Errorf("the apply script has no branch for %s", op)
		}
	}
	for _, p := range []string{"id", "physicalPath", "applicationPool", "preloadEnabled"} {
		if !strings.Contains(applyScript, "\n      '"+p+"' {") {
			t.Errorf("the apply script has no branch for the setting %s", p)
		}
	}
	bad := regexp.MustCompile(`\$env:|Invoke-Expression|iex |IIS:\\`)
	for _, s := range []string{readScript, applyScript} {
		if bad.MatchString(s) {
			t.Errorf("a script reads the environment, runs text as code or uses a provider path")
		}
	}
}
