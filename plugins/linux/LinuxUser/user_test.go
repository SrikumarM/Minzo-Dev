// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

const hash = "$6$salt$abcdef"

// fakeRoot writes passwd, group and shadow files under a temp root.
func fakeRoot(t *testing.T) string {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"passwd": "root:x:0:0:root:/root:/bin/bash\nbob:x:1001:1001:Bob:/home/bob:/bin/sh\n",
		"group":  "root:x:0:\nbob:x:1001:\nweb:x:1002:bob\ndocker:x:1003:\nadm:x:4:bob,alice\n",
		"shadow": "root:*:19000:0:99999:7:::\nbob:" + hash + ":19000:0:99999:7:::\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, "etc", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// fake records every command, with stdin after a > when there is one.
type fake struct{ calls []string }

func (f *fake) run(stdin, name string, args ...string) error {
	c := name + " " + strings.Join(args, " ")
	if stdin != "" {
		c += " > " + strings.TrimSpace(stdin)
	}
	f.calls = append(f.calls, c)
	return nil
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name      string
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"exists, nothing asked", map[string]string{}, false, "", false},
		{"everything as wanted", map[string]string{"UID": "1001", "GROUP": "bob", "GROUPS": "web, adm", "SHELL": "/bin/sh",
			"HOME": "/home/bob", "COMMENT": "Bob", "PASSWORDHASH": hash}, false, "", false},
		{"primary group by id", map[string]string{"GROUP": "1001"}, false, "", false},
		{"change uid and shell", map[string]string{"UID": "2000", "SHELL": "/bin/bash"}, false,
			"usermod -u 2000 -- bob|usermod -s /bin/bash -- bob", true},
		{"change primary group", map[string]string{"GROUP": "web"}, false, "usermod -g 1002 -- bob", true},
		{"change home and comment", map[string]string{"HOME": "/srv/bob", "COMMENT": "Robert"}, false,
			"usermod -d /srv/bob -- bob|usermod -c Robert -- bob", true},
		{"append a missing group", map[string]string{"GROUPS": "web,docker"}, false, "usermod -a -G docker -- bob", true},
		{"exact groups differ", map[string]string{"GROUPS": "web", "APPENDGROUPS": "false"}, false, "usermod -G web -- bob", true},
		{"exact groups match", map[string]string{"GROUPS": "adm,web,adm", "APPENDGROUPS": "false"}, false, "", false},
		{"new password", map[string]string{"PASSWORDHASH": "$6$other$xyz"}, false, "chpasswd -e > bob:$6$other$xyz", true},
		{"checkOnly changes nothing", map[string]string{"UID": "2000", "PASSWORDHASH": "$6$other$xyz"}, true, "", true},
		{"create", map[string]string{"NAME": "carol"}, false, "useradd -m -- carol", true},
		{"create with everything", map[string]string{"NAME": "carol", "UID": "1500", "GROUP": "web", "GROUPS": "adm,docker",
			"SHELL": "/bin/bash", "HOME": "/srv/carol", "COMMENT": "Carol", "CREATEHOME": "false", "SYSTEM": "true",
			"PASSWORDHASH": hash}, false,
			"useradd -u 1500 -g 1002 -G adm,docker -s /bin/bash -d /srv/carol -c Carol -M -r -- carol|chpasswd -e > carol:" + hash, true},
		{"checkOnly create", map[string]string{"NAME": "carol"}, true, "", true},
		{"remove", map[string]string{"STATE": "absent"}, false, "userdel -- bob", true},
		{"remove with home", map[string]string{"STATE": "absent", "REMOVEHOME": "true"}, false, "userdel -r -- bob", true},
		{"already absent", map[string]string{"NAME": "carol", "STATE": "absent"}, false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "bob")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, fakeRoot(t), f.run); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"name required", map[string]string{"NAME": ""}, "name is required"},
		{"name like an option", map[string]string{"NAME": "-o"}, "not valid"},
		{"bad state", map[string]string{"STATE": "gone"}, "not one of"},
		{"bad uid", map[string]string{"UID": "x"}, "not an integer"},
		{"negative uid", map[string]string{"UID": "-1"}, "0 or more"},
		{"bad boolean", map[string]string{"CREATEHOME": "yes"}, "not true or false"},
		{"colon in shell", map[string]string{"SHELL": "/bin/sh:x"}, "colon"},
		{"missing primary group", map[string]string{"GROUP": "nope"}, "group nope does not exist"},
		{"missing primary gid", map[string]string{"GROUP": "4242"}, "group 4242 does not exist"},
		{"missing group in list", map[string]string{"GROUPS": "web,nope"}, "group nope does not exist"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "bob")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			f := &fake{}
			err := run(&task.Run{}, fakeRoot(t), f.run)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(f.calls) != 0 {
				t.Errorf("err %v, calls %q; want an error with %q and no calls", err, f.calls, tt.want)
			}
		})
	}
}

func TestMissingTool(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "carol")
	boom := errors.New("useradd is not on PATH")
	if err := run(&task.Run{}, fakeRoot(t), func(string, string, ...string) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}

func TestShadowUnreadable(t *testing.T) {
	task.Out = io.Discard
	root := fakeRoot(t)
	os.Remove(filepath.Join(root, "etc", "shadow"))
	t.Setenv("INPUT_NAME", "bob")
	t.Setenv("INPUT_PASSWORDHASH", hash)
	if err := run(&task.Run{}, root, (&fake{}).run); err == nil || !strings.Contains(err.Error(), "needs root") {
		t.Errorf("err %v", err)
	}
}

// The hash is masked first and appears nowhere else in the log.
func TestHashNotLogged(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	t.Setenv("INPUT_NAME", "bob")
	t.Setenv("INPUT_PASSWORDHASH", "$6$new$xyzzy")
	if err := run(&task.Run{CheckOnly: true}, fakeRoot(t), (&fake{}).run); err != nil {
		t.Fatal(err)
	}
	log := out.String()
	if !strings.HasPrefix(log, "##mz[task.setsecret]$6$new$xyzzy\n") || strings.Count(log, "xyzzy") != 1 {
		t.Errorf("log %q", log)
	}
}
