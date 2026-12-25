// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
	if err := os.MkdirAll(filepath.Join(root, "home", "bob"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// fake records every command, with stdin after a > when there is one. With a root, useradd adds the
// user's passwd and shadow lines there, and its home folder with -m, as the real one does.
type fake struct {
	root  string
	calls []string
}

func (f *fake) run(stdin, name string, args ...string) error {
	c := name + " " + strings.Join(args, " ")
	if stdin != "" {
		c += " > " + strings.TrimSpace(stdin)
	}
	f.calls = append(f.calls, c)
	if name == "useradd" && f.root != "" {
		user := args[len(args)-1]
		v := map[string]string{"-u": "1500", "-g": "100", "-d": "/home/" + user, "-s": "/bin/sh"}
		for i := 0; i+1 < len(args); i++ {
			if slices.Contains([]string{"-u", "-g", "-G", "-s", "-d", "-c", "-k", "-Z", "-K"}, args[i]) {
				v[args[i]] = args[i+1]
				i++
			} else {
				v[args[i]] = "set"
			}
		}
		for file, line := range map[string]string{"passwd": strings.Join([]string{user, "x", v["-u"], v["-g"], v["-c"], v["-d"], v["-s"]}, ":"),
			"shadow": user + ":!:20000:0:99999:7:::"} {
			fd, err := os.OpenFile(filepath.Join(f.root, "etc", file), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			fmt.Fprintln(fd, line)
			fd.Close()
		}
		if v["-m"] != "" {
			return os.MkdirAll(filepath.Join(f.root, v["-d"]), 0o755)
		}
	}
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
			root := fakeRoot(t)
			f := &fake{root: root}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, root, f.run); err != nil {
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
		{"negative uid", map[string]string{"UID": "-1"}, "not from 0 to"},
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

// Without root, or without the tool, a needed change fails before r.Change: nothing ran, and changed stays false.
func TestNotReadyIsNoChange(t *testing.T) {
	task.Out = io.Discard
	defer func(old func(...string) error) { ready = old }(ready)
	for _, tt := range []struct {
		name string
		in   map[string]string
		err  func(tools ...string) error
		want string
	}{
		{"create, not root", map[string]string{"NAME": "carol"}, func(...string) error { return errNoRoot }, "needs root"},
		{"remove, no userdel", map[string]string{"NAME": "bob", "STATE": "absent"}, func(tools ...string) error { return notOnPath(tools[0]) }, "userdel is not on PATH"},
		{"lock, not root", map[string]string{"NAME": "bob", "PASSWORDLOCK": "true"}, func(...string) error { return errNoRoot }, "needs root"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.in {
				t.Setenv("INPUT_"+k, v)
			}
			ready = tt.err
			f := &fake{}
			r := &task.Run{}
			if err := run(r, fakeRoot(t), f.run); err == nil || !strings.Contains(err.Error(), tt.want) || r.Changed || len(f.calls) != 0 {
				t.Errorf("err %v, changed %v, calls %q", err, r.Changed, f.calls)
			}
		})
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

// setShadow replaces bob's /etc/shadow line.
func setShadow(line string) func(*testing.T, string) {
	return func(t *testing.T, root string) {
		body := "root:*:19000:0:99999:7:::\n" + line + "\n"
		if err := os.WriteFile(filepath.Join(root, "etc", "shadow"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// loginDefs writes a login.defs with HOME_MODE set, as Debian's has.
func loginDefs(t *testing.T, root string) {
	if err := os.WriteFile(filepath.Join(root, "etc/login.defs"), []byte("UMASK\t\t022\n HOME_MODE\t0700\n#HOME_MODE 0755\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// both runs two setups.
func both(a, b func(*testing.T, string)) func(*testing.T, string) {
	return func(t *testing.T, root string) { a(t, root); b(t, root) }
}

// mkdir makes a folder under the root.
func mkdir(dir string) func(*testing.T, string) {
	return func(t *testing.T, root string) {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewOptions(t *testing.T) {
	task.Out = io.Discard
	const keygen = "ssh-keygen -q -t rsa -f /home/bob/.ssh/id_rsa -N "
	const chown = "chown -h 1001:1001 -- /home/bob/.ssh/id_rsa /home/bob/.ssh/id_rsa.pub"
	tests := []struct {
		name      string
		inputs    map[string]string
		setup     func(*testing.T, string)
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"shared uid", map[string]string{"UID": "0", "NONUNIQUE": "true"}, nil, false, "usermod -u 0 -o -- bob", true},
		{"move home", map[string]string{"HOME": "/srv/bob", "MOVEHOME": "true"}, nil, false, "usermod -m -d /srv/bob -- bob", true},
		{"move home, same home", map[string]string{"HOME": "/home/bob", "MOVEHOME": "true"}, nil, false, "", false},
		{"force remove", map[string]string{"STATE": "absent", "FORCE": "true", "REMOVEHOME": "true"}, nil, false, "userdel -f -r -- bob", true},
		{"onCreate keeps a changed password", map[string]string{"PASSWORDHASH": "$6$other$xyz", "UPDATEPASSWORD": "onCreate"}, nil, false, "", false},
		{"always sets it", map[string]string{"PASSWORDHASH": "$6$other$xyz", "UPDATEPASSWORD": "always"}, nil, false, "chpasswd -e > bob:$6$other$xyz", true},
		{"onCreate sets the first one", map[string]string{"NAME": "carol", "PASSWORDHASH": hash, "UPDATEPASSWORD": "onCreate"}, nil, false,
			"useradd -m -- carol|chpasswd -e > carol:" + hash, true},
		{"a locked hash matches", map[string]string{"PASSWORDHASH": hash}, setShadow("bob:!" + hash + ":19000:0:99999:7:::"), false, "", false},
		{"lock", map[string]string{"PASSWORDLOCK": "true"}, nil, false, "usermod -L -- bob", true},
		{"lock, locked", map[string]string{"PASSWORDLOCK": "true"}, setShadow("bob:!" + hash + ":19000:0:99999:7:::"), false, "", false},
		{"unlock", map[string]string{"PASSWORDLOCK": "false"}, setShadow("bob:!" + hash + ":19000:0:99999:7:::"), false, "usermod -U -- bob", true},
		{"unlock, unlocked", map[string]string{"PASSWORDLOCK": "false"}, nil, false, "", false},
		{"unlock with no password", map[string]string{"PASSWORDLOCK": "false"}, setShadow("bob:!:19000:0:99999:7:::"), false, "", false},
		{"new hash, then lock", map[string]string{"PASSWORDHASH": "$6$other$xyz", "PASSWORDLOCK": "true"}, nil, false,
			"chpasswd -e > bob:$6$other$xyz|usermod -L -- bob", true},
		{"ageing as wanted", map[string]string{"PASSWORDEXPIREMIN": "0", "PASSWORDEXPIREMAX": "99999", "PASSWORDEXPIREWARN": "7",
			"PASSWORDEXPIREACCOUNTDISABLE": "-1", "EXPIRES": "-1"}, nil, false, "", false},
		{"ageing differs", map[string]string{"PASSWORDEXPIREMIN": "1", "PASSWORDEXPIREMAX": "90", "PASSWORDEXPIREWARN": "7",
			"PASSWORDEXPIREACCOUNTDISABLE": "30"}, nil, false, "chage -m 1 -M 90 -I 30 -- bob", true},
		{"clear max", map[string]string{"PASSWORDEXPIREMAX": "-1"}, nil, false, "chage -M -1 -- bob", true},
		{"expires", map[string]string{"EXPIRES": "1798761600.5"}, nil, false, "chage -E 20819 -- bob", true},
		{"expires as set", map[string]string{"EXPIRES": "1798790000"}, setShadow("bob:" + hash + ":19000:0:99999:7::20819:"), false, "", false},
		{"remove the expiry", map[string]string{"EXPIRES": "-1"}, setShadow("bob:" + hash + ":19000:0:99999:7::20819:"), false, "chage -E -1 -- bob", true},
		{"checkOnly ageing and lock", map[string]string{"PASSWORDEXPIREMAX": "90", "PASSWORDLOCK": "true"}, nil, true, "", true},
		{"create with the new options", map[string]string{"NAME": "carol", "UID": "1500", "NONUNIQUE": "true", "SKELETON": "/etc/skel2",
			"SEUSER": "staff_u", "UMASK": "027", "UIDMIN": "2000", "UIDMAX": "3000"}, both(mkdir("sys/fs/selinux"), loginDefs), false,
			"useradd -u 1500 -o -m -k /etc/skel2 -Z staff_u -K UMASK=027 -K HOME_MODE=0750 -K UID_MIN=2000 -K UID_MAX=3000 -- carol", true},
		{"umask without HOME_MODE", map[string]string{"NAME": "carol", "UMASK": "077"}, nil, false, "useradd -m -K UMASK=077 -- carol", true},
		{"ed25519 ignores bits", map[string]string{"GENERATESSHKEY": "true", "SSHKEYTYPE": "ed25519", "SSHKEYBITS": "100"}, mkdir("home/bob/.ssh"), false,
			"ssh-keygen -q -t ed25519 -f /home/bob/.ssh/id_ed25519 -N |chown -h 1001:1001 -- /home/bob/.ssh/id_ed25519 /home/bob/.ssh/id_ed25519.pub", true},
		{"create a system account in a range", map[string]string{"NAME": "carol", "SYSTEM": "true", "UIDMIN": "200", "CREATEHOME": "false"}, nil, false,
			"useradd -M -r -K SYS_UID_MIN=200 -- carol", true},
		{"create, then ageing and lock", map[string]string{"NAME": "carol", "PASSWORDEXPIREMAX": "90", "PASSWORDLOCK": "true", "PASSWORDHASH": hash}, nil, false,
			"useradd -m -- carol|chpasswd -e > carol:" + hash + "|chage -M 90 -- carol|usermod -L -- carol", true},
		{"ssh key", map[string]string{"GENERATESSHKEY": "true"}, nil, false,
			"install -d -m 700 -o 1001 -g 1001 -- /home/bob/.ssh|" + keygen + "|" + chown, true},
		{"ssh key, folder there", map[string]string{"GENERATESSHKEY": "true"}, mkdir("home/bob/.ssh"), false, keygen + "|" + chown, true},
		{"ssh key there", map[string]string{"GENERATESSHKEY": "true"}, writeKey, false, "", false},
		{"ssh key there, force", map[string]string{"GENERATESSHKEY": "true", "FORCE": "true"}, writeKey, false,
			"rm -f -- /home/bob/.ssh/id_rsa /home/bob/.ssh/id_rsa.pub|" + keygen + "|" + chown, true},
		{"ssh key with everything", map[string]string{"GENERATESSHKEY": "true", "SSHKEYTYPE": "ecdsa", "SSHKEYBITS": "521",
			"SSHKEYCOMMENT": "bob at work", "SSHKEYFILE": "/srv/keys/bob", "SSHKEYPASSPHRASE": "long secret"}, mkdir("srv/keys"), false,
			"ssh-keygen -q -t ecdsa -b 521 -C bob at work -f /srv/keys/bob > long secret|chown -h 1001:1001 -- /srv/keys/bob /srv/keys/bob.pub", true},
		{"ssh key type names the file", map[string]string{"GENERATESSHKEY": "true", "SSHKEYTYPE": "ed25519"}, mkdir("home/bob/.ssh"), false,
			"ssh-keygen -q -t ed25519 -f /home/bob/.ssh/id_ed25519 -N |chown -h 1001:1001 -- /home/bob/.ssh/id_ed25519 /home/bob/.ssh/id_ed25519.pub", true},
		{"ssh key options alone do nothing", map[string]string{"SSHKEYTYPE": "ecdsa", "SSHKEYBITS": "521"}, nil, false, "", false},
		{"checkOnly ssh key", map[string]string{"GENERATESSHKEY": "true"}, nil, true, "", true},
		{"create with an ssh key", map[string]string{"NAME": "carol", "GENERATESSHKEY": "true"}, nil, false,
			"useradd -m -- carol|install -d -m 700 -o 1500 -g 100 -- /home/carol/.ssh|ssh-keygen -q -t rsa -f /home/carol/.ssh/id_rsa -N |" +
				"chown -h 1500:100 -- /home/carol/.ssh/id_rsa /home/carol/.ssh/id_rsa.pub", true},
		{"checkOnly create with an ssh key", map[string]string{"NAME": "carol", "GENERATESSHKEY": "true"}, nil, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_NAME", "bob")
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+k, v)
			}
			root := fakeRoot(t)
			if tt.setup != nil {
				tt.setup(t, root)
			}
			f := &fake{root: root}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, root, f.run); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls || r.Changed != tt.changed {
				t.Errorf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, tt.changed)
			}
		})
	}
}

const pubKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl bob@host"

// writeKey puts bob's key pair in place.
func writeKey(t *testing.T, root string) {
	mkdir("home/bob/.ssh")(t, root)
	for file, body := range map[string]string{"id_rsa": "private\n", "id_rsa.pub": pubKey + "\n"} {
		if err := os.WriteFile(filepath.Join(root, "home/bob/.ssh", file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// An existing key sets the key outputs; the fingerprint is SHA-256 of the key blob, as ssh-keygen -l shows it.
func TestKeyOutputs(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	t.Setenv("INPUT_NAME", "bob")
	t.Setenv("INPUT_GENERATESSHKEY", "true")
	root := fakeRoot(t)
	writeKey(t, root)
	if err := run(&task.Run{}, root, (&fake{}).run); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"variable=sshKeyFile;isOutput=true]/home/bob/.ssh/id_rsa\n", "variable=sshPublicKey;isOutput=true]" + pubKey + "\n",
		"variable=uid;isOutput=true]1001\n", "variable=home;isOutput=true]/home/bob\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log %q lacks %q", out.String(), want)
		}
	}
	if !regexp.MustCompile(`variable=sshFingerprint;isOutput=true\]SHA256:[A-Za-z0-9+/]{43}\n`).MatchString(out.String()) {
		t.Errorf("no fingerprint in %q", out.String())
	}
}

// A link where the key folder or the public key should be is never followed by root.
func TestKeyLinks(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "bob")
	t.Setenv("INPUT_GENERATESSHKEY", "true")
	root := fakeRoot(t)
	if err := os.Symlink(filepath.Join(root, "etc"), filepath.Join(root, "home/bob/.ssh")); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	if err := run(&task.Run{}, root, f.run); err == nil || !strings.Contains(err.Error(), "link is not followed") || len(f.calls) != 0 {
		t.Errorf("err %v calls %q", err, f.calls)
	}
	// A link higher up in a deeper key path is refused too, even when the key's own folder is a real one.
	t.Setenv("INPUT_SSHKEYFILE", ".ssh/deploy/id")
	if err := os.MkdirAll(filepath.Join(root, "etc/deploy"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := run(&task.Run{}, root, f.run); err == nil || !strings.Contains(err.Error(), "/home/bob/.ssh is not a folder") || len(f.calls) != 0 {
		t.Errorf("deeper path: err %v calls %q", err, f.calls)
	}
	t.Setenv("INPUT_SSHKEYFILE", "")

	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	root = fakeRoot(t)
	writeKey(t, root)
	pub := filepath.Join(root, "home/bob/.ssh/id_rsa.pub")
	os.Remove(pub)
	if err := os.Symlink(filepath.Join(root, "etc/shadow"), pub); err != nil {
		t.Fatal(err)
	}
	if err := run(&task.Run{}, root, (&fake{}).run); err != nil || strings.Contains(out.String(), hash) {
		t.Errorf("err %v, log %q", err, out.String())
	}
}

// Without the home folder there is nowhere to put the key folder.
func TestKeyNoHome(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_NAME", "bob")
	t.Setenv("INPUT_GENERATESSHKEY", "true")
	root := fakeRoot(t)
	os.Remove(filepath.Join(root, "home/bob"))
	f := &fake{}
	if err := run(&task.Run{}, root, f.run); err == nil || !strings.Contains(err.Error(), "/home/bob does not exist") || len(f.calls) != 0 {
		t.Errorf("err %v calls %q", err, f.calls)
	}
}

// The passphrase is masked first, appears nowhere else in the log and is never an argument.
func TestPassphraseNotLogged(t *testing.T) {
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = io.Discard }()
	t.Setenv("INPUT_NAME", "bob")
	t.Setenv("INPUT_GENERATESSHKEY", "true")
	t.Setenv("INPUT_SSHKEYPASSPHRASE", "plugh-secret")
	f := &fake{}
	if err := run(&task.Run{}, fakeRoot(t), f.run); err != nil {
		t.Fatal(err)
	}
	if log := out.String(); !strings.HasPrefix(log, "##mz[task.setsecret]plugh-secret\n") || strings.Count(log, "plugh") != 1 {
		t.Errorf("log %q", log)
	}
	for _, c := range f.calls {
		if args, _, _ := strings.Cut(c, " > "); strings.Contains(args, "plugh") {
			t.Errorf("the passphrase is an argument: %q", c)
		}
	}
}
