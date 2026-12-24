// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before anything changes: no call on the fake and the sandbox as it was.
func TestInvalid(t *testing.T) {
	base := map[string]string{"USER": "alice", "KEYS": keyB}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"user missing", w("USER", ""), "user is required"},
		{"user spaces", w("USER", "   "), "user is required"},
		{"user only a newline", w("USER", "\n"), "user is required"},
		{"user unknown", w("USER", "mallory"), "input user"},
		{"user with a space", w("USER", "al ice"), "input user"},
		{"user too long", w("USER", strings.Repeat("a", 33)), "input user"},
		{"user a path", w("USER", "../root"), "input user"},
		{"user a dot", w("USER", ".alice"), "input user"},
		{"keys missing", w("KEYS", ""), "keys is required"},
		{"keys spaces", w("KEYS", "  \t "), "keys is required"},
		{"keys only newlines", w("KEYS", "\n\r\n\n"), "keys is required"},
		{"keys a private key", w("KEYS", "-----BEGIN OPENSSH PRIVATE KEY-----"), "input keys"},
		{"keys type only", w("KEYS", "ssh-ed25519"), "input keys"},
		{"keys unknown type", w("KEYS", "ssh-foo "+blob("ssh-foo", 1)), "not a known key type"},
		{"keys bad base64", w("KEYS", "ssh-ed25519 AAAA!!!!"), "not valid base64"},
		{"keys base64 of another type", w("KEYS", "ssh-rsa "+blob("ssh-ed25519", 1)), "not valid base64"},
		{"keys base64 too short", w("KEYS", "ssh-ed25519 AAA="), "not valid base64"},
		{"keys with options in the line", w("KEYS", "no-pty "+keyA), "keyOptions"},
		{"keys second line bad", w("KEYS", keyA+"\nnonsense"), "line 2 of the input keys"},
		{"keys a control character", w("KEYS", keyA+" me\x1b[2J"), "control character"},
		{"keyOptions with a space", w("KEYOPTIONS", "no-pty x"), "input keyOptions"},
		{"keyOptions open quote", w("KEYOPTIONS", `from="10.0.0.0/8`), "input keyOptions"},
		{"keyOptions empty item", w("KEYOPTIONS", "no-pty,,restrict"), "input keyOptions"},
		{"keyOptions trailing comma", w("KEYOPTIONS", "no-pty,"), "input keyOptions"},
		{"keyOptions a newline", w("KEYOPTIONS", "no-pty\n"+keyA), "input keyOptions"},
		{"keyOptions a newline in quotes", w("KEYOPTIONS", "command=\"a\nb\""), "input keyOptions"},
		{"keyOptions a tab in quotes", w("KEYOPTIONS", "command=\"a\tb\""), ""},
		{"keyOptions a key", w("KEYOPTIONS", keyA), "input keyOptions"},
		{"state unknown", w("STATE", "gone"), "input state"},
		{"exclusive yes", w("EXCLUSIVE", "yes"), "input exclusive"},
		{"exclusive 1", w("EXCLUSIVE", "1"), "input exclusive"},
		{"manageDir no", w("MANAGEDIR", "no"), "input manageDir"},
		{"exclusive with absent", w("EXCLUSIVE", "true", "STATE", "absent"), "exclusive works with the state present"},
		{"path relative", w("PATH", ".ssh/authorized_keys"), "input path"},
		{"path dot", w("PATH", "."), "input path"},
		{"path dot dot", w("PATH", ".."), "input path"},
		{"path with a dot dot part", w("PATH", "/home/alice/../../etc/shadow"), "input path"},
		{"path the root", w("PATH", "/"), "input path"},
		{"path a folder slash", w("PATH", "/home/alice/.ssh/"), "input path"},
		{"path a tab", w("PATH", "/home/alice/a\tb"), "input path"},
		{"path a Windows path", w("PATH", `C:\Users\alice\.ssh\authorized_keys`), "input path"},
		{"path the home", w("PATH", "/home/alice"), "home folder"},
		{"path above the home", w("PATH", "/home"), "home folder"},
		{"path passwd", w("PATH", "/etc/passwd"), "is not a key"},
		{"path a folder", w("PATH", "/srv/keys"), "not a regular file"},
		{"path missing folder", w("PATH", "/srv/none/keys"), "does not exist"},
		{"path deep in the home", w("PATH", "/home/alice/a/b/keys"), "cannot be created"},
		{"path no folder, manageDir false", w("PATH", "/home/bob/.ssh/authorized_keys", "MANAGEDIR", "false"), "does not exist"},
		{"user without a home", w("USER", "gone"), "home folder of gone"},
	}
	cases = append(cases, negtest.Inject("USER", base, "input user")...)
	cases = append(cases, negtest.Inject("KEYS", base, "input keys")...)
	cases = append(cases, negtest.Inject("KEYOPTIONS", base, "input keyOptions")...)
	cases = append(cases, negtest.Inject("STATE", base, "input state")...)
	cases = append(cases, negtest.Inject("EXCLUSIVE", base, "input exclusive")...)
	cases = append(cases, negtest.Inject("PATH", base, "input path")...)
	for i := range cases {
		if cases[i].Name == "keyOptions a tab in quotes" {
			cases[i].Want = "input keyOptions"
		}
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		root := sandbox(t, dir)
		write(t, filepath.Join(root, "home/alice/.ssh/authorized_keys"), keyA+"\n")
		f := &fakeOS{attrs: map[string]info{}}
		return root, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, root, f)
			return r.Changed, f.calls, err
		}
	})
}

// FuzzInputs runs the task on any inputs: it never panics, a failed run changes nothing, and a run that
// changed something changes nothing when run again.
func FuzzInputs(f *testing.F) {
	task.Out = io.Discard
	f.Add("alice", keyB+" me", "", "present", "", "", "", "false")
	f.Add("alice", keyA+"\n"+keyC, `from="10.0.0.0/8",no-pty`, "present", "true", "", "true", "false")
	f.Add("alice", keyA, "", "absent", "", "", "", "true")
	f.Add("bob", keyA, "restrict", "", "", "/srv/keys/bob", "false", "false")
	for _, p := range negtest.Injections {
		f.Add(p[1], keyA, p[1], p[1], p[1], p[1], p[1], "false")
	}
	f.Add("alice", "ssh-rsa "+blob("ssh-ed25519", 1), "", "", "", "/home/alice/../../etc/shadow", "", "")
	f.Add("alice", keyA, "", "absent", "true", "/etc/passwd", "", "")
	f.Fuzz(func(t *testing.T, user, keys, opts, state, exclusive, p, manageDir, checkOnly string) {
		in := map[string]string{"USER": user, "KEYS": keys, "KEYOPTIONS": opts, "STATE": state, "EXCLUSIVE": exclusive, "PATH": p, "MANAGEDIR": manageDir}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				return // the agent's environment variables cannot hold a NUL byte
			}
		}
		root := sandbox(t, t.TempDir())
		write(t, filepath.Join(root, "home/alice/.ssh/authorized_keys"), keyA+" old\n# note\n")
		fo := &fakeOS{attrs: map[string]info{}}
		before := negtest.Snapshot(t, root)
		changed, err := try(t, root, fo, in, checkOnly == "true")
		if err != nil {
			// A change the OS refused is reported by r.Change as "<what>: <why>"; anything else must come first.
			if !changed && (len(fo.calls) != 0 || negtest.Snapshot(t, root) != before) {
				t.Fatalf("error %v after calls %q or a changed folder", err, fo.calls)
			}
			if changed && !errors.Is(err, os.ErrNotExist) && !strings.Contains(err.Error(), ": ") {
				t.Fatalf("error %v after a change", err)
			}
			return
		}
		if checkOnly == "true" {
			if len(fo.calls) != 0 || negtest.Snapshot(t, root) != before {
				t.Fatalf("checkOnly made calls %q or changed the folder", fo.calls)
			}
			return
		}
		fo.calls = nil
		if changed, err := try(t, root, fo, in, false); err != nil || changed || len(fo.calls) != 0 {
			t.Fatalf("second run: changed %v, calls %q, err %v", changed, fo.calls, err)
		}
	})
}
