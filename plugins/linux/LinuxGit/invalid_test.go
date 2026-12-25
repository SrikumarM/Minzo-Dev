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

// Every bad input fails before git runs anything that changes the machine.
func TestInvalid(t *testing.T) {
	base := map[string]string{"REPO": repo, "DEST": "{dir}/app"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"repo missing", w("REPO", ""), "repo is required"},
		{"repo spaces", w("REPO", "   "), "repo is required"},
		{"repo only a newline", w("REPO", "\n"), "repo is required"},
		{"repo relative", w("REPO", "app.git"), "input repo"},
		{"repo ext transport", w("REPO", "ext::sh -c touch% /tmp/pwned"), "input repo"},
		{"repo fd transport", w("REPO", "fd::17"), "input repo"},
		{"repo unknown scheme", w("REPO", "ftp://host/app.git"), "input repo"},
		{"repo no host", w("REPO", "https:///app.git"), "input repo"},
		{"repo space in url", w("REPO", "https://host/a b.git"), "input repo"},
		{"repo bad escape in password", w("REPO", "https://u:%zz@host/a.git"), "input repo"},
		{"repo host starts with -", w("REPO", "ssh://-oProxyCommand=x/p"), "input repo"},
		{"repo user starts with -", w("REPO", "ssh://-oProxyCommand=x@host/p"), "input repo"},
		{"repo scp host starts with -", w("REPO", "-oProxyCommand=x:p"), "input repo"},
		{"repo scp user starts with -", w("REPO", "-oX@host:p"), "input repo"},
		{"repo password without user", w("REPO", "https://:pw@host/a.git"), "input repo"},
		{"dest missing", w("DEST", ""), "dest is required"},
		{"dest whitespace", w("DEST", " \t "), "dest is required"},
		{"dest relative", w("DEST", "app"), "input dest"},
		{"dest dotdot", w("DEST", "{dir}/../app"), "input dest"},
		{"dest root", w("DEST", "/"), "input dest"},
		{"dest a file", w("DEST", "{dir}/file"), "is a file"},
		{"dest not a repo", w("DEST", "{dir}/full"), "not a git repo"},
		{"version dotdot", w("VERSION", "a..b"), "input version"},
		{"version reflog", w("VERSION", "main@{1}"), "input version"},
		{"version lock", w("VERSION", "x.lock"), "input version"},
		{"version slash end", w("VERSION", "x/"), "input version"},
		{"version space", w("VERSION", "a b"), "input version"},
		{"version colon", w("VERSION", "a:b"), "input version"},
		{"remote slash", w("REMOTE", "a/b"), "input remote"},
		{"refspec space", w("REFSPEC", "+a b"), "input refspec"},
		{"refspec dotdot", w("REFSPEC", "refs/a..b"), "input refspec"},
		{"depth abc", w("DEPTH", "abc"), "input depth"},
		{"depth zero", w("DEPTH", "0"), "input depth"},
		{"depth negative", w("DEPTH", "-1"), "input depth"},
		{"depth huge", w("DEPTH", "99999999999999999999"), "input depth"},
		{"clone yes", w("CLONE", "yes"), "input clone"},
		{"update 1", w("UPDATE", "1"), "input update"},
		{"force maybe", w("FORCE", "maybe"), "input force"},
		{"bare on", w("BARE", "on"), "input bare"},
		{"recursive no", w("RECURSIVE", "no"), "input recursive"},
		{"trackSubmodules x", w("TRACKSUBMODULES", "x"), "input trackSubmodules"},
		{"singleBranch yes", w("SINGLEBRANCH", "yes"), "input singleBranch"},
		{"verifyCommit yes", w("VERIFYCOMMIT", "yes"), "input verifyCommit"},
		{"diff yes", w("DIFF", "yes"), "input diff"},
		{"acceptHostkey yes", w("ACCEPTHOSTKEY", "yes"), "input acceptHostkey"},
		{"acceptNewhostkey yes", w("ACCEPTNEWHOSTKEY", "yes"), "input acceptNewhostkey"},
		{"both host key choices", w("ACCEPTHOSTKEY", "true", "ACCEPTNEWHOSTKEY", "true"), "acceptHostkey and acceptNewhostkey"},
		{"reference relative", w("REFERENCE", "cache"), "input reference"},
		{"separateGitDir relative", w("SEPARATEGITDIR", "x.git"), "input separateGitDir"},
		{"separateGitDir with bare", w("SEPARATEGITDIR", "{dir}/g", "BARE", "true"), "bare and separateGitDir"},
		{"separateGitDir is dest", w("SEPARATEGITDIR", "{dir}/app"), "another folder than dest"},
		{"umask abc", w("UMASK", "abc"), "input umask"},
		{"umask 8", w("UMASK", "0888"), "input umask"},
		{"umask too big", w("UMASK", "7777"), "more than 0777"},
		{"keyFile relative", w("KEYFILE", "id_rsa"), "input keyFile"},
		{"keyFile missing", w("KEYFILE", "{dir}/nokey"), "input keyFile"},
		{"keyFile a folder", w("KEYFILE", "{dir}"), "input keyFile"},
		{"sshOpts newline", w("SSHOPTS", "-o A=1\n-o B=2"), "input sshOpts"},
		{"sshOpts a host", w("SSHOPTS", "evil.example"), "input sshOpts"},
		{"executable option", w("EXECUTABLE", "-x"), "input executable"},
		{"executable relative path", w("EXECUTABLE", "bin/git"), "input executable"},
		{"executable shell", w("EXECUTABLE", "git;id"), "input executable"},
		{"gpgAllowlist not hex", w("VERIFYCOMMIT", "true", "GPGALLOWLIST", "nothex!"), "input gpgAllowlist"},
		{"gpgAllowlist without verify", w("GPGALLOWLIST", "ABCD1234ABCD1234"), "needs verifyCommit"},
		{"archive relative", w("ARCHIVE", "a.zip"), "input archive"},
		{"archive unknown type", w("ARCHIVE", "{dir}/a.rar"), "input archive"},
		{"archive folder missing", w("ARCHIVE", "{dir}/no/a.zip"), "input archive"},
		{"archivePrefix without archive", w("ARCHIVEPREFIX", "app/"), "needs archive"},
		{"archivePrefix absolute", w("ARCHIVE", "{dir}/a.zip", "ARCHIVEPREFIX", "/app/"), "input archivePrefix"},
		{"archivePrefix dotdot", w("ARCHIVE", "{dir}/a.zip", "ARCHIVEPREFIX", "../app/"), "input archivePrefix"},
		{"version not in repo", w("VERSION", "nosuch"), "not a branch, tag or commit"},
	}
	for _, in := range []string{"REPO", "VERSION", "REMOTE", "REFSPEC", "DEST", "REFERENCE", "SEPARATEGITDIR", "UMASK", "KEYFILE",
		"EXECUTABLE", "ARCHIVE", "DEPTH", "CLONE", "GPGALLOWLIST"} {
		want := "input " + map[string]string{"REPO": "repo", "VERSION": "version", "REMOTE": "remote", "REFSPEC": "refspec", "DEST": "dest",
			"REFERENCE": "reference", "SEPARATEGITDIR": "separateGitDir", "UMASK": "umask", "KEYFILE": "keyFile", "EXECUTABLE": "executable",
			"ARCHIVE": "archive", "DEPTH": "depth", "CLONE": "clone", "GPGALLOWLIST": "gpgAllowlist"}[in]
		b := base
		if in == "GPGALLOWLIST" {
			b = w("VERIFYCOMMIT", "true")
		}
		cases = append(cases, negtest.Inject(in, b, want)...)
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		os.WriteFile(filepath.Join(dir, "file"), nil, 0o644)
		os.MkdirAll(filepath.Join(dir, "full"), 0o755)
		os.WriteFile(filepath.Join(dir, "full", "x"), nil, 0o644)
		f := newFake()
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, func(inputs) (runner, error) { return f, nil })
			return r.Changed, f.calls, err
		}
	})
}

// FuzzInputs runs the task on the fake with any inputs: no panic, and after an error no change.
func FuzzInputs(f *testing.F) {
	for _, s := range [][8]string{
		{repo, "{dir}/app", "", "", "", "", "", "false"},
		{repo, "{dir}/app", "v1", "up", "+refs/pull/*:refs/pull/*", "1", "", "false"},
		{"git@github.com:org/app.git", "{dir}/app", shaA, "", "", "", "0022", "true"},
		{"https://u:p@h/a.git", "{dir}/app", "main", "", "", "", "", "false"},
		{"/srv/app.git", "{dir}/app", "HEAD", "origin", "", "abc", "", "false"},
		{"ext::sh -c id", "app", "a..b", "a/b", "-x", "-1", "999", "false"},
		{"x;echo INJECTED", "$(echo INJECTED)", "`id`", "x|y", "x&y", "", "", "true"},
		{"-x", "--x", "x'y", `x"y`, "x\ny", "\x00", "", "false"},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7] == "true")
	}
	f.Fuzz(func(t *testing.T, repoIn, dest, version, remote, refspec, depth, umask string, checkOnly bool) {
		task.Out = io.Discard
		dir := t.TempDir()
		in := map[string]string{"REPO": repoIn, "DEST": strings.ReplaceAll(dest, "{dir}", dir), "VERSION": version, "REMOTE": remote,
			"REFSPEC": refspec, "DEPTH": depth, "UMASK": umask}
		for k, v := range in {
			if strings.ContainsRune(v, 0) {
				return // the environment cannot carry a NUL byte
			}
			t.Setenv("INPUT_"+k, v)
		}
		// Only dest inside the sandbox: a valid dest elsewhere is read, and the fake's clone makes nothing.
		if a, err := filepath.Abs(strings.TrimSpace(in["DEST"])); err != nil || !strings.HasPrefix(a, dir) {
			t.Setenv("INPUT_DEST", "")
		}
		defer setUmask(0o022) // a valid umask input sets the test process's own
		before := negtest.Snapshot(t, dir)
		fk := newFake()
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, func(inputs) (runner, error) { return fk, nil })
		if err != nil && len(fk.calls) > 0 && !strings.Contains(err.Error(), "after the fetch") {
			t.Errorf("error %v after calls %q", err, fk.calls)
		}
		if (err != nil || checkOnly) && negtest.Snapshot(t, dir) != before {
			t.Error("the sandbox changed")
		}
		if checkOnly && len(fk.calls) > 0 {
			t.Errorf("checkOnly made calls %q", fk.calls)
		}
	})
}
