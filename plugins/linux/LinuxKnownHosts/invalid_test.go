// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// HMAC-SHA1 of "localhost" keyed with twenty zero bytes, worked out apart from this code.
const knownLocalhostHash = "nO6iD/NnqF6BuAxsSVjbtKzJJIQ="

const sandboxFile = "h " + "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIA==\n"

// rootWant is the error for the path /: a folder on Linux, a path without a drive on Windows.
func rootWant() string {
	if runtime.GOOS == "windows" {
		return "absolute path"
	}
	return "regular file"
}

// Every bad input fails before the file changes, with checkOnly false and true.
func TestInvalid(t *testing.T) {
	k := edKey(1)
	data := strings.Fields(k)[1]
	base := map[string]string{"NAME": "git.example.com", "KEY": k, "PATH": "{dir}/known_hosts"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	wrongType := base64.StdEncoding.EncodeToString(sshString("ssh-rsa", []byte("x")))
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name with a space", w("NAME", "a b"), "input name"},
		{"name with a comma", w("NAME", "a,b"), "input name"},
		{"name a wildcard", w("NAME", "*.example.com"), "input name"},
		{"name a negation", w("NAME", "!a"), "input name"},
		{"name hashed", w("NAME", "|1|abc|def"), "input name"},
		{"name a marker", w("NAME", "@revoked"), "input name"},
		{"name a comment", w("NAME", "#a"), "input name"},
		{"name a slash", w("NAME", "a/b"), "input name"},
		{"name too long", w("NAME", strings.Repeat("a.", 130)+"a"), "input name"},
		{"name label too long", w("NAME", strings.Repeat("a", 64)), "input name"},
		{"name empty label", w("NAME", "a..b"), "input name"},
		{"name trailing dot", w("NAME", "a."), "input name"},
		{"name label starts with a dash", w("NAME", "a.-b"), "input name"},
		{"name host:port without brackets", w("NAME", "a:2222"), "input name"},
		{"name port 0", w("NAME", "[a]:0"), "input name"},
		{"name port too big", w("NAME", "[a]:65536"), "input name"},
		{"name port huge", w("NAME", "[a]:99999999999999999999"), "input name"},
		{"name port negative", w("NAME", "[a]:-1"), "input name"},
		{"name port not a number", w("NAME", "[a]:abc"), "input name"},
		{"name port with a plus", w("NAME", "[a]:+22"), "input name"},
		{"name port with a zero in front", w("NAME", "[a]:022"), "input name"},
		{"name no port", w("NAME", "[a]"), "input name"},
		{"name empty port", w("NAME", "[a]:"), "input name"},
		{"name empty brackets", w("NAME", "[]:22"), "input name"},
		{"name text after the port", w("NAME", "[a]:22x"), "input name"},
		{"name IPv6 zone", w("NAME", "fe80::1%eth0"), "input name"},
		{"name unicode", w("NAME", "bücher.example"), "input name"},
		{"key missing", w("KEY", ""), "key is required"},
		{"key spaces", w("KEY", "   "), "key is required"},
		{"key only a newline", w("KEY", "\n"), "key is required"},
		{"key a type alone", w("KEY", "ssh-ed25519"), "input key"},
		{"key unknown type", w("KEY", "ssh-foo "+data), "input key"},
		{"key a certificate type", w("KEY", "ssh-ed25519-cert-v01@openssh.com "+data), "input key"},
		{"key a marker", w("KEY", "@cert-authority *.example.com "+k), "input key"},
		{"key not base64", w("KEY", "ssh-ed25519 !!!!"), "input key"},
		{"key base64 cut short", w("KEY", "ssh-ed25519 "+data[:len(data)-3]), "input key"},
		{"key empty data", w("KEY", "ssh-ed25519 ="), "input key"},
		{"key data of another type", w("KEY", "ssh-ed25519 "+wrongType), "input key"},
		{"key data too short", w("KEY", "ssh-ed25519 AAAA"), "input key"},
		{"key length past the end", w("KEY", "ssh-ed25519 "+base64.StdEncoding.EncodeToString([]byte{0xff, 0xff, 0xff, 0xff, 's'})), "input key"},
		{"key for another host", w("KEY", "other.example.com "+k), "input key is for"},
		{"key for a hashed other host", w("KEY", hashOf("other", 3)+" "+k), "input key is for"},
		{"key hosts but no data", w("KEY", "git.example.com ssh-ed25519"), "input key"},
		{"key two lines", w("KEY", k+"\n"+k), "input key"},
		{"key a CR", w("KEY", k+"\rx"), "input key"},
		{"key too long", w("KEY", "ssh-ed25519 "+strings.Repeat("A", 20000)), "input key"},
		{"state unknown", w("STATE", "gone"), "input state"},
		{"state yes", w("STATE", "yes"), "input state"},
		{"absent with a bad key", w("STATE", "absent", "KEY", "ssh-foo x"), "input key"},
		{"hashHost yes", w("HASHHOST", "yes"), "input hashHost"},
		{"hashHost 1", w("HASHHOST", "1"), "input hashHost"},
		{"user and path", w("USER", "alice"), "user and path"},
		{"user bad characters", w("PATH", "", "USER", "a/b"), "input user"},
		{"user dot dot", w("PATH", "", "USER", ".."), "input user"},
		{"user too long", w("PATH", "", "USER", strings.Repeat("a", 40)), "input user"},
		{"user unknown", w("PATH", "", "USER", "nobody"), "not a user"},
		{"path relative", w("PATH", "known_hosts"), "absolute path"},
		{"path dot", w("PATH", "."), "absolute path"},
		{"path dot dot", w("PATH", ".."), "absolute path"},
		{"path with a dot dot part", w("PATH", "{wd}/../../known_hosts"), "without .. parts"},
		{"path the root", w("PATH", "/"), rootWant()},
		{"path a folder", w("PATH", "{dir}/d"), "regular file"},
		{"path in a missing folder", w("PATH", "{dir}/nope/known_hosts"), "does not exist"},
		{"path under a file", w("PATH", "{dir}/known_hosts/x"), "not a folder"},
	}
	for _, in := range []string{"NAME", "KEY"} {
		cases = append(cases, negtest.Inject(in, base, "input "+strings.ToLower(in))...)
	}
	cases = append(cases, negtest.Inject("USER", negtest.With(base, "PATH", ""), "input user")...)
	cases = append(cases, negtest.Inject("PATH", base, "absolute path")...)
	cases = append(cases, negtest.Inject("STATE", base, "input state")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		calls := fakes(t, dir)
		if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte(sandboxFile), 0o644); err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(filepath.Join(dir, "home", "alice"), 0o755)
		os.Mkdir(filepath.Join(dir, "d"), 0o755)
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r)
			return r.Changed, *calls, err
		}
	})
}

// FuzzInputs: any inputs give success or an error, never a panic; after an error nothing was written,
// checkOnly never writes, and a second real run of what succeeded changes nothing.
func FuzzInputs(f *testing.F) {
	k := edKey(1)
	f.Add("git.example.com", k, "", "", "", "/known_hosts", false)
	f.Add("[git.example.com]:2222", "git.example.com "+k, "present", "true", "", "", false)
	f.Add("h", "", "absent", "false", "", "/known_hosts", true)
	f.Add("h", k, "present", "true", "alice", "", false)
	f.Add("x;echo INJECTED", "$(echo INJECTED)", "gone", "yes", "-x", "../x", false)
	f.Add("-h", "ssh-ed25519 "+base64.StdEncoding.EncodeToString([]byte{0xff, 0xff, 0xff, 0xff}), "", "", "a/b", "/", true)
	f.Add("[a]:0", "@revoked h "+k, "", "", "alice", "/known_hosts", false)
	f.Add("h", "h\n"+k, "", "", "", "relative", false)
	f.Fuzz(func(t *testing.T, name, key, state, hashHost, usr, path string, checkOnly bool) {
		dir := t.TempDir()
		calls := fakes(t, dir)
		p := filepath.Join(dir, "known_hosts")
		before := sandboxFile + "x,h " + k + "\n" + hashOf("h", 2) + " " + rsaKey(1) + "\n"
		os.WriteFile(p, []byte(before), 0o644)
		os.MkdirAll(filepath.Join(dir, "home", "alice"), 0o755)
		if filepath.IsAbs(path) || strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\`) {
			path = dir + path // keeps a real path out of reach; a relative one must be refused
		}
		for k, v := range map[string]string{"NAME": name, "KEY": key, "STATE": state, "HASHHOST": hashHost, "USER": usr, "PATH": path} {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
			t.Setenv("INPUT_"+k, v)
		}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r)
		if err != nil || checkOnly {
			if len(*calls) != 0 {
				t.Fatalf("calls %q with error %v, checkOnly %v", *calls, err, checkOnly)
			}
			if b, _ := os.ReadFile(p); string(b) != before {
				t.Fatalf("the file changed: %q (error %v)", b, err)
			}
			if err != nil && r.Changed {
				t.Fatalf("changed after error %v", err)
			}
			return
		}
		*calls = nil
		r = &task.Run{}
		if err := run(r); err != nil || r.Changed || len(*calls) != 0 {
			t.Fatalf("second run changed %v, calls %q, %v", r.Changed, *calls, err)
		}
	})
}
