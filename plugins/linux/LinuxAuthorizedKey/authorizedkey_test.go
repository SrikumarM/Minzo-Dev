// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"encoding/binary"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// blob is the base64 of a made-up key of type typ; seed makes keys differ.
func blob(typ string, seed byte) string {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(typ)))
	b = append(b, typ...)
	b = append(b, 0, 0, 0, 32)
	for i := range 32 {
		b = append(b, seed+byte(i))
	}
	return base64.StdEncoding.EncodeToString(b)
}

var (
	keyA = "ssh-ed25519 " + blob("ssh-ed25519", 1)
	keyB = "ssh-ed25519 " + blob("ssh-ed25519", 2)
	keyC = "ssh-rsa " + blob("ssh-rsa", 3)
)

// fakeOS keeps owners and modes in a map, so tests run as any user on any OS, and records each change.
type fakeOS struct {
	calls []string
	attrs map[string]info
	uid   int
}

func (f *fakeOS) stat(p string) (info, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return info{}, err
	}
	if a, ok := f.attrs[p]; ok {
		return info{fi.Mode().Type() | a.mode, a.uid, a.gid}, nil
	}
	def := fs.FileMode(0o644)
	if fi.IsDir() {
		def = 0o755
	}
	return info{fi.Mode().Type() | def, 0, 0}, nil
}

func (f *fakeOS) mkdir(p string) error {
	f.calls = append(f.calls, "mkdir "+p)
	f.attrs[p] = info{0o700, 0, 0}
	return os.Mkdir(p, 0o700)
}

func (f *fakeOS) chown(p string, uid, gid int) error {
	f.calls = append(f.calls, "chown "+p)
	in, err := f.stat(p)
	f.attrs[p] = info{in.mode.Perm(), uid, gid}
	return err
}

func (f *fakeOS) chmod(p string, mode fs.FileMode) error {
	f.calls = append(f.calls, "chmod "+p)
	in, err := f.stat(p)
	f.attrs[p] = info{mode, in.uid, in.gid}
	return err
}

func (f *fakeOS) euid() int { return f.uid }

// sandbox is a root with /etc/passwd and the homes of alice (1000) and bob (1001).
func sandbox(t testing.TB, dir string) string {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"etc", "home/alice", "home/bob", "srv/keys"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	passwd := "root:x:0:0:root:/root:/bin/sh\nalice:x:1000:1000::/home/alice:/bin/sh\nbob:x:1001:1001::/home/bob:/bin/sh\n" +
		"gone:x:1002:1002::/home/gone:/bin/sh\nnohome:x:1003:1003:::/bin/sh\n"
	if err := os.WriteFile(filepath.Join(root, "etc", "passwd"), []byte(passwd), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

var inputNames = []string{"USER", "KEYS", "KEYOPTIONS", "STATE", "EXCLUSIVE", "PATH", "MANAGEDIR"}

func try(t *testing.T, root string, f *fakeOS, in map[string]string, checkOnly bool) (bool, error) {
	t.Helper()
	for _, n := range inputNames {
		t.Setenv("INPUT_"+n, in[n])
	}
	r := &task.Run{CheckOnly: checkOnly}
	err := run(r, root, f)
	return r.Changed, err
}

func write(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	owned := func(root string) map[string]info { // .ssh and the file as they should be
		return map[string]info{
			filepath.Join(root, "home/alice/.ssh"):                 {0o700, 1000, 1000},
			filepath.Join(root, "home/alice/.ssh/authorized_keys"): {0o600, 1000, 1000},
		}
	}
	tests := []struct {
		name      string
		in        map[string]string
		before    string // the file's text; "-" for no .ssh folder, "" for no file
		ownedOK   bool   // the folder and file already have the right owner and mode
		checkOnly bool
		after     string
		calls     int
		changed   bool
	}{
		{"new folder and file", map[string]string{"KEYS": keyA + " me@laptop"}, "-", false, false,
			keyA + " me@laptop\n", 4, true}, // mkdir, chown the folder, chown and chmod the file
		{"checkOnly new", map[string]string{"KEYS": keyA}, "-", false, true, "", 0, true},
		{"present, other comment", map[string]string{"KEYS": keyA + " other"}, keyA + " me\n", true, false, keyA + " me\n", 0, false},
		{"present, wrong owner and mode", map[string]string{"KEYS": keyA}, keyA + "\n", false, false, keyA + "\n", 4, true},
		{"add to others, keeping comments", map[string]string{"KEYS": keyB + " new"}, "# mine\n" + keyA + "\n\n", true, false,
			"# mine\n" + keyA + "\n\n" + keyB + " new\n", 0, true},
		{"two keys, one there, blank lines and duplicates in the input", map[string]string{"KEYS": "\n" + keyA + "\r\n\n" + keyB + "\n" + keyB + " again\n"},
			keyA + "\n", true, false, keyA + "\n" + keyB + "\n", 0, true},
		{"set options on a key", map[string]string{"KEYS": keyA, "KEYOPTIONS": `from="10.0.0.0/8",no-pty`}, keyA + " me\n", true, false,
			`from="10.0.0.0/8",no-pty ` + keyA + " me\n", 0, true},
		{"new key gets options", map[string]string{"KEYS": keyB, "KEYOPTIONS": "no-pty"}, keyA + "\n", true, false,
			keyA + "\nno-pty " + keyB + "\n", 0, true},
		{"same options", map[string]string{"KEYS": keyA, "KEYOPTIONS": `command="echo a b",no-pty`},
			`command="echo a b",no-pty ` + keyA + "\n", true, false, `command="echo a b",no-pty ` + keyA + "\n", 0, false},
		{"empty options keep them", map[string]string{"KEYS": keyA}, `restrict ` + keyA + "\n", true, false, `restrict ` + keyA + "\n", 0, false},
		{"absent removes every copy", map[string]string{"KEYS": keyA, "STATE": "absent"}, keyA + " x\n" + keyB + "\nno-pty " + keyA + "\n", true, false,
			keyB + "\n", 0, true},
		{"absent, not there", map[string]string{"KEYS": keyC, "STATE": "absent"}, keyA + "\n", true, false, keyA + "\n", 0, false},
		{"absent, no file", map[string]string{"KEYS": keyA, "STATE": "absent"}, "", true, false, "", 0, false},
		{"absent, no folder", map[string]string{"KEYS": keyA, "STATE": "absent"}, "-", false, false, "", 0, false},
		{"checkOnly absent", map[string]string{"KEYS": keyA, "STATE": "absent"}, keyA + "\n", true, true, keyA + "\n", 0, true},
		{"exclusive", map[string]string{"KEYS": keyA + "\n" + keyC, "EXCLUSIVE": "true"}, "# c\n" + keyB + "\n" + keyA + " 1\n" + keyA + " 2\n", true, false,
			keyA + " 1\n" + keyC + "\n", 0, true},
		{"exclusive, as wanted", map[string]string{"KEYS": keyA, "EXCLUSIVE": "true"}, keyA + "\n", true, false, keyA + "\n", 0, false},
		{"CRLF kept", map[string]string{"KEYS": keyB}, keyA + "\r\n", true, false, keyA + "\r\n" + keyB + "\r\n", 0, true},
		{"certificate and unknown lines stay", map[string]string{"KEYS": keyA},
			"ssh-ed25519-cert-v01@openssh.com " + blob("ssh-ed25519-cert-v01@openssh.com", 9) + "\n", true, false,
			"ssh-ed25519-cert-v01@openssh.com " + blob("ssh-ed25519-cert-v01@openssh.com", 9) + "\n" + keyA + "\n", 0, true},
		{"manageDir false leaves the folder", map[string]string{"KEYS": keyA, "MANAGEDIR": "false"}, keyA + "\n", false, false, keyA + "\n", 2, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := sandbox(t, t.TempDir())
			f := &fakeOS{attrs: map[string]info{}}
			file := filepath.Join(root, "home/alice/.ssh/authorized_keys")
			if tc.before != "-" {
				if err := os.Mkdir(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				if tc.before != "" {
					write(t, file, tc.before)
				}
			}
			if tc.ownedOK {
				f.attrs = owned(root)
			}
			in := map[string]string{"USER": "alice"}
			for k, v := range tc.in {
				in[k] = v
			}
			changed, err := try(t, root, f, in, tc.checkOnly)
			if err != nil {
				t.Fatal(err)
			}
			if changed != tc.changed {
				t.Errorf("changed = %v, want %v", changed, tc.changed)
			}
			if got := read(t, file); got != tc.after {
				t.Errorf("file:\n%q\nwant\n%q", got, tc.after)
			}
			if len(f.calls) != tc.calls {
				t.Errorf("calls %q, want %d", f.calls, tc.calls)
			}
			if tc.checkOnly {
				return
			}
			// A second run with the same inputs changes nothing.
			f.calls = nil
			if changed, err := try(t, root, f, in, false); err != nil || changed || len(f.calls) != 0 {
				t.Errorf("second run: changed %v, calls %q, err %v", changed, f.calls, err)
			}
			if tc.in["STATE"] != "absent" && tc.in["MANAGEDIR"] == "" {
				for p, want := range owned(root) {
					if got, _ := f.stat(p); got.mode.Perm() != want.mode || got.uid != want.uid || got.gid != want.gid {
						t.Errorf("%s: %+v, want %+v", p, got, want)
					}
				}
			}
		})
	}
}

func TestNewFolderCalls(t *testing.T) {
	task.Out = io.Discard
	root := sandbox(t, t.TempDir())
	f := &fakeOS{attrs: map[string]info{}}
	if _, err := try(t, root, f, map[string]string{"USER": "alice", "KEYS": keyA}, false); err != nil {
		t.Fatal(err)
	}
	ssh := filepath.Join(root, "home/alice/.ssh")
	want := []string{"mkdir " + ssh, "chown " + ssh, "chown " + filepath.Join(ssh, "authorized_keys"), "chmod " + filepath.Join(ssh, "authorized_keys")}
	if strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
}

func TestCustomPath(t *testing.T) {
	task.Out = io.Discard
	root := sandbox(t, t.TempDir())
	f := &fakeOS{attrs: map[string]info{}}
	in := map[string]string{"USER": "alice", "KEYS": keyA, "PATH": "/srv/keys/alice"}
	if _, err := try(t, root, f, in, false); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "srv/keys/alice")
	// The folder outside the home is left as it is: only the file gets the user and 0600.
	if strings.Join(f.calls, "|") != "chown "+file+"|chmod "+file || read(t, file) != keyA+"\n" {
		t.Errorf("calls %q, file %q", f.calls, read(t, file))
	}
	in["PATH"] = "/srv/none/alice"
	if _, err := try(t, root, f, in, false); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("a missing folder outside the home: %v", err)
	}
	in["PATH"] = "/home/bob/keys"
	if _, err := try(t, root, f, in, false); err != nil {
		t.Errorf("a file in another home: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	task.Out = io.Discard
	cases := []struct {
		name  string
		setup func(t *testing.T, root string)
		in    map[string]string
		want  string
	}{
		{"not a key file", func(t *testing.T, root string) {
			write(t, filepath.Join(root, "home/alice/.ssh/authorized_keys"), keyA+"\nroot:x:0:0:root:/root:/bin/sh\n")
		}, nil, "line 2"},
		{"passwd as the path", nil, map[string]string{"PATH": "/etc/passwd"}, "is not a key"},
		{"a folder as the path", nil, map[string]string{"PATH": "/srv/keys"}, "not a regular file"},
		{"the home as the path", nil, map[string]string{"PATH": "/home/alice"}, "home folder"},
		{"above the home", nil, map[string]string{"PATH": "/home"}, "home folder"},
		{".ssh is a file", func(t *testing.T, root string) { write(t, filepath.Join(root, "home/alice/.ssh"), "x") }, nil, "not a folder"},
		{"deep missing folder", nil, map[string]string{"PATH": "/home/alice/a/b/keys"}, "cannot be created"},
		{"home missing", nil, map[string]string{"USER": "gone"}, "home folder of gone"},
		{"no home in passwd", nil, map[string]string{"USER": "nohome"}, "no usable home"},
		{"needs root", nil, map[string]string{"EUID": "1001"}, "needs root"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := sandbox(t, t.TempDir())
			if c.setup != nil {
				c.setup(t, root)
			}
			f := &fakeOS{attrs: map[string]info{}}
			if c.in["EUID"] != "" {
				f.uid = 1001
			}
			in := map[string]string{"USER": "alice", "KEYS": keyA}
			for k, v := range c.in {
				in[k] = v
			}
			changed, err := try(t, root, f, in, false)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %v, want %q", err, c.want)
			}
			if changed || len(f.calls) != 0 {
				t.Errorf("changed %v, calls %q", changed, f.calls)
			}
		})
	}
}

// The agent running as the user itself needs no root for its own keys, and a run that changes nothing needs none.
func TestOwnUser(t *testing.T) {
	task.Out = io.Discard
	root := sandbox(t, t.TempDir())
	f := &fakeOS{attrs: map[string]info{}, uid: 1000}
	in := map[string]string{"USER": "alice", "KEYS": keyA}
	if _, err := try(t, root, f, in, false); err != nil {
		t.Fatal(err)
	}
	f.uid = 1001
	if changed, err := try(t, root, f, in, false); err != nil || changed {
		t.Errorf("nothing to change as another user: %v %v", changed, err)
	}
	if changed, err := try(t, root, f, in, true); err != nil || changed {
		t.Errorf("checkOnly as another user: %v %v", changed, err)
	}
	in["KEYS"] = keyB
	if changed, err := try(t, root, f, in, true); err != nil || !changed {
		t.Errorf("checkOnly needs no root: %v %v", changed, err)
	}
}

func TestSymlinks(t *testing.T) {
	task.Out = io.Discard
	link := func(t *testing.T, target, name string) {
		if err := os.Symlink(target, name); err != nil {
			t.Skip("no symbolic links here:", err)
		}
	}
	t.Run(".ssh to outside the home", func(t *testing.T) {
		root := sandbox(t, t.TempDir())
		write(t, filepath.Join(root, "root/.ssh/authorized_keys"), keyB+"\n")
		link(t, filepath.Join(root, "root/.ssh"), filepath.Join(root, "home/alice/.ssh"))
		f := &fakeOS{attrs: map[string]info{}}
		if _, err := try(t, root, f, map[string]string{"USER": "alice", "KEYS": keyA}, false); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("error %v", err)
		}
		if read(t, filepath.Join(root, "root/.ssh/authorized_keys")) != keyB+"\n" || len(f.calls) != 0 {
			t.Errorf("changed outside the home: %q", f.calls)
		}
	})
	t.Run("authorized_keys to a system file", func(t *testing.T) {
		root := sandbox(t, t.TempDir())
		write(t, filepath.Join(root, "etc/shadow"), "")
		os.Mkdir(filepath.Join(root, "home/alice/.ssh"), 0o700)
		link(t, filepath.Join(root, "etc/shadow"), filepath.Join(root, "home/alice/.ssh/authorized_keys"))
		f := &fakeOS{attrs: map[string]info{}}
		if _, err := try(t, root, f, map[string]string{"USER": "alice", "KEYS": keyA}, false); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("error %v", err)
		}
		if read(t, filepath.Join(root, "etc/shadow")) != "" || len(f.calls) != 0 {
			t.Errorf("changed the system file: %q", f.calls)
		}
	})
	t.Run("dangling link", func(t *testing.T) {
		root := sandbox(t, t.TempDir())
		link(t, filepath.Join(root, "nowhere"), filepath.Join(root, "home/alice/.ssh"))
		f := &fakeOS{attrs: map[string]info{}}
		if _, err := try(t, root, f, map[string]string{"USER": "alice", "KEYS": keyA}, false); err == nil || len(f.calls) != 0 {
			t.Errorf("error %v, calls %q", err, f.calls)
		}
	})
	t.Run(".ssh to a folder inside the home", func(t *testing.T) {
		root := sandbox(t, t.TempDir())
		os.MkdirAll(filepath.Join(root, "home/alice/dotfiles/ssh"), 0o700)
		link(t, filepath.Join(root, "home/alice/dotfiles/ssh"), filepath.Join(root, "home/alice/.ssh"))
		f := &fakeOS{attrs: map[string]info{}}
		if _, err := try(t, root, f, map[string]string{"USER": "alice", "KEYS": keyA}, false); err != nil {
			t.Fatal(err)
		}
		if read(t, filepath.Join(root, "home/alice/dotfiles/ssh/authorized_keys")) != keyA+"\n" {
			t.Error("the key is not in the linked folder")
		}
	})
}

func TestParseLine(t *testing.T) {
	for _, c := range []struct {
		line, opts, id string
		ok             bool
	}{
		{keyA + " a b", "", keyA, true},
		{`command="echo \"x y\"",no-pty ` + keyA, `command="echo \"x y\"",no-pty`, keyA, true},
		{"  \t" + keyA, "", keyA, true},
		{"# " + keyA, "", "", false},
		{"ssh-ed25519 notbase64", "", "", false},
		{"ssh-rsa " + blob("ssh-ed25519", 1), "", "", false}, // the type in the key differs
		{"", "", "", false},
	} {
		opts, k, ok := parseLine(c.line)
		if ok != c.ok || ok && (opts != c.opts || k.id() != c.id) {
			t.Errorf("parseLine(%q) = %q %q %v", c.line, opts, k.id(), ok)
		}
	}
}
