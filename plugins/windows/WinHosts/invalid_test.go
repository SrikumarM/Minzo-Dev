// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: every case must fail with an error naming the bad input, write no file in the temp
// folder (the work folder too) and set no attribute, with checkOnly false and true. The inputs go through
// a getter, not the environment, so a NUL byte can be tried as well.
func TestInvalidInputs(t *testing.T) {
	task.Out = io.Discard
	tmp := t.TempDir()
	t.Chdir(tmp)
	sep := string(os.PathSeparator)
	in := func(name string) string { return tmp + sep + name }
	hosts := in("hosts")
	os.WriteFile(hosts, []byte(stock+"10.0.0.1 mz-a\r\n"), 0o644)
	os.WriteFile(in("utf16"), []byte{0xFF, 0xFE, '1', 0, '\r', 0, '\n', 0}, 0o644)
	os.Mkdir(in("sub"), 0o755)
	ok := func(kv ...string) map[string]string {
		m := map[string]string{"hostname": "mz-a", "ip": "10.0.0.2", "file": hosts}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	type tc struct {
		name string
		in   map[string]string
		def  string
		want string
	}
	cases := []tc{
		{"hostname missing", map[string]string{"ip": "10.0.0.2", "file": hosts}, "", "hostname is required"},
		{"hostname empty", ok("hostname", ""), "", "hostname is required"},
		{"hostname spaces", ok("hostname", "   "), "", "hostname is required"},
		{"hostname newline only", ok("hostname", "\r\n"), "", "hostname is required"},
		{"hostname starts with -", ok("hostname", "-x"), "", "the input hostname"},
		{"hostname is --", ok("hostname", "--"), "", "the input hostname"},
		{"hostname ends with -", ok("hostname", "a-.b"), "", "the input hostname"},
		{"hostname underscore", ok("hostname", "my_host"), "", "the input hostname"},
		{"hostname wildcard", ok("hostname", "*.example.local"), "", "the input hostname"},
		{"hostname an address", ok("hostname", "10.0.0.9"), "", "the input hostname"},
		{"hostname only digits", ok("hostname", "12345"), "", "the input hostname"},
		{"hostname trailing dot", ok("hostname", "a.b."), "", "the input hostname"},
		{"hostname two names", ok("hostname", "a b"), "", "the input hostname"},
		{"hostname label too long", ok("hostname", strings.Repeat("a", 64)), "", "the input hostname"},
		{"hostname too long", ok("hostname", strings.Repeat("a.", 127)+"a"), "", "longer than 253"},
		{"hostname with a new line", ok("hostname", "mz-a\n10.0.0.66 evil"), "", "the input hostname"},
		{"hostname unicode", ok("hostname", "bücher"), "", "the input hostname"},
		{"aliases one bad", ok("aliases", "mz-b\n-x"), "", "the input aliases"},
		{"aliases underscore", ok("aliases", "mz-b, a_b"), "", "the input aliases"},
		{"aliases an address", ok("aliases", "10.0.0.66"), "", "the input aliases"},
		{"aliases with a comment", ok("aliases", "mz-b #x"), "", "the input aliases"},
		{"ip missing", map[string]string{"hostname": "mz-a", "file": hosts}, "", "ip is required"},
		{"ip spaces", ok("ip", "  "), "", "ip is required"},
		{"ip newline only", ok("ip", "\n"), "", "ip is required"},
		{"ip word", ok("ip", "abc"), "", "the input ip"},
		{"ip -1", ok("ip", "-1"), "", "the input ip"},
		{"ip huge", ok("ip", "99999999999999999999"), "", "the input ip"},
		{"ip octet too big", ok("ip", "10.0.0.256"), "", "the input ip"},
		{"ip leading zero", ok("ip", "10.0.0.05"), "", "the input ip"},
		{"ip three parts", ok("ip", "10.0.1"), "", "the input ip"},
		{"ip two", ok("ip", "10.0.0.2 10.0.0.3"), "", "the input ip"},
		{"ip with a zone", ok("ip", "fe80::1%eth0"), "", "the input ip"},
		{"ip with a port", ok("ip", "10.0.0.2:80"), "", "the input ip"},
		{"ip with a prefix", ok("ip", "10.0.0.0/8"), "", "the input ip"},
		{"ip with a new line", ok("ip", "10.0.0.2\n10.0.0.66 evil"), "", "the input ip"},
		{"state unknown", ok("state", "gone"), "", "the input state"},
		{"state yes", ok("state", "yes"), "", "the input state"},
		{"mode unknown", ok("mode", "replace"), "", "the input mode"},
		{"mode number", ok("mode", "1"), "", "the input mode"},
		{"file relative", ok("file", "hosts"), "", "the input file"},
		{"file dot dot", ok("file", in("sub"+sep+".."+sep+"hosts")), "", "the input file"},
		{"file starts with -", ok("file", "-hosts"), "", "the input file"},
		{"file device", ok("file", in("NUL")), "", "the input file"},
		{"file stream", ok("file", hosts+":s"), "", "the input file"},
		{"file reserved character", ok("file", in("a|b")), "", "the input file"},
		{"file device path", ok("file", `\\.\C:`), "", "the input file"},
		{"file with a new line", ok("file", hosts+"\nx"), "", "the input file"},
		{"file a folder", ok("file", in("sub")), "", "the hosts file"},
		{"file the root", ok("file", filepath.VolumeName(tmp)+sep), "", "the hosts file"},
		{"file missing", ok("file", in("none")), "", "does not exist"},
		{"file utf-16", ok("file", in("utf16")), "", "UTF-16"},
		{"no file and no SystemRoot", ok("file", ""), "", "give the input file"},
		{"SystemRoot relative", ok("file", ""), "Windows" + sep + "hosts", "the input file"},
	}
	marks := append([]string{"x;echo INJECTED", "$(echo INJECTED)", "x`whoami`", "x'y", `x"y`, "x|y", "x&y", "x\x00y", "x\ny", "x>y", "%SystemRoot%"},
		checktest.Injections...)
	for _, m := range marks {
		if m != "x\ny" { // a new line separates two good aliases
			cases = append(cases, tc{"aliases " + m, ok("aliases", "mz-b\n"+m), "", "the input aliases"})
		}
		cases = append(cases,
			tc{"hostname " + m, ok("hostname", m), "", "the input hostname"},
			tc{"ip " + m, ok("ip", "10.0.0.2"+m), "", "the input ip"},
			tc{"state " + m, ok("state", "present"+m), "", "the input state"},
			tc{"mode " + m, ok("mode", "set"+m), "", "the input mode"},
		)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, checkOnly := range []bool{false, true} {
				before := checktest.Snapshot(tmp)
				f := newFake()
				r := &task.Run{CheckOnly: checkOnly}
				err := run(r, f, inputs(c.in), c.def)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("checkOnly %v: err %v, want one holding %q", checkOnly, err, c.want)
				}
				if after := checktest.Snapshot(tmp); after != before || r.Changed || len(f.adds) > 0 {
					t.Errorf("checkOnly %v: changed %v, adds %v, files before\n%s after\n%s", checkOnly, r.Changed, f.adds, before, after)
				}
			}
		})
	}
}
