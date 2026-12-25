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

// TestInvalidInputs: Find and Resolve are the reads allowed; the fake holds the share Builds for the folder.
func TestInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	with := func(kv ...string) map[string]string {
		m := map[string]string{"name": "Builds", "path": dir}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	cases := []checktest.Case{
		{"name missing", map[string]string{"path": dir}, "name is required"},
		{"name spaces", with("name", "   "), "name is required"},
		{"name newline only", with("name", "\n"), "name is required"},
		{"name with a new line", with("name", "Builds\nOther"), "the input name"},
		{"name with a tab", with("name", "Bu\tilds"), "the input name"},
		{"name too long", with("name", strings.Repeat("a", 81)), "the input name"},
		{"name only dollar", with("name", "$"), "the input name"},
		{"name only dots", with("name", ".."), "the input name"},
		{"name dollar inside", with("name", "a$b"), "the input name"},
		{"name starting with -", with("name", "-Builds"), "the input name"},
		{"name semicolon payload", with("name", "x;echo INJECTED"), "the input name"},
		{"name subexpression payload", with("name", "$(echo INJECTED)"), "the input name"},
		{"name pipe payload", with("name", "x|Write-Output INJECTED"), "the input name"},
		{"name double quote", with("name", `x"y`), "the input name"},
		{"name backslash", with("name", `a\b`), "the input name"},
		{"name wildcard", with("name", "Build*"), "the input name"},
		{"name brackets", with("name", "[ab]"), "the input name"},
		{"state unknown", with("state", "removed"), "the input state"},
		{"list yes", with("list", "yes"), "the input list"},
		{"list 0", with("list", "0"), "the input list"},
		{"ruleAction unknown", with("ruleAction", "replace"), "the input ruleAction"},
		{"ruleAction injection", with("ruleAction", "add;echo INJECTED"), "the input ruleAction"},
		{"scopeName starting with -", with("scopeName", "-fs01"), "the input scopeName"},
		{"scopeName with a space", with("scopeName", "fs 01"), "the input scopeName"},
		{"scopeName with a new line", with("scopeName", "fs01\nx"), "the input scopeName"},
		{"scopeName payload", with("scopeName", "$(echo INJECTED)"), "the input scopeName"},
		{"scopeName wildcard", with("scopeName", "*"), "the input scopeName"},
		{"scopeName too long", with("scopeName", strings.Repeat("a", 256)), "the input scopeName"},
		{"force yes", with("force", "yes"), "the input force"},
		{"encryptData 1", with("encryptData", "1"), "the input encryptData"},
		{"encryptData yes", with("encryptData", "yes"), "the input encryptData"},
		{"cachingMode unknown", with("cachingMode", "branchcache"), "the input cachingMode"},
		{"cachingMode number", with("cachingMode", "-1"), "the input cachingMode"},
		{"description with a new line", with("description", "a\nb"), "the input description"},
		{"path missing", map[string]string{"name": "Builds"}, "the input path is required"},
		{"path spaces", with("path", "  "), "the input path is required"},
		{"path relative", with("path", `shares\builds`), "the input path"},
		{"path dot dot", with("path", filepath.Join(dir, "..", "x")), "the input path"},
		{"path with a new line", with("path", dir+"\nC:\\"), "the input path"},
		{"path a device", with("path", `C:\NUL`), "the input path"},
		{"path device form", with("path", `\\?\C:\x`), "the input path"},
		{"path missing folder", with("path", filepath.Join(dir, "missing")), "the input path"},
		{"path a file", with("path", file), "the input path"},
		{"path payload", with("path", filepath.Join(dir, "x;echo INJECTED")), "the input path"},
		{"path subexpression", with("path", filepath.Join(dir, "$(echo INJECTED)")), "the input path"},
		{"path starting with -", with("path", "-C:\\x"), "the input path"},
		{"account unknown", with("fullAccess", "mallory"), "the input fullAccess"},
		{"account semicolon payload", with("readAccess", "x;echo INJECTED"), "the input readAccess"},
		{"account subexpression", with("changeAccess", "$(echo INJECTED)"), "the input changeAccess"},
		{"account backtick", with("readAccess", "x`"), "the input readAccess"},
		{"account quote", with("readAccess", `x"`), "the input readAccess"},
		{"account ampersand", with("denyAccess", "x&echo INJECTED"), "the input denyAccess"},
		{"account pipe", with("fullAccess", "x|y"), "the input fullAccess"},
		{"account starting with -", with("fullAccess", "-alice"), "the input fullAccess"},
		{"account two backslashes", with("fullAccess", `a\b\c`), "the input fullAccess"},
		{"account empty domain user", with("fullAccess", `PC\`), "the input fullAccess"},
		{"account upn", with("fullAccess", "alice@example.com"), "the input fullAccess"},
		{"account in two lists", with("fullAccess", "alice", "readAccess", `.\alice`), "both fullAccess and readAccess"},
		{"account allowed and denied", with("changeAccess", "bob", "denyAccess", "BOB"), "both changeAccess and denyAccess"},
		{"absent with a bad flag", with("state", "absent", "encryptData", "maybe"), "the input encryptData"},
		{"absent with a bad path", with("state", "absent", "path", "relative"), "the input path"},
		{"absent with a bad account", with("state", "absent", "fullAccess", "x;y"), "the input fullAccess"},
		{"another folder", with("path", t.TempDir()), "set the input force"},
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{shares: []share{builds(dir)}}
		err := run(r, f)
		return f.calls, err
	})
}

// TestPayloadsStayData: a share name or description reaches PowerShell only in an environment variable, so
// characters Windows takes in them are passed as written.
func TestPayloadsStayData(t *testing.T) {
	task.Out = io.Discard
	t.Setenv("INPUT_PATH", t.TempDir())
	for _, p := range []string{"x'Write-Output INJECTED'", "x`", "x&echo INJECTED", "%COMSPEC%", "Builds$"} {
		t.Setenv("INPUT_NAME", p)
		t.Setenv("INPUT_DESCRIPTION", "$(Write-Output INJECTED);x|y")
		f := &fake{}
		if err := run(&task.Run{}, f); err != nil || len(f.calls) != 1 || !strings.Contains(f.calls[0], "Name="+p+" ") ||
			!strings.Contains(f.calls[0], "Description=$(Write-Output INJECTED);x|y ") {
			t.Errorf("name %q: calls %q err %v", p, f.calls, err)
		}
	}
}

// TestNUL: the environment cannot carry NUL, so the checks are called directly.
func TestNUL(t *testing.T) {
	if checkName("a\x00b") == nil || checkAccount("fullAccess", "a\x00b") == nil {
		t.Error("NUL accepted")
	}
}

// FuzzInputs: any inputs either succeed or fail, never panic, and a failure changes nothing.
func FuzzInputs(f *testing.F) {
	f.Add("Builds", "DIR", "alice", "", "", "manual", "true", "present", "false")
	f.Add("x;echo INJECTED", "DIR", "", "", "", "", "", "present", "")
	f.Add("Builds", "relative", "$(echo INJECTED)", "x`", "-carol", "branchcache", "yes", "removed", "1")
	f.Add("Builds", "DIR", "alice", "alice", "", "", "", "", "")
	f.Add("-a$b", "DIR/../x", "a\\b\\c", "", "bob\nbob", "-1", "", "absent", "true")
	f.Add("C$", "C:\\", "", "", "", "", "", "absent", "")
	f.Fuzz(func(t *testing.T, name, path, full, read, deny, caching, encrypt, state, force string) {
		dir := t.TempDir()
		path = strings.ReplaceAll(path, "DIR", dir)
		in := map[string]string{"NAME": name, "PATH": path, "FULLACCESS": full, "READACCESS": read, "DENYACCESS": deny,
			"CACHINGMODE": caching, "ENCRYPTDATA": encrypt, "STATE": state, "FORCE": force,
			// The new inputs take turns from the lengths, so the seeds reach them without a wider target.
			"RULEACTION": []string{"", "add", "set", "merge"}[len(name)%4], "LIST": []string{"", "true", "false", "1"}[len(path)%4],
			"SCOPENAME": []string{"", "fs01", "-x"}[len(full)%3]}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot carry NUL")
			}
			t.Setenv("INPUT_"+k, v)
		}
		task.Out = io.Discard
		fk := &fake{shares: []share{builds(dir)}}
		if strings.EqualFold(strings.TrimSpace(name), "C$") {
			fk.shares = []share{{Name: "C$", Path: `C:\`, Special: true}}
		}
		err := run(&task.Run{}, fk)
		if err != nil && len(fk.calls) > 0 {
			t.Errorf("err %v after calls %q", err, fk.calls)
		}
		fk.calls = nil
		r := &task.Run{CheckOnly: true}
		if err2 := run(r, fk); len(fk.calls) > 0 || (err == nil) != (err2 == nil) {
			t.Errorf("checkOnly: calls %q err %v, real run err %v", fk.calls, err2, err)
		}
	})
}
