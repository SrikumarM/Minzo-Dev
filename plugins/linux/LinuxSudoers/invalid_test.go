// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// sandbox makes {dir}/sudoers.d with a rule web that every valid run would rewrite or remove.
func sandbox(t *testing.T, dir string) string {
	t.Helper()
	d := filepath.Join(dir, "sudoers.d")
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "web"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(d, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

// Every bad input fails before visudo or chown runs, and the folder stays as it was.
func TestInvalid(t *testing.T) {
	base := map[string]string{"NAME": "web", "USER": "deploy", "COMMANDS": "/usr/bin/systemctl restart web"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"name missing", w("NAME", ""), "name is required"},
		{"name spaces", w("NAME", "   "), "name is required"},
		{"name only a newline", w("NAME", "\n"), "name is required"},
		{"name with a dot", w("NAME", "web.conf"), "input name"},
		{"name with a tilde", w("NAME", "web~"), "input name"},
		{"name a path", w("NAME", "../sudoers"), "input name"},
		{"name absolute", w("NAME", "/etc/sudoers"), "input name"},
		{"name dot dot", w("NAME", ".."), "input name"},
		{"name with a space", w("NAME", "my rule"), "input name"},
		{"name too long", w("NAME", strings.Repeat("a", 65)), "input name"},
		{"name a folder", w("NAME", "sub"), "not a regular file"},
		{"user and group", w("GROUP", "ops"), "not both"},
		{"neither user nor group", w("USER", ""), "user or group is required"},
		{"user spaces", w("USER", "   "), "user or group is required"},
		{"user ALL", w("USER", "ALL"), "input user"},
		{"user an alias", w("USER", "ADMINS"), "input user"},
		{"user a uid", w("USER", "#0"), "input user"},
		{"user a group", w("USER", "%sudo"), "input user"},
		{"user negated", w("USER", "!root"), "input user"},
		{"user with a colon", w("USER", "a:b"), "input user"},
		{"user with a backslash", w("USER", `a\b`), "input user"},
		{"user with a comma", w("USER", "a,b"), "input user"},
		{"user with a newline", w("USER", "a\nroot ALL=(ALL) ALL"), "input user"},
		{"user too long", w("USER", "a"+strings.Repeat("b", 32)), "input user"},
		{"group with a percent", w("USER", "", "GROUP", "%ops"), "input group"},
		{"group with a hash", w("USER", "", "GROUP", "o#ps"), "input group"},
		{"runAs with a colon", w("RUNAS", "root:root"), "input runAs"},
		{"runAs a uid", w("RUNAS", "#0"), "input runAs"},
		{"runAs with a paren", w("RUNAS", "root) ALL"), "input runAs"},
		{"commands missing", w("COMMANDS", ""), "commands is required"},
		{"commands only spaces and newlines", w("COMMANDS", "  \n \r\n\t\n"), "commands is required"},
		{"command relative", w("COMMANDS", "systemctl restart web"), "absolute path"},
		{"command dot slash", w("COMMANDS", "./x"), "absolute path"},
		{"command with dot dot", w("COMMANDS", "/usr/bin/../../bin/sh"), "absolute path"},
		{"command a negation", w("COMMANDS", "!/bin/sh"), "absolute path"},
		{"command lower-case all", w("COMMANDS", "all"), "absolute path"},
		{"command with a comma", w("COMMANDS", "/bin/id, /bin/sh"), "commas"},
		{"command with a backslash", w("COMMANDS", `/bin/echo \`), "commas"},
		{"command with a hash", w("COMMANDS", "/bin/id #x"), "commas"},
		{"command with a vertical tab", w("COMMANDS", "/bin/id\x0bx"), "commas"},
		{"command with an escape", w("COMMANDS", "/bin/id \x1b[2J"), "commas"},
		{"one bad line among good", w("COMMANDS", "/bin/id\nsh"), "absolute path"},
		{"noPassword yes", w("NOPASSWORD", "yes"), "input noPassword"},
		{"noPassword 1", w("NOPASSWORD", "1"), "input noPassword"},
		{"setenv maybe", w("SETENV", "maybe"), "input setenv"},
		{"state unknown", w("STATE", "gone"), "input state"},
		{"state injection", w("STATE", "absent;echo INJECTED"), "input state"},
		{"absent with a bad name", w("STATE", "absent", "NAME", "web.bak"), "input name"},
		{"absent with a bad user", w("STATE", "absent", "USER", "ALL"), "input user"},
		{"absent with a bad command", w("STATE", "absent", "COMMANDS", "sh"), "absolute path"},
	}
	cases = append(cases, negtest.Inject("NAME", base, "input name")...)
	cases = append(cases, negtest.Inject("USER", base, "input user")...)
	cases = append(cases, negtest.Inject("GROUP", negtest.With(base, "USER", ""), "input group")...)
	cases = append(cases, negtest.Inject("RUNAS", base, "input runAs")...)
	cases = append(cases, negtest.Inject("NOPASSWORD", base, "input noPassword")...)
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		d := sandbox(t, dir)
		f := &fake{}
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, f.sys(d))
			return r.Changed, f.calls, err
		}
	})
}

// Injected text in a command stays inside the one rule line: shell syntax means nothing to sudoers, and
// what does (a comma, backslash, # or line break) is refused or escaped.
func TestInjectedCommands(t *testing.T) {
	task.Out = io.Discard
	for _, p := range negtest.Injections {
		if strings.ContainsRune(p[1], 0) {
			continue
		}
		t.Run(p[0], func(t *testing.T) {
			dir := sandbox(t, t.TempDir())
			t.Setenv("INPUT_NAME", "web")
			t.Setenv("INPUT_USER", "deploy")
			t.Setenv("INPUT_COMMANDS", "/bin/echo "+p[1])
			if err := run(&task.Run{}, (&fake{}).sys(dir)); err != nil {
				return // refused: fine
			}
			b, _ := os.ReadFile(filepath.Join(dir, "web"))
			lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
			if len(lines) > 3 || !strings.HasPrefix(lines[1], "deploy ALL=(root) /bin/echo ") {
				t.Errorf("the file is %q", b)
			}
		})
	}
}

// FuzzInputs: any inputs give success or an error, never a panic; an error makes no call and changes
// nothing, and a success writes the header and exactly one rule line without a comment.
func FuzzInputs(f *testing.F) {
	f.Add("web", "deploy", "", "/usr/bin/id", "", "", "", "")
	f.Add("web", "", "ops", "/bin/ls -l\nALL", "ALL", "true", "true", "present")
	f.Add("web", "", "", "", "", "", "", "absent")
	f.Add("web", "deploy", "ops", "/bin/id", "", "", "", "")
	f.Add("web.conf", "ALL", "%ops", "sh", "#0", "yes", "1", "gone")
	f.Add("", "\n", " ", "/bin/id, /bin/sh", "root:root", "", "", "")
	f.Add("-x", "-x", "-x", "/bin/x : ALL=(ALL) ALL", "-x", "", "", "")
	f.Add("../x", "a\nroot ALL=(ALL) ALL", "", "/bin/echo \\\n#x", "", "", "", "")
	for _, p := range negtest.Injections {
		f.Add(p[1], p[1], "", "/bin/echo "+p[1], p[1], p[1], p[1], p[1])
	}
	f.Fuzz(func(t *testing.T, name, user, group, commands, runAs, noPassword, setenv, state string) {
		in := map[string]string{"NAME": name, "USER": user, "GROUP": group, "COMMANDS": commands, "RUNAS": runAs,
			"NOPASSWORD": noPassword, "SETENV": setenv, "STATE": state}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		dir := t.TempDir()
		d := sandbox(t, dir)
		before := negtest.Snapshot(t, dir)
		fk := &fake{}
		r := &task.Run{}
		err := run(r, fk.sys(d))
		if err != nil {
			if len(fk.calls) != 0 {
				t.Fatalf("calls %q before the error %v", fk.calls, err)
			}
			if after := negtest.Snapshot(t, dir); after != before {
				t.Fatalf("the folder changed before the error %v", err)
			}
			return
		}
		if fk.seen == "" {
			return // nothing written: absent, or already as wanted
		}
		lines := strings.Split(fk.seen, "\n")
		if len(lines) != 3 || lines[0]+"\n" != header || lines[2] != "" || strings.ContainsAny(lines[1], "#\r") {
			t.Fatalf("visudo got %q", fk.seen)
		}
	})
}
