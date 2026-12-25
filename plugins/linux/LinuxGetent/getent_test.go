// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake answers getent with fixed output and records the arguments.
type fake struct {
	stdout, stderr string
	rc             int
	err            error
	calls          []string
}

func (f *fake) run(args ...string) (string, string, int, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	return f.stdout, f.stderr, f.rc, f.err
}

var unescape = strings.NewReplacer("%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%")

// capture runs fn with MZ_TEMP set and returns the outputs it set.
func capture(t *testing.T, fn func()) map[string]string {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	var out bytes.Buffer
	task.Out = &out
	fn()
	outs := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[unescape.Replace(k)] = unescape.Replace(v)
		}
	}
	return outs
}

const passwd = "root:x:0:0:root:/root:/bin/bash\nweb:x:1000:1000::/home/web:/bin/sh\n"

func TestRun(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		f      fake
		call   string
		want   map[string][][]string
		exists string
	}{
		{"whole passwd", map[string]string{"DATABASE": "passwd"}, fake{stdout: passwd}, "passwd",
			map[string][][]string{"root": {{"x", "0", "0", "root", "/root", "/bin/bash"}}, "web": {{"x", "1000", "1000", "", "/home/web", "/bin/sh"}}}, "true"},
		{"one key", map[string]string{"DATABASE": "passwd", "KEY": "web"}, fake{stdout: "web:x:1000:1000::/home/web:/bin/sh\n"}, "passwd web",
			map[string][][]string{"web": {{"x", "1000", "1000", "", "/home/web", "/bin/sh"}}}, "true"},
		{"hosts split on spaces, repeated keys kept", map[string]string{"DATABASE": "ahosts", "KEY": "localhost"},
			fake{stdout: "127.0.0.1       STREAM localhost\n127.0.0.1       DGRAM  \n"}, "ahosts localhost",
			map[string][][]string{"127.0.0.1": {{"STREAM", "localhost"}, {"DGRAM"}}}, "true"},
		{"own split", map[string]string{"DATABASE": "hosts", "SPLIT": "."}, fake{stdout: "10.0.0.1 a\n"}, "hosts",
			map[string][][]string{"10": {{"0", "0", "1 a"}}}, "true"},
		{"service", map[string]string{"DATABASE": "group", "KEY": "0", "SERVICE": "files"}, fake{stdout: "root:x:0:\n"}, "-s files group 0",
			map[string][][]string{"root": {{"x", "0", ""}}}, "true"},
		{"missing key, failKey false", map[string]string{"DATABASE": "passwd", "KEY": "nobody2", "FAILKEY": "false"}, fake{rc: 2}, "passwd nobody2",
			map[string][][]string{}, "false"},
		{"empty database", map[string]string{"DATABASE": "shadow"}, fake{rc: 0}, "shadow", map[string][][]string{}, "false"},
		{"shadow hashes hidden, lock and no-password marks kept", map[string]string{"DATABASE": "shadow"},
			fake{stdout: "root:$6$salt$hash:19000:0:99999:7:::\nweb:!$y$j9T$h:19000::::::\nsys:*:19000::::::\nnew:!:19000::::::\n"}, "shadow",
			map[string][][]string{"root": {{"********", "19000", "0", "99999", "7", "", "", ""}}, "web": {{"!********", "19000", "", "", "", "", "", ""}},
				"sys": {{"*", "19000", "", "", "", "", "", ""}}, "new": {{"!", "19000", "", "", "", "", "", ""}}}, "true"},
		{"gshadow hash hidden with own split", map[string]string{"DATABASE": "gshadow", "SPLIT": ","}, fake{stdout: "adm:$6$x$y:root:syslog,web\n"}, "gshadow",
			map[string][][]string{"adm:********:root:syslog": {{"web"}}}, "true"},
	}
	for _, tt := range tests {
		for _, checkOnly := range []string{"false", "true"} {
			t.Run(tt.name+"/checkOnly="+checkOnly, func(t *testing.T) {
				for k, v := range tt.inputs {
					t.Setenv("INPUT_"+k, v)
				}
				t.Setenv("INPUT_CHECKONLY", checkOnly)
				f := tt.f
				var err error
				outs := capture(t, func() { err = run(f.run) })
				if err != nil {
					t.Fatal(err)
				}
				if len(f.calls) != 1 || f.calls[0] != tt.call {
					t.Fatalf("calls %q, want %q", f.calls, tt.call)
				}
				var got map[string][][]string
				if err := json.Unmarshal([]byte(outs["json"]), &got); err != nil || !reflect.DeepEqual(got, tt.want) {
					t.Fatalf("json %s (%v), want %v", outs["json"], err, tt.want)
				}
				if b, _ := os.ReadFile(outs["resultFile"]); string(b) != outs["json"] {
					t.Fatalf("resultFile holds %s, json %s", b, outs["json"])
				}
				n := 0
				for _, rs := range tt.want {
					n += len(rs)
				}
				if outs["exists"] != tt.exists || outs["count"] != strconv.Itoa(n) {
					t.Fatalf("exists %s count %s, want %s %d", outs["exists"], outs["count"], tt.exists, n)
				}
			})
		}
	}
}

func TestRunErrors(t *testing.T) {
	tests := []struct {
		name   string
		inputs map[string]string
		f      fake
		want   string
	}{
		{"missing key fails by default", map[string]string{"KEY": "nope"}, fake{rc: 2}, `key "nope" is not in the database passwd`},
		{"unknown database", map[string]string{"DATABASE": "nosuchdb"}, fake{rc: 1, stderr: "Unknown database: nosuchdb\n"}, "exit code 1: Unknown database: nosuchdb"},
		{"cannot list", map[string]string{"DATABASE": "netgroup"}, fake{rc: 3}, "cannot be listed whole"},
		{"musl has no -s", map[string]string{"SERVICE": "files"}, fake{rc: 1, stderr: "getent: Unknown database `-s': No error information\n"}, "does not support the input service"},
		{"getent missing", nil, fake{rc: -1, err: errors.New("getent is not on PATH")}, "getent is not on PATH"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_DATABASE", "passwd")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := tt.f
			var err error
			outs := capture(t, func() { err = run(f.run) })
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %v, want %q", err, tt.want)
			}
			if len(outs) != 0 {
				t.Fatalf("outputs set on error: %v", outs)
			}
		})
	}
}
