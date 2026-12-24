// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/internal/textfile"
)

// edKey is "ssh-ed25519 <base64>" of a key made from seed.
func edKey(seed byte) string {
	pub := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32)).Public().(ed25519.PublicKey)
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(sshString("ssh-ed25519", pub))
}

// sshString is the wire form: a length-prefixed type name, then a length-prefixed blob.
func sshString(typ string, blob []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(typ)))
	b = append(b, typ...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(blob)))
	return append(b, blob...)
}

// rsaKey is a fake "ssh-rsa <base64>"; only the type inside is checked.
func rsaKey(seed byte) string {
	return "ssh-rsa " + base64.StdEncoding.EncodeToString(sshString("ssh-rsa", bytes.Repeat([]byte{seed}, 40)))
}

// hashOf is host hashed with a salt of seed bytes.
func hashOf(host string, seed byte) string {
	s := bytes.Repeat([]byte{seed}, 20)
	return "|1|" + base64.StdEncoding.EncodeToString(s) + "|" + base64.StdEncoding.EncodeToString(hostHash(s, host))
}

// fakes sets the faked system calls: a home folder under dir for every user but "nobody",
// a recorded chown, a fixed salt, and a write that refuses anything outside dir. It returns the calls.
func fakes(t *testing.T, dir string) *[]string {
	t.Helper()
	task.Out = io.Discard
	calls := &[]string{}
	old := [4]any{lookupUser, chown, write, salt}
	t.Cleanup(func() {
		lookupUser, chown, write, salt = old[0].(func(string) (*user.User, error)), old[1].(func(string, int, int) error), old[2].(func(string, []byte) error), old[3].(func([]byte))
	})
	lookupUser = func(n string) (*user.User, error) {
		if n == "nobody" {
			return nil, user.UnknownUserError(n)
		}
		return &user.User{Username: n, Uid: "1000", Gid: "1001", HomeDir: filepath.Join(dir, "home", n)}, nil
	}
	chown = func(p string, uid, gid int) error {
		*calls = append(*calls, fmt.Sprintf("chown %s %d:%d", p, uid, gid))
		return nil
	}
	write = func(p string, data []byte) error {
		if rel, err := filepath.Rel(dir, p); err != nil || !filepath.IsLocal(rel) {
			t.Fatalf("write outside the sandbox: %s", p)
		}
		*calls = append(*calls, "write "+p)
		return textfile.Write(p, data)
	}
	salt = func(b []byte) {
		for i := range b {
			b[i] = 7
		}
	}
	return calls
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for _, k := range []string{"NAME", "KEY", "STATE", "HASHHOST", "USER", "PATH"} {
		t.Setenv("INPUT_"+k, in[k])
	}
}

func TestRun(t *testing.T) {
	k1, k2, r1 := edKey(1), edKey(2), rsaKey(3)
	h := "git.example.com"
	tests := []struct {
		name, before string
		in           map[string]string
		after        string
	}{
		{"add to a missing file", "", map[string]string{"KEY": k1}, h + " " + k1 + "\n"},
		{"add at the end", "other " + k2 + "\n", map[string]string{"KEY": k1}, "other " + k2 + "\n" + h + " " + k1 + "\n"},
		{"present already", "a " + k2 + "\n" + h + " " + k1 + "\n", map[string]string{"KEY": k1}, "a " + k2 + "\n" + h + " " + k1 + "\n"},
		{"present in a line of several hosts", "x," + h + ",1.2.3.4 " + k1 + "\n", map[string]string{"KEY": k1}, "x," + h + ",1.2.3.4 " + k1 + "\n"},
		{"present hashed already", hashOf(h, 9) + " " + k1 + "\n", map[string]string{"KEY": k1}, hashOf(h, 9) + " " + k1 + "\n"},
		{"present hashed, hashHost keeps the salt", hashOf(h, 9) + " " + k1 + "\n", map[string]string{"KEY": k1, "HASHHOST": "true"}, hashOf(h, 9) + " " + k1 + "\n"},
		{"replace the key of the same type in place", "a " + k2 + "\n" + h + " " + k2 + "\nb " + k2 + "\n", map[string]string{"KEY": k1}, "a " + k2 + "\n" + h + " " + k1 + "\nb " + k2 + "\n"},
		{"a key of another type stays", h + " " + r1 + "\n", map[string]string{"KEY": k1}, h + " " + r1 + "\n" + h + " " + k1 + "\n"},
		{"replace keeps the other hosts of the line", "x," + h + " " + k2 + "\n", map[string]string{"KEY": k1}, h + " " + k1 + "\nx " + k2 + "\n"},
		{"replace a hashed entry", hashOf(h, 9) + " " + k2 + "\n", map[string]string{"KEY": k1}, h + " " + k1 + "\n"},
		{"duplicates removed", h + " " + k1 + "\n" + hashOf(h, 9) + " " + k1 + "\n", map[string]string{"KEY": k1}, h + " " + k1 + "\n"},
		{"hashHost hashes a plain entry", h + " " + k1 + "\n", map[string]string{"KEY": k1, "HASHHOST": "true"}, hashOf(h, 7) + " " + k1 + "\n"},
		{"hashHost on a new entry", "", map[string]string{"KEY": k1, "HASHHOST": "true"}, hashOf(h, 7) + " " + k1 + "\n"},
		{"name in mixed case", "", map[string]string{"NAME": "Git.Example.COM", "KEY": k1}, h + " " + k1 + "\n"},
		{"port", h + " " + k1 + "\n", map[string]string{"NAME": "[git.example.com]:2222", "KEY": k2}, h + " " + k1 + "\n[git.example.com]:2222 " + k2 + "\n"},
		{"port 22 is the bare host", h + " " + k1 + "\n", map[string]string{"NAME": "[git.example.com]:22", "KEY": k1}, h + " " + k1 + "\n"},
		{"IPv6 in its short form", "", map[string]string{"NAME": "[2001:DB8:0::1]:2200", "KEY": k1}, "[2001:db8::1]:2200 " + k1 + "\n"},
		{"IPv4", "", map[string]string{"NAME": "10.0.0.5", "KEY": k1}, "10.0.0.5 " + k1 + "\n"},
		{"key as a known_hosts line", "", map[string]string{"KEY": "x," + h + ",10.0.0.5 " + k1}, h + " " + k1 + "\n"},
		{"key as a hashed known_hosts line", "", map[string]string{"KEY": hashOf(h, 4) + " " + k1}, h + " " + k1 + "\n"},
		{"key with a comment", "", map[string]string{"KEY": k1 + " root@host"}, h + " " + k1 + "\n"},
		{"crlf kept", "a " + k2 + "\r\n", map[string]string{"KEY": k1}, "a " + k2 + "\r\n" + h + " " + k1 + "\r\n"},
		{"absent removes plain and hashed entries",
			"# mine\n" + h + " " + k1 + "\nx," + h + " " + r1 + "\n" + hashOf(h, 9) + " " + k2 + "\n@revoked " + h + " " + k2 + "\n*.example.com " + k2 + "\n!" + h + " " + k2 + "\n\nother " + k1 + "\n",
			map[string]string{"STATE": "absent"},
			"# mine\nx " + r1 + "\n@revoked " + h + " " + k2 + "\n*.example.com " + k2 + "\n!" + h + " " + k2 + "\n\nother " + k1 + "\n"},
		{"absent with nothing to remove", "other " + k1 + "\n", map[string]string{"STATE": "absent"}, "other " + k1 + "\n"},
		{"absent on a missing file", "", map[string]string{"STATE": "absent", "KEY": k1}, ""},
		{"absent of a port", "[git.example.com]:2222 " + k1 + "\n" + h + " " + k1 + "\n", map[string]string{"STATE": "absent", "NAME": "[git.example.com]:2222"}, h + " " + k1 + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			calls := fakes(t, dir)
			p := filepath.Join(dir, "known_hosts")
			if tt.before != "" {
				os.WriteFile(p, []byte(tt.before), 0o600)
			}
			in := map[string]string{"NAME": h, "PATH": p}
			for k, v := range tt.in {
				in[k] = v
			}
			setInputs(t, in)
			want := tt.after != tt.before

			r := &task.Run{CheckOnly: true}
			if err := run(r); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.before || r.Changed != want || len(*calls) != 0 {
				t.Fatalf("checkOnly wrote %q, changed %v, calls %q", b, r.Changed, *calls)
			}
			r = &task.Run{}
			if err := run(r); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != tt.after || r.Changed != want {
				t.Errorf("file\n%q\nchanged %v, want\n%q %v", b, r.Changed, tt.after, want)
			}
			if fi, err := os.Stat(p); err == nil && runtime.GOOS != "windows" && tt.before != "" && fi.Mode().Perm() != 0o600 {
				t.Errorf("mode %v, want the file's 0600 kept", fi.Mode())
			}
			*calls = nil
			r = &task.Run{}
			if err := run(r); err != nil || r.Changed || len(*calls) != 0 {
				t.Errorf("second run changed %v, calls %q, %v", r.Changed, *calls, err)
			}
		})
	}
}

// A user's file: ~/.ssh made 0700 and the file 0644, both given to the user; root when no user is set.
func TestUserFile(t *testing.T) {
	for _, u := range []string{"alice", ""} {
		t.Run("user="+u, func(t *testing.T) {
			dir := t.TempDir()
			calls := fakes(t, dir)
			name := u
			if name == "" {
				name = "root"
			}
			home := filepath.Join(dir, "home", name)
			os.MkdirAll(home, 0o755)
			setInputs(t, map[string]string{"NAME": "h", "KEY": edKey(1), "USER": u})
			sshDir := filepath.Join(home, ".ssh")
			p := filepath.Join(sshDir, "known_hosts")

			r := &task.Run{CheckOnly: true}
			if err := run(r); err != nil || !r.Changed || len(*calls) != 0 {
				t.Fatalf("checkOnly changed %v, calls %q, %v", r.Changed, *calls, err)
			}
			if _, err := os.Stat(sshDir); err == nil {
				t.Fatal("checkOnly made .ssh")
			}
			if err := run(&task.Run{}); err != nil {
				t.Fatal(err)
			}
			want := []string{"chown " + sshDir + " 1000:1001", "write " + p, "chown " + p + " 1000:1001"}
			if fmt.Sprint(*calls) != fmt.Sprint(want) {
				t.Errorf("calls %q, want %q", *calls, want)
			}
			if b, _ := os.ReadFile(p); string(b) != "h "+edKey(1)+"\n" {
				t.Errorf("file %q", b)
			}
			if runtime.GOOS != "windows" {
				di, _ := os.Stat(sshDir)
				fi, _ := os.Stat(p)
				if di.Mode().Perm() != 0o700 || fi.Mode().Perm() != 0o644 {
					t.Errorf("modes %v %v", di.Mode(), fi.Mode())
				}
			}
			*calls = nil
			r = &task.Run{}
			if err := run(r); err != nil || r.Changed || len(*calls) != 0 {
				t.Errorf("second run changed %v, calls %q, %v", r.Changed, *calls, err)
			}
			// A change to an existing file gives no chown: the file keeps its owner.
			setInputs(t, map[string]string{"NAME": "h", "KEY": edKey(2), "USER": u})
			if err := run(&task.Run{}); err != nil || fmt.Sprint(*calls) != fmt.Sprint([]string{"write " + p}) {
				t.Errorf("replace: calls %q, %v", *calls, err)
			}
		})
	}
}

// The agent may run as root: a link in the user's home must not send the write elsewhere.
func TestUserLinksRefused(t *testing.T) {
	for _, which := range []string{".ssh", "known_hosts"} {
		t.Run(which, func(t *testing.T) {
			dir := t.TempDir()
			calls := fakes(t, dir)
			home := filepath.Join(dir, "home", "alice")
			os.MkdirAll(home, 0o755)
			other := filepath.Join(dir, "other")
			os.MkdirAll(other, 0o755)
			os.WriteFile(filepath.Join(other, "known_hosts"), []byte("secret\n"), 0o600)
			var err error
			if which == ".ssh" {
				err = os.Symlink(other, filepath.Join(home, ".ssh"))
			} else {
				os.Mkdir(filepath.Join(home, ".ssh"), 0o700)
				err = os.Symlink(filepath.Join(other, "known_hosts"), filepath.Join(home, ".ssh", "known_hosts"))
			}
			if err != nil {
				t.Skip("cannot make a link here:", err)
			}
			setInputs(t, map[string]string{"NAME": "h", "KEY": edKey(1), "USER": "alice"})
			for _, co := range []bool{true, false} {
				r := &task.Run{CheckOnly: co}
				if err := run(r); err == nil || r.Changed || len(*calls) != 0 {
					t.Errorf("checkOnly=%v: changed %v, calls %q, %v; want an error", co, r.Changed, *calls, err)
				}
			}
			if b, _ := os.ReadFile(filepath.Join(other, "known_hosts")); string(b) != "secret\n" {
				t.Errorf("the linked file changed: %q", b)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	tests := []struct {
		name string
		in   map[string]string
		fail func() // breaks a fake
		want string
	}{
		{"unknown user", map[string]string{"USER": "nobody"}, nil, `user "nobody" is not a user`},
		{"no home folder", map[string]string{"USER": "ghost"}, nil, "home folder of ghost"},
		{"path in a missing folder", map[string]string{"PATH": "{dir}/nope/known_hosts"}, nil, "does not exist"},
		{"path a folder", map[string]string{"PATH": "{dir}"}, nil, "regular file"},
		{"write denied", map[string]string{"PATH": "{dir}/known_hosts"}, func() {
			write = func(string, []byte) error { return &fs.PathError{Op: "open", Path: "x", Err: fs.ErrPermission} }
		}, "needs root"},
		{"chown denied", map[string]string{"USER": "alice"}, func() {
			chown = func(string, int, int) error { return &fs.PathError{Op: "chown", Path: "x", Err: fs.ErrPermission} }
		}, "needs root"},
		{"lookup gives no home", map[string]string{"USER": "alice"}, func() {
			lookupUser = func(n string) (*user.User, error) { return &user.User{Uid: "1", Gid: "1", HomeDir: ""}, nil }
		}, "no usable id or home"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			fakes(t, dir)
			os.MkdirAll(filepath.Join(dir, "home", "alice"), 0o755)
			if tt.fail != nil {
				tt.fail()
			}
			in := map[string]string{"NAME": "h", "KEY": edKey(1)}
			for k, v := range tt.in {
				in[k] = strings.ReplaceAll(v, "{dir}", dir)
			}
			setInputs(t, in)
			if err := run(&task.Run{}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
}

// hostHash against a fixed vector: HMAC-SHA1 of "localhost" keyed with twenty zero bytes.
func TestHostHashFormat(t *testing.T) {
	got := base64.StdEncoding.EncodeToString(hostHash(make([]byte, 20), "localhost"))
	if got != knownLocalhostHash {
		t.Errorf("hash %s, want %s", got, knownLocalhostHash)
	}
	if !matches("|1|"+base64.StdEncoding.EncodeToString(make([]byte, 20))+"|"+got, "localhost") || matches("|1|bad|"+got, "localhost") {
		t.Error("matches does not read the hashed form")
	}
}
