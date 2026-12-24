// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// sandbox makes root/etc/security/limits.d and writes the default file with before, unless before is "<none>".
func sandbox(t *testing.T, before string) (root, file string) {
	t.Helper()
	root = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "security", "limits.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(root, "etc", "security", "limits.d", "90-minzo.conf")
	if before != "<none>" {
		if err := os.WriteFile(file, []byte(before), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, file
}

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	nofile := map[string]string{"DOMAIN": "app", "LIMITTYPE": "both", "ITEM": "nofile", "VALUE": "65536"}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range nofile {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	tests := []struct {
		name, before string
		in           map[string]string
		after        string // "<none>": the file must not exist
		changed      bool
	}{
		{"new file", "<none>", nofile, "app\t-\tnofile\t65536\n", true},
		{"append, keep the rest", "# hi\n* soft core 0\n", nofile, "# hi\n* soft core 0\napp\t-\tnofile\t65536\n", true},
		{"already there", "app  -  nofile  65536  # ours\n", nofile, "app  -  nofile  65536  # ours\n", false},
		{"replace the value in place", "a\napp - nofile 1024\nb\n", nofile, "a\napp\t-\tnofile\t65536\nb\n", true},
		{"drop later copies", "app - nofile 65536\nx\napp - nofile 1\n", nofile, "app - nofile 65536\nx\n", true},
		{"soft is another entry", "app soft nofile 10\n", with("LIMITTYPE", "hard"), "app soft nofile 10\napp\thard\tnofile\t65536\n", true},
		{"a commented line is not an entry", "#app - nofile 1\n", nofile, "#app - nofile 1\napp\t-\tnofile\t65536\n", true},
		{"infinity is unlimited", "app - nofile infinity\n", with("VALUE", "Unlimited"), "app - nofile infinity\n", false},
		{"minus one is unlimited", "app - nofile -1\n", with("VALUE", "unlimited"), "app - nofile -1\n", false},
		{"nice negative", "", with("ITEM", "nice", "VALUE", "-10"), "app\t-\tnice\t-10\n", true},
		{"group range", "", with("DOMAIN", "@1000:2000"), "@1000:2000\t-\tnofile\t65536\n", true},
		{"keep CRLF", "a\r\n", nofile, "a\r\napp\t-\tnofile\t65536\r\n", true},
		{"absent removes every copy", "app - nofile 1\nb\napp - nofile 2\n", with("STATE", "absent", "VALUE", ""), "b\n", true},
		{"absent and missing", "b\n", with("STATE", "absent"), "b\n", false},
		{"absent, no file", "<none>", with("STATE", "absent"), "<none>", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			for _, checkOnly := range []bool{true, false} {
				root, file := sandbox(t, tt.before)
				r := &task.Run{CheckOnly: checkOnly}
				if err := run(r, root, true); err != nil {
					t.Fatal(err)
				}
				if r.Changed != tt.changed {
					t.Errorf("checkOnly %v: changed %v, want %v", checkOnly, r.Changed, tt.changed)
				}
				got := "<none>"
				if b, err := os.ReadFile(file); err == nil {
					got = string(b)
				}
				want := tt.after
				if checkOnly {
					want = tt.before
				}
				if got != want {
					t.Fatalf("checkOnly %v: file %q, want %q", checkOnly, got, want)
				}
				if checkOnly {
					continue
				}
				if fi, err := os.Stat(file); err == nil && tt.before == "<none>" && fi.Mode().Perm() != 0o644 && filepath.Separator == '/' {
					t.Errorf("mode %v", fi.Mode())
				}
				r = &task.Run{}
				if err := run(r, root, true); err != nil || r.Changed {
					t.Errorf("second run changed %v, %v", r.Changed, err)
				}
			}
		})
	}
}

func TestLimitsConf(t *testing.T) {
	task.Out = io.Discard
	root, _ := sandbox(t, "<none>")
	conf := filepath.Join(root, "etc", "security", "limits.conf")
	os.WriteFile(conf, []byte("# end\n"), 0o644)
	setInputs(t, map[string]string{"DOMAIN": "*", "LIMITTYPE": "soft", "ITEM": "core", "VALUE": "0", "FILE": "/etc/security/limits.conf"})
	if err := run(&task.Run{}, root, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(conf); string(b) != "# end\n*\tsoft\tcore\t0\n" {
		t.Errorf("file %q", b)
	}
}

func TestNeedsRoot(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"DOMAIN": "app", "LIMITTYPE": "hard", "ITEM": "nproc", "VALUE": "100"})
	root, file := sandbox(t, "app hard nproc 100\n")
	if err := run(&task.Run{}, root, false); err != nil {
		t.Errorf("nothing to change must not need root: %v", err)
	}
	os.WriteFile(file, []byte("app hard nproc 5\n"), 0o644)
	if err := run(&task.Run{}, root, false); err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Errorf("err %v", err)
	}
	r := &task.Run{CheckOnly: true}
	if err := run(r, root, false); err != nil || !r.Changed {
		t.Errorf("checkOnly without root: changed %v, %v", r.Changed, err)
	}
	if b, _ := os.ReadFile(file); string(b) != "app hard nproc 5\n" {
		t.Errorf("file %q", b)
	}
}

func TestNoPAM(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"DOMAIN": "app", "LIMITTYPE": "hard", "ITEM": "nproc", "VALUE": "100"})
	for _, checkOnly := range []bool{false, true} {
		if err := run(&task.Run{CheckOnly: checkOnly}, t.TempDir(), true); err == nil || !strings.Contains(err.Error(), "is PAM") {
			t.Errorf("checkOnly %v: err %v", checkOnly, err)
		}
	}
}
